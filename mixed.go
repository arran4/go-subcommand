package go_subcommand

import (
	"fmt"
	"strings"

	"github.com/arran4/go-subcommand/model"
)

type mixedFlagView struct {
	Param               *model.FunctionParameter
	Short, Long         []string
	PlusShort, PlusLong []string
}

type mixedScopeView struct {
	Path, Parent, Backend string
	Mode, CaptureUnknown  bool
	Slots                 int
	TailMin, TailMax      int
	StringTail, MixedTail bool
	Children              []mixedChild
	Flags                 []mixedFlagView
	Applies               []mixedFlagOwner
	Tail                  []mixedFlagOwner
	ScalarInputs          []mixedFlagOwner
	RequiredInputs        []mixedFlagOwner
}

type mixedChild struct{ Name, Path string }
type mixedFlagOwner struct{ Scope, Name, Accessor string }

func mixedLocalFlags(params []*model.FunctionParameter) []*model.FunctionParameter {
	var flags []*model.FunctionParameter
	for _, p := range params {
		if isMixedOption(p) && !p.Inherited {
			flags = append(flags, p)
		}
	}
	return flags
}

func isMixedOption(p *model.FunctionParameter) bool {
	return !p.IsPositional && !p.HasGenerator() && !p.HasConstructor() && !p.IsFlagPresence() && !p.IsUnmatchedArgv
}

func mixedOwners(value any) []mixedFlagOwner {
	switch c := value.(type) {
	case *model.Command:
		return []mixedFlagOwner{{Scope: c.MixedPath()}}
	case *model.SubCommand:
		scopes := []mixedFlagOwner{{Scope: c.MixedPath()}}
		for p := c.Parent; p != nil; p = p.Parent {
			scopes = append(scopes, mixedFlagOwner{Scope: p.MixedPath(), Accessor: p.SubCommandStructName})
		}
		return append(scopes, mixedFlagOwner{Scope: c.Command.MixedPath(), Accessor: "RootCmd"})
	}
	return nil
}

func mixedScopes(root *model.Command) []mixedScopeView {
	paramsByScope := make(map[string][]*model.FunctionParameter)
	var scopes []mixedScopeView
	var visit func(string, string, string, bool, []*model.FunctionParameter, []*model.SubCommand, []mixedFlagOwner, []*model.ExecutionStep)
	visit = func(path, parent, backend string, mode bool, params []*model.FunctionParameter, children []*model.SubCommand, owners []mixedFlagOwner, steps []*model.ExecutionStep) {
		v := mixedScopeView{Path: path, Parent: parent, Backend: backend, Mode: mode}
		paramsByScope[path] = params
		byName := make(map[string]mixedFlagOwner)
		for _, p := range params {
			if p.IsPositional && !p.IsVarArg && !p.Inherited && p.PositionalArgIndex > v.Slots {
				v.Slots = p.PositionalArgIndex
			}
			v.StringTail = v.StringTail || p.IsVarArg && !p.MixedTail
			if p.MixedTail {
				v.MixedTail = true
				v.TailMin, v.TailMax = p.VarArgMin, p.VarArgMax
			}
			v.CaptureUnknown = v.CaptureUnknown || p.IsUnmatchedArgv
			if !isMixedOption(p) {
				continue
			}
			owner := mixedFlagOwner{Scope: path, Name: p.Name}
			if !p.Inherited {
				v.Flags = append(v.Flags, mixedFlagNames(p))
			} else if p.MixedOwnerPath != "" {
				owner = mixedFlagOwner{Scope: p.MixedOwnerPath, Name: p.MixedOwnerField}
			} else {
				name := p.Name
				if p.InheritedFrom != "" {
					name = p.InheritedFrom
				}
				for _, ancestor := range owners[1:] {
					for _, inherited := range paramsByScope[ancestor.Scope] {
						if inherited.Name == name && !inherited.Inherited && isMixedOption(inherited) {
							owner = mixedFlagOwner{Scope: ancestor.Scope, Name: name}
							break
						}
					}
					if owner.Scope != path {
						break
					}
				}
			}
			byName[p.Name] = owner
			if p.Inherited && p.Required {
				v.RequiredInputs = append(v.RequiredInputs, owner)
			}
			v.Applies = append(v.Applies, owner)
			if p.MixedFlag {
				v.Tail = append(v.Tail, owner)
			}
		}
		if mode {
			mixedDependencyFlags(root.MixedPath(), &v, params, byName, steps, paramsByScope)
		}
		for _, child := range children {
			v.Children = append(v.Children, mixedChild{strings.ToLower(child.SubCommandName), child.MixedPath()})
			for _, alias := range child.Aliases {
				v.Children = append(v.Children, mixedChild{strings.ToLower(alias), child.MixedPath()})
			}
		}
		scopes = append(scopes, v)
		for _, child := range children {
			visit(child.MixedPath(), path, child.ResolvedCLIParser, child.MixedMode(), child.Parameters, child.SubCommands, mixedOwners(child), child.EffectiveExecutionSteps())
		}
	}
	visit(root.MixedPath(), "", root.ResolvedCLIParser, root.MixedMode(), root.Parameters, root.SubCommands, mixedOwners(root), root.EffectiveExecutionSteps())
	return scopes
}

