package commentv1

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"

	"github.com/arran4/go-subcommand/model"
)

func appendMixedFlags(index *moduleIndex, file *ast.File, importPath, command, module string, params []*model.FunctionParameter, declarations map[string]ParsedParam) ([]*model.FunctionParameter, error) {
	var tail *model.FunctionParameter
	names := make(map[string]bool, len(params))
	for _, p := range params {
		names[p.Name] = true
		if p.MixedTail {
			if p.HasGenerator() || p.HasConstructor() || p.Inherited || p.HasDefaultValue || p.Required || p.HasCustomParser() {
				return nil, fmt.Errorf("%s: a mixed tail accepts positional words, named flags and optional unmatched tokens", p.Name)
			}
			tail = p
		}
		if module != "" && p.CanonicalTypeKey == fmt.Sprintf("[]%q.Unmatched", module+"/cmd") {
			p.TypedUnmatched = true
			p.IsUnmatchedArgv = true
		}
		if p.MixedTail || p.TypedUnmatched {
			p.HasExplicitCLISpec = true
			// Remove only implicit aliases. Explicit aliases on a collector are invalid.
			if d := declarations[p.Name]; len(d.Flags) == 0 && len(d.ShortFlags) == 0 && len(d.LongFlags) == 0 {
				p.FlagAliases, p.ShortAliases, p.LongAliases = nil, nil, nil
			}
		}
	}

	if tail != nil {
		for _, p := range params {
			if p.IsPositional || p.IsUnmatchedArgv || p.Inherited || p.Generator.Type != "" || !p.HasExplicitCLISpec || p.TypeImportPath == "" {
				continue
			}
			expr, err := parser.ParseExpr(p.BaseType())
			if err != nil {
				continue
			}
			p.FlagValueBase = index.flagUnderlyingType(expr, importPath, file.Imports, map[string]bool{})
		}
	}

	var ordered []string
	for name, d := range declarations {
		if d.AsType != "" {
			ordered = append(ordered, name)
		}
	}
	slices.SortFunc(ordered, func(a, b string) int {
		if declarations[a].Order == declarations[b].Order {
			return strings.Compare(a, b)
		}
		return declarations[a].Order - declarations[b].Order
	})
	for _, name := range ordered {
		d := declarations[name]
		if names[name] {
			return nil, fmt.Errorf("%s: (as: ...) declares a typed flag for a mixed variadic tail; fixed parameters already declare their type in Go", name)
		}
		if tail == nil {
			return nil, fmt.Errorf("%s: (as: ...) requires a mixed ...any parameter", name)
		}
		if !token.IsIdentifier(name) || d.IsPositional || d.IsVarArg || d.UnmatchedArgv || d.Generator.Type != "" || d.Optional {
			return nil, fmt.Errorf("%s: (as: ...) requires a named CLI flag declaration", name)
		}
		expr, err := parser.ParseExpr(d.AsType)
		if err != nil {
			return nil, fmt.Errorf("%s: invalid (as: %s) type: %w", name, d.AsType, err)
		}
		base := expr
		for {
			pointer, ok := base.(*ast.StarExpr)
			if !ok {
				break
			}
			base = pointer.X
		}
		switch ast.Unparen(base).(type) {
		case *ast.Ident, *ast.SelectorExpr:
		default:
			return nil, fmt.Errorf("%s: (as: %s) requires a scalar type or pointer to one", name, d.AsType)
		}

		rt := index.resolveTypeExprWithOptions(expr, importPath, file.Name.Name, file.Imports, true)
		if strings.Count(rt.GeneratedType, "*") > 2 {
			return nil, fmt.Errorf("%s: (as: %s) supports at most two levels of pointers", name, d.AsType)
		}
		underlying := index.flagUnderlyingType(base, importPath, file.Imports, map[string]bool{})
		if underlying == "" && d.Parser.Func == nil && !d.Inherited {
			return nil, fmt.Errorf("%s: (as: %s) needs a supported scalar type or an explicit parser", name, d.AsType)
		}
		if strings.TrimLeft(rt.CanonicalKey, "*") == "string" && !strings.HasPrefix(rt.CanonicalKey, "*") {
			return nil, fmt.Errorf("%s: (as: %s) must be distinguishable from a positional string; use a defined type", name, d.AsType)
		}
		p := &model.FunctionParameter{
			Name: name, Type: rt.GeneratedType, DeclaredIn: command,
			TypeImportPath: rt.PrimaryImportPath, TypePackageName: rt.PrimaryPackageName, TypeName: rt.PrimaryTypeName,
			TypeImports: rt.TypeImports, CanonicalTypeKey: rt.CanonicalKey,
			MixedFlag: true, FlagValueBase: underlying, HasExplicitCLISpec: true,
			Description: d.Description, FlagAliases: d.Flags, ShortAliases: d.ShortFlags, LongAliases: d.LongFlags,
			Inherited: d.Inherited, HasDefaultValue: d.HasDefaultValue, Default: d.Default,
			Required: d.Required, OptionalValue: d.OptionalValue, LegacyBoolValues: d.LegacyBoolValues, Parser: d.Parser,
			PlusBare: d.PlusBare, PlusValue: d.PlusValue,
		}
		if !p.Inherited && len(p.ShortAliases)+len(p.LongAliases) == 0 {
			if len(name) == 1 {
				p.ShortAliases = []string{name}
			} else {
				p.LongAliases = []string{name}
			}
		}
		for _, ref := range []*model.FuncRef{p.Parser.Func, p.PlusBare.Func, p.PlusValue.Func} {
			if ref == nil {
				continue
			}
			if ref.ImportPath == "" {
				if file.Name.Name == "main" {
					continue
				}
				ref.ImportPath, ref.CommandPackageName = importPath, file.Name.Name
			} else if path, pkg, ok := index.resolveImportQualifier(ref.ImportPath, file.Imports); ok {
				ref.ImportPath, ref.CommandPackageName = path, pkg
			}
			ref.PackagePath = ref.ImportPath
		}
		p.DefaultExpr = resolveDefaultExpressionImport(p.Default, file.Imports, importPath, file.Name.Name)
		params = append(params, p)
	}
	return params, nil
}

