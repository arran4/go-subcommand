package go_subcommand

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/arran4/go-subcommand/model"
)

// prepareDispatch assigns stable exported names from canonical paths, excluding
// the executable name. The root action is Root. Aliases retain their action's
// canonical path, including aliases that route to the root action.
func prepareDispatch(c *model.Command) error {
	seen := map[string]string{}
	assign := func(path, signature string, refs []model.TypeImportRef) (string, error) {
		parts := strings.Fields(path)
		name := "Root"
		if len(parts) > 1 {
			name = model.DispatchMethodName(strings.Join(parts[1:], " "))
		}
		if !token.IsIdentifier(name) || !ast.IsExported(name) {
			return "", fmt.Errorf("command %q: invalid dispatcher method %q", path, name)
		}
		if previous, ok := seen[name]; ok && previous != path {
			return "", fmt.Errorf("dispatcher method %s collides for commands %q and %q", name, previous, path)
		}
		seen[name] = path
		if signature == "" {
			return "", fmt.Errorf("command %q: parser does not supply the Go action signature required for separated generation", path)
		}
		expr, err := parser.ParseExpr(signature)
		if err != nil {
			return "", fmt.Errorf("command %q: invalid action signature: %w", path, err)
		}
		var inaccessible string
		ast.Inspect(expr, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && !ast.IsExported(sel.Sel.Name) {
				inaccessible = sel.Sel.Name
			}
			switch v := n.(type) {
			case *ast.StructType:
				for _, f := range v.Fields.List {
					for _, name := range f.Names {
						if !ast.IsExported(name.Name) {
							inaccessible = name.Name
						}
					}
				}
			case *ast.InterfaceType:
				for _, f := range v.Methods.List {
					for _, name := range f.Names {
						if !ast.IsExported(name.Name) {
							inaccessible = name.Name
						}
					}
				}
			}
			return true
		})
		for _, ref := range refs {
			if ref.PackageName == "main" {
				inaccessible = "type in package main"
			}
		}
		if inaccessible != "" {
			return "", fmt.Errorf("command %q: inaccessible dispatcher signature type %s; use exported types in an importable package", path, inaccessible)
		}
		return name, nil
	}
	var err error
	if c.FunctionName != "" {
		if c.CommandPackageName == "main" && c.ImportPath != c.PackagePath+"/cmd/"+c.MainCmdName {
			return fmt.Errorf("command %q: action in package main must be defined in the generated executable package; use an importable action package", c.MainCmdName)
		}
		if c.ActionSignatureError != "" {
			return fmt.Errorf("command %q: %s", c.MainCmdName, c.ActionSignatureError)
		}
		c.DispatchMethod, err = assign(c.ActionCanonicalPath, c.ActionSignature, c.ActionTypeImports)
		if err != nil {
			return err
		}
	}
	var walk func([]*model.SubCommand) error
	walk = func(children []*model.SubCommand) error {
		for _, sc := range children {
			if sc.SubCommandStructName == "ErrDispatcherMethodNotImplemented" {
				return fmt.Errorf("command %q: generated command type conflicts with ErrDispatcherMethodNotImplemented", sc.ProgName())
			}
			if sc.SubCommandFunctionName != "" {
				if sc.SubCommandPackageName == "main" && sc.ImportPath != c.PackagePath+"/cmd/"+c.MainCmdName {
					return fmt.Errorf("command %q: action in package main must be defined in the generated executable package; use an importable action package", sc.ProgName())
				}
				if sc.ActionSignatureError != "" {
					return fmt.Errorf("command %q: %s", sc.ProgName(), sc.ActionSignatureError)
				}
				sc.DispatchMethod, err = assign(sc.ActionCanonicalPath, sc.ActionSignature, sc.ActionTypeImports)
				if err != nil {
					return err
				}
			}
			if err := walk(sc.SubCommands); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(c.SubCommands)
}

func dispatchSignature(value any) string {
	var signature string
	var refs []model.TypeImportRef
	var imports fileImports
	switch v := value.(type) {
	case *model.Command:
		signature, refs, imports = v.ActionSignature, v.ActionTypeImports, commandImports(v, v.ImportPath)
	case *model.SubCommand:
		signature, refs, imports = v.ActionSignature, v.ActionTypeImports, subCommandImports(v, v.ImportPath)
	}
	return strings.TrimPrefix(rewriteTypeExprQualifiers(signature, refs, "", "", importIdentifiers(imports)), "func")
}

type forwardingAction struct {
	Method, Signature, Call string
	ReturnsError            bool
}
type forwardingAdapter struct {
	Imports fileImports
	Actions []forwardingAction
}

func dispatcherAdapter(c *model.Command) (*forwardingAdapter, error) {
	type action struct {
		method, signature, path, pkg, fn string
		refs                             []model.TypeImportRef
	}
	var actions []action
	if c.FunctionName != "" {
		actions = append(actions, action{c.DispatchMethod, c.ActionSignature, c.ImportPath, c.CommandPackageName, c.FunctionName, c.ActionTypeImports})
	}
	var walk func([]*model.SubCommand)
	walk = func(children []*model.SubCommand) {
		for _, sc := range children {
			if sc.SubCommandFunctionName != "" {
				actions = append(actions, action{sc.DispatchMethod, sc.ActionSignature, sc.ImportPath, sc.SubCommandPackageName, sc.SubCommandFunctionName, sc.ActionTypeImports})
			}
			walk(sc.SubCommands)
		}
	}
	walk(c.SubCommands)
	var imports []templateImport
	for _, a := range actions {
		if a.path != "" && a.pkg != "main" {
			imports = append(imports, templateImport{Path: a.path, Alias: a.pkg})
		}
		addTypeImportRefs(&imports, "", "", a.refs, "")
	}
	for i, imp := range imports {
		preferred := imp.Alias
		if preferred == "" {
			preferred = path.Base(imp.Path)
		}
		if preferred == "defaultDispatcher" {
			imports[i].Alias = "dispatcherActions"
		}
	}
	result := &forwardingAdapter{Imports: deduplicateAndSortImports(imports)}
	identifiers := importIdentifiers(result.Imports)
	seen := map[string]bool{}
	for _, a := range actions {
		if seen[a.method] {
			continue
		}
		seen[a.method] = true

		ft, args, err := namedDispatchSignature(a.signature, a.refs, identifiers)
		if err != nil {
			return nil, err
		}
		signature, err := formatDispatchType(ft)
		if err != nil {
			return nil, err
		}

		call := a.fn
		if a.pkg != "main" && a.path != "" {
			call = identifiers[a.path] + "." + call
		}
		call += "(" + strings.Join(args, ", ") + ")"
		result.Actions = append(result.Actions, forwardingAction{a.method, strings.TrimPrefix(signature, "func"), call, ft.Results != nil && len(ft.Results.List) > 0})
	}
	return result, nil
}

func dispatchActionName(value any) string {
	switch v := value.(type) {
	case *model.Command:
		return strings.ToLower(v.MainCmdName)
	case *model.SubCommand:
		return strings.ToLower(v.SubCommandName)
	}
	return "command"
}

// Dispatch-local names cannot hide imported parser/provider/type packages.
func dispatchLocalName(value any, preferred string) string {
	var imports fileImports
	switch v := value.(type) {
	case *model.Command:
		imports = commandImports(v, v.ImportPath)
	case *model.SubCommand:
		imports = subCommandImports(v, v.ImportPath)
	}
	used := map[string]bool{}
	for _, name := range importIdentifiers(imports) {
		used[name] = true
	}
	return uniqueImportIdentifier(preferred, used)
}

// namedDispatchSignature shares exact signature/alias and parameter naming
// between the production forwarding adapter and test-only receivers.
func namedDispatchSignature(signature string, refs []model.TypeImportRef, identifiers map[string]string) (*ast.FuncType, []string, error) {
	expr, err := parser.ParseExpr(rewriteTypeExprQualifiers(signature, refs, "", "", identifiers))
	if err != nil {
		return nil, nil, err
	}
	ft, ok := expr.(*ast.FuncType)
	if !ok {
		return nil, nil, fmt.Errorf("invalid action signature %q", signature)
	}
	used := map[string]bool{"receiver": true, "result": true}
	for _, name := range identifiers {
		used[name] = true
	}
	var args []string
	for i, field := range ft.Params.List {
		name := uniqueImportIdentifier(fmt.Sprintf("arg%d", i), used)
		used[name] = true
		field.Names = []*ast.Ident{ast.NewIdent(name)}
		if _, ok := field.Type.(*ast.Ellipsis); ok {
			name += "..."
		}
		args = append(args, name)
	}
	return ft, args, nil
}

func formatDispatchType(expr ast.Expr) (string, error) {
	var buf bytes.Buffer
	if err := format.Node(&buf, token.NewFileSet(), expr); err != nil {
		return "", err
	}
	return buf.String(), nil
}

type dispatchTestArgument struct{ Name, Type, Field, Expected string }
type dispatchTestView struct {
	Imports                                                 fileImports
	Name, ReceiverType, Method, Signature, ReceiverName     string
	HasAction, HasUnmatchedArgv, ReturnsError               bool
	Path, Args                                              []string
	Arguments                                               []dispatchTestArgument
	BoundCommand, CanonicalPath, SkipExecution, SkipMissing string
}

// dispatchTest renders the existing execution/help assertions with a controlled
// structural receiver. Required custom values and business dependencies are
// explicitly deferred to application fixtures, never real action calls.
func dispatchTest(value any) (*dispatchTestView, error) {
	v := &dispatchTestView{Name: "Root", BoundCommand: "root", SkipExecution: generatedTestSkip(value)}
	var root *model.Command
	var params []*model.FunctionParameter
	var signature string
	var refs []model.TypeImportRef
	var steps []*model.ExecutionStep
	var mixedApplicable []*model.FunctionParameter
	var ancestors []*model.SubCommand
	switch c := value.(type) {
	case *model.Command:
		root = c
		params = c.ActionParameters()
		signature = c.ActionSignature
		refs = c.ActionTypeImports
		v.HasAction = c.FunctionName != ""
		v.ReturnsError = c.ReturnsError
		v.Method = c.DispatchMethod
		v.CanonicalPath = c.ActionCanonicalPath
		v.HasUnmatchedArgv = c.HasUnmatchedArgv()
		steps = c.EffectiveExecutionSteps()
		if c.DefaultRoute != "" {
			v.SkipExecution = "the default route selects another action; supply an application routing fixture"
			v.SkipMissing = v.SkipExecution
		}
	case *model.SubCommand:
		root = c.Command
		params = c.ActionParameters()
		signature = c.ActionSignature
		refs = c.ActionTypeImports
		v.Name = c.SubCommandStructName
		v.HasAction = c.SubCommandFunctionName != ""
		v.ReturnsError = c.ReturnsError
		v.Method = c.DispatchMethod
		v.CanonicalPath = c.ActionCanonicalPath
		v.Path = c.CommandPath()
		v.HasUnmatchedArgv = c.HasUnmatchedArgv()
		if c.MixedMode() {
			mixedApplicable = c.MixedDisplayParameters
		}
		steps = c.EffectiveExecutionSteps()
		ancestors = c.ParentAncestors()
		for i, part := range v.Path {
			structName := c.SubCommandStructName
			if i < len(ancestors) {
				structName = ancestors[i].SubCommandStructName
			}
			commands := "SubCommands"
			if i == 0 {
				commands = "Commands"
			}
			v.BoundCommand += fmt.Sprintf(".%s[%q]().(*%s)", commands, strings.ToLower(part), structName)
		}
	default:
		return nil, fmt.Errorf("unsupported generated test model %T", value)
	}
	v.ReceiverType = "test" + v.Name + "Dispatcher"
	imports := []templateImport{{Path: "testing", Fixed: true}}
	if v.HasAction {
		addTypeImportRefs(&imports, "", "", refs, "")
		if len(params) > 0 {
			imports = append(imports, templateImport{Path: "reflect", Fixed: true})
		}
	}
	v.Imports = deduplicateAndSortImports(imports)
	ids := importIdentifiers(v.Imports)
	used := map[string]bool{}
	for _, name := range ids {
		used[name] = true
	}
	v.ReceiverName = uniqueImportIdentifier("receiver", used)
	if v.HasAction {
		ft, _, err := namedDispatchSignature(signature, refs, ids)
		if err != nil {
			return nil, err
		}
		sig, err := formatDispatchType(ft)
		if err != nil {
			return nil, err
		}
		v.Signature = strings.TrimPrefix(sig, "func")
		for i, field := range ft.Params.List {
			typ := field.Type
			if variadic, ok := typ.(*ast.Ellipsis); ok {
				typ = &ast.ArrayType{Elt: variadic.Elt}
			}
			name := field.Names[0].Name
			typeName, err := formatDispatchType(typ)
			if err != nil {
				return nil, err
			}
			argument := dispatchTestArgument{Name: name, Type: typeName, Field: params[i].ValueFieldName()}
			if literal, ok := dispatchTestLiteral(params[i]); ok && !params[i].Inherited && !params[i].HasConstructor() && !params[i].HasGenerator() && !params[i].HasDefaultValue {
				argument.Expected = dispatchTestValue(typ, literal)
				if params[i].IsVarArg && params[i].VarArgMin > 1 {
					element := typ.(*ast.ArrayType).Elt
					item := dispatchTestValue(element, literal)
					argument.Expected = typeName + "{" + strings.Repeat(item+",", params[i].VarArgMin) + "}"
				}
			}
			v.Arguments = append(v.Arguments, argument)
		}
	}
	if len(steps) > 0 {
		v.SkipExecution = "provider, initializer or guard dependencies require an application fixture"
	}
	scopes := [][]*model.FunctionParameter{root.Parameters}
	for _, ancestor := range ancestors {
		scopes = append(scopes, ancestor.Parameters)
	}
	if len(v.Path) > 0 {
		scopes = append(scopes, params)
	}
	for scope, parameters := range scopes {
		if scope > 0 {
			v.Args = append(v.Args, strings.ToLower(v.Path[scope-1]))
		}
		for _, p := range parameters {
			if mixedApplicable != nil && scope < len(scopes)-1 && !slices.Contains(mixedApplicable, p) {
				continue
			}
			if p.HasGenerator() && !p.IsFlagPresence() {
				v.SkipExecution = "provider dependencies require an application fixture"
			}
			if p.Inherited || p.HasConstructor() || p.HasGenerator() || p.IsFlagPresence() || p.IsUnmatchedArgv || p.IsPositional {
				continue
			}
			seed, ok := dispatchTestSeed(p)
			if !ok {
				if p.Required {
					v.SkipMissing = "a required custom value needs an application-provided test input"
					v.SkipExecution = v.SkipMissing
				}
				continue
			}
			if p.OptionalValue && !p.IsBool() {
				v.Args = append(v.Args, p.PrimaryFlagName()+"="+seed)
				continue
			}
			v.Args = append(v.Args, p.PrimaryFlagName())
			if !p.IsBool() {
				v.Args = append(v.Args, seed)
			}
		}
	}
	for _, p := range params {
		if !p.IsPositional || p.Inherited || p.HasConstructor() || p.HasGenerator() {
			continue
		}
		seed, ok := dispatchTestSeed(p)
		if !ok {
			v.SkipMissing = "a positional custom value needs an application-provided test input"
			v.SkipExecution = v.SkipMissing
			continue
		}
		count := 1
		if p.IsVarArg && p.VarArgMin > count {
			count = p.VarArgMin
		}
		for i := 0; i < count; i++ {
			v.Args = append(v.Args, seed)
		}
	}
	return v, nil
}

func dispatchTestSeed(p *model.FunctionParameter) (string, bool) {
	if p.HasCustomParser() {
		return "", false
	}
	if p.IsReader() || p.IsWriter() {
		return "-", true
	}
	if p.IsDuration() {
		return "1s", true
	}
	switch p.BaseType() {
	case "string":
		return "test", true
	case "bool":
		return "true", true
	case "float32", "float64":
		return "1.5", true
	case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64", "uintptr":
		return "1", true
	}
	return "", false
}

func dispatchTestLiteral(p *model.FunctionParameter) (string, bool) {
	if p.IsReader() || p.IsWriter() {
		return "", false
	}
	seed, ok := dispatchTestSeed(p)
	if !ok {
		return "", false
	}
	if p.IsDuration() {
		return "1000000000", true
	}
	if p.BaseType() == "string" {
		return strconv.Quote(seed), true
	}
	return seed, true
}

func dispatchTestValue(typ ast.Expr, literal string) string {
	switch t := typ.(type) {
	case *ast.StarExpr:
		element, _ := formatDispatchType(t.X)
		return "&[]" + element + "{" + dispatchTestValue(t.X, literal) + "}[0]"
	case *ast.ArrayType:
		name, _ := formatDispatchType(typ)
		return name + "{" + dispatchTestValue(t.Elt, literal) + "}"
	default:
		name, _ := formatDispatchType(typ)
		return name + "(" + literal + ")"
	}
}

// Generated execution tests cannot invent valid custom conversions or external
// business resources. Keep routing/help tests and explicit application fixtures.
func generatedTestSkip(value any) string {
	var params []*model.FunctionParameter
	var steps []*model.ExecutionStep
	switch c := value.(type) {
	case *model.Command:
		params = c.Parameters
		steps = c.EffectiveExecutionSteps()
	case *model.SubCommand:
		params = c.Parameters
		steps = c.EffectiveExecutionSteps()
	}
	if len(steps) > 0 {
		return "provider, initializer or guard dependencies require an application fixture"
	}
	for _, p := range params {
		if p.HasGenerator() && !p.IsFlagPresence() {
			return "provider dependencies require an application fixture"
		}
		if p.MixedTail || p.TypedUnmatched {
			return "mixed arguments use the compiled application fixtures"
		}
		if p.HasCustomParser() {
			return "custom parsing requires application-provided test inputs"
		}
	}
	return ""
}