func mixedDependencyFlags(root string, v *mixedScopeView, params []*model.FunctionParameter, byName map[string]mixedFlagOwner, steps []*model.ExecutionStep, paramsByScope map[string][]*model.FunctionParameter) {
	providers := make(map[*model.SharedProviderConfig]bool)
	applies := make(map[mixedFlagOwner]bool)
	scalars := make(map[mixedFlagOwner]bool)
	for _, owner := range v.Applies {
		applies[owner] = true
	}
	v.Applies = v.Applies[:0]
	for _, p := range params {
		owner, ok := byName[p.Name]
		if ok && applies[owner] {
			v.Applies = append(v.Applies, owner)
			applies[owner] = false
		}
	}
	for _, owner := range v.Applies {
		applies[owner] = true
	}
	record := func(owner mixedFlagOwner, aggregate bool) {
		for _, candidate := range paramsByScope[owner.Scope] {
			if candidate.Name != owner.Name || !isMixedOption(candidate) || candidate.Inherited {
				continue
			}
			if !applies[owner] {
				applies[owner] = true
				v.Applies = append(v.Applies, owner)
			}
			if candidate.IsMixedValueSource() && !aggregate && !scalars[owner] {
				scalars[owner] = true
				v.ScalarInputs = append(v.ScalarInputs, owner)
			}
			break
		}
	}

	var visitProvider func(*model.SharedProviderConfig)
	visitInput := func(in model.DependencyInput) {
		if in.Kind == model.DependencyInputProvider {
			visitProvider(in.Provider)
			return
		}
		scope := root
		if in.ParamOwnerPath != "" && in.ParamOwnerPath != "<root>" {
			scope += " " + strings.ReplaceAll(in.ParamOwnerPath, "/", " ")
		} else if in.ParamOwnerPath == "" {
			record(byName[in.ParamName], in.AggregateMixed)
			return
		}
		record(mixedFlagOwner{Scope: scope, Name: in.ParamName}, in.AggregateMixed)
	}
	visitProvider = func(p *model.SharedProviderConfig) {
		if p == nil || providers[p] {
			return
		}
		providers[p] = true
		for _, in := range p.ResolvedInputs {
			visitInput(in)
		}
	}
	for _, step := range steps {
		visitProvider(step.Provider)
		for _, in := range step.Inputs {
			visitInput(in)
		}
	}
	for _, param := range params {
		visitProvider(param.SharedProvider)
		for i, input := range param.Generator.Inputs {
			if mode, isMixed := param.Generator.MixedInputs[i]; isMixed {
				record(byName[input], mode.Aggregate)
			}
		}
	}
}