func (m *moduleIndex) flagUnderlyingType(expr ast.Expr, currentPackage string, imports []*ast.ImportSpec, resolving map[string]bool) string {
	var name string
	switch t := ast.Unparen(expr).(type) {
	case *ast.Ident:
		name = t.Name
		switch name {
		case "string", "bool", "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64", "float32", "float64":
			return name
		case "byte":
			return "uint8"
		case "rune":
			return "int32"
		}
	case *ast.SelectorExpr:
		qualifier, ok := t.X.(*ast.Ident)
		if !ok {
			return ""
		}
		currentPackage, _, ok = m.resolveImportQualifier(qualifier.Name, imports)
		if !ok {
			return ""
		}
		name = t.Sel.Name
		if currentPackage == "time" && name == "Duration" {
			return "time.Duration"
		}
	default:
		return ""
	}
	key := currentPackage + "." + name
	if resolving[key] {
		return ""
	}
	if pkg, ok := m.loadPackage(currentPackage); ok {
		if declaration, ok := pkg.types[name]; ok {
			resolving[key] = true
			return m.flagUnderlyingType(declaration.expr, currentPackage, declaration.file.Imports, resolving)
		}
	}
	return ""
}

func enrichMixedLocalProviders(index *moduleIndex, cmd *model.Command) error {
	if !cmd.MixedTree() {
		return nil
	}
	bind := func(path, importPath string, params []*model.FunctionParameter, ancestors [][]*model.FunctionParameter) error {
		if !slices.ContainsFunc(params, func(p *model.FunctionParameter) bool { return p.MixedTail || p.TypedUnmatched }) {
			return nil
		}
		for _, p := range params {
			if p.Inherited || p.Generator.Func == nil || len(p.Generator.Inputs) == 0 {
				continue
			}
			for i, name := range p.Generator.Inputs {
				local := findParam(params, name)
				source := local
				if local != nil && local.Inherited {
					if local.InheritedFrom != "" {
						name = local.InheritedFrom
					}
					for _, ancestor := range ancestors {
						if candidate := findParam(ancestor, name); candidate != nil && !candidate.Inherited {
							source = candidate
							break
						}
					}
				}
				if source == nil || !source.IsMixedValueSource() {
					continue
				}
				if p.Generator.SignatureParams == nil {
					ref := p.Generator.Func
					providerPath := ref.ImportPath
					if providerPath == "" {
						providerPath = importPath
					}
					pkg, ok := index.loadPackage(providerPath)
					if !ok || pkg.funcs[ref.FunctionName] == nil {
						return fmt.Errorf("command %s: cannot resolve signature of provider %s for mixed flag %s", path, ref.FunctionName, name)
					}
					p.Generator.SignatureParams = index.resolveIndexedFuncParams(pkg.funcs[ref.FunctionName], providerPath, pkg.pkgName)
					p.Generator.MixedInputs = make(map[int]model.MixedProviderInput)
				}
				if i >= len(p.Generator.SignatureParams) {
					return fmt.Errorf("command %s: provider %s has no argument for mixed flag %s", path, p.Generator.Func.FunctionName, name)
				}
				mode, err := source.MixedProviderBinding(p.Generator.SignatureParams[i])
				if err != nil {
					return fmt.Errorf("command %s: provider %s: %w", path, p.Generator.Func.FunctionName, err)
				}
				if mode.Expand && i != len(p.Generator.Inputs)-1 {
					return fmt.Errorf("command %s: provider %s must bind mixed variadic flag %s as its final input", path, p.Generator.Func.FunctionName, name)
				}
				if local != nil && local.Inherited {
					mode.Accessor = local.MixedOwnerAccessor
					mode.Field = source.Name
				}
				p.Generator.MixedInputs[i] = mode
			}
		}
		return nil
	}

	if err := bind(cmd.MixedPath(), cmd.ImportPath, cmd.Parameters, nil); err != nil {
		return err
	}
	var visit func(*model.SubCommand, [][]*model.FunctionParameter) error
	visit = func(sc *model.SubCommand, ancestors [][]*model.FunctionParameter) error {
		if err := bind(sc.MixedPath(), sc.ImportPath, sc.Parameters, ancestors); err != nil {
			return err
		}
		next := append([][]*model.FunctionParameter{sc.Parameters}, ancestors...)
		for _, child := range sc.SubCommands {
			if err := visit(child, next); err != nil {
				return err
			}
		}
		return nil
	}
	for _, child := range cmd.SubCommands {
		if err := visit(child, [][]*model.FunctionParameter{cmd.Parameters}); err != nil {
			return err
		}
	}
	return nil
}