func mixedFlagNames(p *model.FunctionParameter) mixedFlagView {
	plus := plusMinusParameterNames(p)
	v := mixedFlagView{Param: p, PlusShort: plus.Short, PlusLong: plus.Long}
	names := append([]string{p.Name}, p.FlagAliases...)
	seen := make(map[string]bool)
	for _, name := range names {
		if seen[name] || name == "" {
			continue
		}
		seen[name] = true
		if len(name) == 1 {
			v.Short = append(v.Short, name)
		} else {
			v.Long = append(v.Long, name)
		}
	}
	if p.MixedFlag && len(p.LongAliases) > 0 {
		v.Long = append([]string(nil), p.LongAliases...)
		v.Short = append([]string(nil), p.ShortAliases...)
	}
	return v
}

func configureMixedHelp(root *model.Command) {
	if !root.MixedTree() {
		return
	}
	scopes := mixedScopes(root)
	byPath := make(map[string]mixedScopeView, len(scopes))
	for _, s := range scopes {
		byPath[s.Path] = s
	}
	var visit func(*model.SubCommand)
	visit = func(sc *model.SubCommand) {
		if sc.MixedMode() {
			s := byPath[sc.MixedPath()]
			sc.MixedDisplayParameters = make([]*model.FunctionParameter, 0, len(s.Applies)+len(sc.Parameters))
			for _, owner := range s.Applies {
				for _, f := range byPath[owner.Scope].Flags {
					if f.Param.Name == owner.Name {
						sc.MixedDisplayParameters = append(sc.MixedDisplayParameters, f.Param)
						break
					}
				}
			}
			for _, p := range sc.Parameters {
				if !isMixedOption(p) {
					sc.MixedDisplayParameters = append(sc.MixedDisplayParameters, p)
				}
			}
		}
		for _, child := range sc.SubCommands {
			visit(child)
		}
	}
	for _, child := range root.SubCommands {
		visit(child)
	}
}

func mixedBindingImports(params []*model.FunctionParameter) []templateImport {
	var imports []templateImport
	for _, p := range mixedLocalFlags(params) {
		call := p.ParserCall("value")
		if strings.Contains(call, "time.") {
			imports = append(imports, templateImport{Path: "time"})
		}
		if strings.Contains(call, "strconv.") {
			imports = append(imports, templateImport{Path: "strconv"})
		}
		if p.IsReader() && p.CanonicalBaseType() == "io.ReadCloser" {
			imports = append(imports, templateImport{Path: "io"})
		}
	}
	return imports
}

func stageMixedPositionalIO(root *model.Command) {
	mark := func(params []*model.FunctionParameter) {
		for _, p := range params {
			if p.IsPositional && (p.IsReader() || p.IsWriter()) {
				p.DeferPositionalIO = true
			}
		}
	}
	if root.MixedMode() {
		mark(root.Parameters)
	}
	var visit func(*model.SubCommand)
	visit = func(sc *model.SubCommand) {
		if sc.MixedMode() {
			mark(sc.Parameters)
		}
		for _, child := range sc.SubCommands {
			visit(child)
		}
	}
	for _, child := range root.SubCommands {
		visit(child)
	}
}

func validateMixedFlags(root *model.Command) error {
	if !root.MixedTree() {
		return nil
	}
	for _, scope := range mixedScopes(root) {
		seen := make(map[string]string)
		add := func(prefix string, names []string, param string) error {
			for _, name := range names {
				alias := prefix + name
				if first, ok := seen[alias]; ok && first != param {
					return fmt.Errorf("command %s: flag %s is declared by both %s and %s", scope.Path, alias, first, param)
				}
				seen[alias] = param
			}
			return nil
		}
		for _, f := range scope.Flags {
			short, long, shortPrefix := f.Short, f.Long, "-"
			switch scope.Backend {
			case "plus-minus":
				short, long = f.PlusShort, f.PlusLong
			case "go-flag":
				shortPrefix = "--"
			}
			if err := add(shortPrefix, short, f.Param.Name); err != nil {
				return err
			}
			if err := add("--", long, f.Param.Name); err != nil {
				return err
			}
		}
	}
	return nil
}