func findParam(params []*model.FunctionParameter, name string) *model.FunctionParameter {
	for _, p := range params {
		if p.Name == name {
			return p
		}
	}
	return nil
}

func resolveMixedInheritance(cmd *model.Command) error {
	if !cmd.MixedTree() {
		return nil
	}
	for _, p := range cmd.Parameters {
		if p.MixedFlag && p.Inherited {
			return fmt.Errorf("command %s: flag %s cannot inherit at the root", cmd.MixedPath(), p.Name)
		}
	}
	type owner struct {
		path, accessor string
		params         []*model.FunctionParameter
	}
	var visit func(*model.SubCommand, []owner) error
	visit = func(sc *model.SubCommand, ancestors []owner) error {
		if sc.MixedMode() {
			for _, p := range sc.Parameters {
				if !p.Inherited {
					continue
				}
				name := p.Name
				if p.InheritedFrom != "" {
					name = p.InheritedFrom
				}
				var source *model.FunctionParameter
				var found owner
				for _, ancestor := range ancestors {
					source = findParam(ancestor.params, name)
					if source == nil {
						continue
					}
					if !source.Inherited {
						found = ancestor
						break
					}
					if source.InheritedFrom != "" {
						name = source.InheritedFrom
					}
					source = nil
				}
				if source == nil {
					return fmt.Errorf("command %s: inherited parameter %s has no ancestor declaration", sc.MixedPath(), p.Name)
				}
				if p.CanonicalTypeKey != "" && source.CanonicalTypeKey != "" && p.CanonicalTypeKey != source.CanonicalTypeKey {
					return fmt.Errorf("command %s: inherited parameter %s has type %s but %s declares %s", sc.MixedPath(), p.Name, p.Type, found.path, source.Type)
				}
				if p.MixedFlag && (source.IsPositional || source.HasGenerator() || source.HasConstructor() || source.IsUnmatchedArgv || source.IsFlagPresence()) {
					return fmt.Errorf("command %s: inherited mixed flag %s requires an ancestor CLI flag", sc.MixedPath(), p.Name)
				}
				if p.MixedFlag && !source.MixedFlag {
					source.MixedInheritedSource = true
				}
				p.MixedOwnerPath, p.MixedOwnerAccessor, p.MixedOwnerField = found.path, found.accessor, source.Name
			}
		}
		next := append([]owner{{sc.MixedPath(), sc.SubCommandStructName, sc.Parameters}}, ancestors...)
		for _, child := range sc.SubCommands {
			if err := visit(child, next); err != nil {
				return err
			}
		}
		return nil
	}
	for _, child := range cmd.SubCommands {
		if err := visit(child, []owner{{cmd.MixedPath(), "RootCmd", cmd.Parameters}}); err != nil {
			return err
		}
	}
	return nil
}
