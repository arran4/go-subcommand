package model

import (
	"reflect"
	"strings"
	"testing"
)

func TestFunctionParameterHelpers(t *testing.T) {
	tests := []struct {
		typ        string
		isSlice    bool
		isPointer  bool
		baseType   string
		isBool     bool
		isString   bool
		isDuration bool
	}{
		{"int", false, false, "int", false, false, false},
		{"*int", false, true, "int", false, false, false},
		{"[]int", true, false, "int", false, false, false},
		{"[]*int", true, true, "int", false, false, false},
		{"string", false, false, "string", false, true, false},
		{"*string", false, true, "string", false, true, false},
		{"[]string", true, false, "string", false, true, false},
		{"bool", false, false, "bool", true, false, false},
		{"*bool", false, true, "bool", true, false, false},
		{"time.Duration", false, false, "time.Duration", false, false, true},
		{"*time.Duration", false, true, "time.Duration", false, false, true},
		{"[]time.Duration", true, false, "time.Duration", false, false, true},
		{"[]*time.Duration", true, true, "time.Duration", false, false, true},
	}

	for _, tt := range tests {
		t.Run(tt.typ, func(t *testing.T) {
			p := &FunctionParameter{Type: tt.typ}

			if got := p.IsSlice(); got != tt.isSlice {
				t.Errorf("IsSlice() = %v, want %v", got, tt.isSlice)
			}
			if got := p.HasPointer(); got != tt.isPointer {
				t.Errorf("HasPointer() = %v, want %v", got, tt.isPointer)
			}
			if got := p.BaseType(); got != tt.baseType {
				t.Errorf("BaseType() = %v, want %v", got, tt.baseType)
			}
			if got := p.IsBool(); got != tt.isBool {
				t.Errorf("IsBool() = %v, want %v", got, tt.isBool)
			}
			if got := p.IsString(); got != tt.isString {
				t.Errorf("IsString() = %v, want %v", got, tt.isString)
			}
			if got := p.IsDuration(); got != tt.isDuration {
				t.Errorf("IsDuration() = %v, want %v", got, tt.isDuration)
			}
		})
	}
}

func TestFunctionParameterImportedTypeIdentity(t *testing.T) {
	p := FunctionParameter{
		Type:            "widgets.Widget",
		TypeImportPath:  "example.com/acme/widgets",
		TypePackageName: "widgets",
		TypeName:        "Widget",
	}
	if got := p.BaseType(); got != "widgets.Widget" {
		t.Fatalf("BaseType() = %q, want valid Go spelling %q", got, "widgets.Widget")
	}
	if got := p.CanonicalBaseType(); got != "example.com/acme/widgets.Widget" {
		t.Fatalf("CanonicalBaseType() = %q", got)
	}
	if got := p.CastCode("value"); got != "widgets.Widget(value)" {
		t.Fatalf("CastCode() = %q, want valid Go cast", got)
	}
	if got := p.GeneratedType(); got != "widgets.Widget" {
		t.Fatalf("GeneratedType() = %q, want source alias spelling", got)
	}
}

func TestFunctionParameterGenerationHelpers(t *testing.T) {
	tests := []struct {
		name        string
		parameter   FunctionParameter
		parserCall  string
		castCode    string
		description string
		generator   string
	}{
		{
			name:        "built in int",
			parameter:   FunctionParameter{Type: "int", Default: "3"},
			parserCall:  "strconv.Atoi(value)",
			castCode:    "value",
			description: "integer",
		},
		{
			name:        "unsigned width",
			parameter:   FunctionParameter{Type: "uint32"},
			parserCall:  "strconv.ParseUint(value, 10, 32)",
			castCode:    "uint32(value)",
			description: "uint32",
		},
		{
			name:        "custom parser and generator in imported package",
			parameter:   FunctionParameter{Type: "*Widget", Parser: ParserConfig{Type: ParserTypeCustom, Func: &FuncRef{CommandPackageName: "widgets", FunctionName: "Parse"}}, Generator: GeneratorConfig{Type: SourceTypeGenerator, Func: &FuncRef{CommandPackageName: "widgets", FunctionName: "Default"}}},
			parserCall:  "widgets.Parse(value)",
			castCode:    "Widget(value)",
			description: "Widget",
			generator:   "widgets.Default()",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.parameter.ParserCall("value"); got != tt.parserCall {
				t.Errorf("ParserCall() = %q, want %q", got, tt.parserCall)
			}
			if got := tt.parameter.CastCode("value"); got != tt.castCode {
				t.Errorf("CastCode() = %q, want %q", got, tt.castCode)
			}
			if got := tt.parameter.TypeDescription(); got != tt.description {
				t.Errorf("TypeDescription() = %q, want %q", got, tt.description)
			}
			if got := tt.parameter.GeneratorCall(); got != tt.generator {
				t.Errorf("GeneratorCall() = %q, want %q", got, tt.generator)
			}
		})
	}

	p := FunctionParameter{Name: "childDir", Inherited: true, InheritedFrom: "dir", Type: "string", Default: "tmp"}
	if got := p.ValueFieldName(); got != "dir" {
		t.Errorf("ValueFieldName() = %q, want dir", got)
	}
	sameName := FunctionParameter{Name: "sameDir", Inherited: true, Type: "string"}
	if got := sameName.ValueFieldName(); got != "sameDir" {
		t.Errorf("same-name ValueFieldName() = %q, want sameDir", got)
	}
	if got := p.DefaultString(); got != `(default: "tmp")` {
		t.Errorf("DefaultString() = %q", got)
	}
	p.Required = true
	if got := p.DefaultString(); got != "(required)" {
		t.Errorf("DefaultString() = %q", got)
	}
}

func TestGeneratorDependenciesRejectUnknownAndCycles(t *testing.T) {
	provider := func(name string, inputs ...string) *FunctionParameter {
		return &FunctionParameter{Name: name, Generator: GeneratorConfig{Type: SourceTypeGenerator, Inputs: inputs}}
	}
	if err := validateParameters([]*FunctionParameter{provider("a", "missing")}, "app"); err == nil {
		t.Fatal("unknown dependency accepted")
	}
	if err := validateParameters([]*FunctionParameter{provider("a", "b"), provider("b", "a")}, "app"); err == nil {
		t.Fatal("cycle accepted")
	}
	ordered := OrderedGenerators([]*FunctionParameter{provider("label", "prefix"), provider("prefix")})
	if len(ordered) != 2 || ordered[0].Name != "prefix" || ordered[1].Name != "label" {
		t.Fatalf("ordered providers = %#v", ordered)
	}
}

func TestOrderedGeneratorsExcludeFlagPresence(t *testing.T) {
	seen := &FunctionParameter{Name: "seen", Type: "map[string]bool", Generator: GeneratorConfig{Type: SourceTypeFlagPresence}}
	first := &FunctionParameter{Name: "first", Generator: GeneratorConfig{Type: SourceTypeGenerator, Inputs: []string{"seen"}}}
	second := &FunctionParameter{Name: "second", Generator: GeneratorConfig{Type: SourceTypeGenerator, Inputs: []string{"first", "seen"}}}
	parameters := []*FunctionParameter{second, first, seen}
	if err := validateParameters(parameters, "app"); err != nil {
		t.Fatal(err)
	}
	ordered := OrderedGenerators(parameters)
	if len(ordered) != 2 || ordered[0] != first || ordered[1] != second {
		t.Fatalf("providers=%v", ordered)
	}
}

func TestPointerFlagUsage(t *testing.T) {
	tests := []struct {
		name      string
		parameter FunctionParameter
		flag      string
		def       string
	}{
		{"unset", FunctionParameter{Name: "comment", Type: "*string", FlagAliases: []string{"comment", "c"}, Default: "nil", HasDefaultValue: true}, "--comment, -c *string", "(default: <unset>)"},
		{"empty", FunctionParameter{Name: "label", Type: "*string", HasDefaultValue: true}, "--label *string", `(default: "")`},
		{"explicit default", FunctionParameter{Name: "label", Type: "*string", HasDefaultValue: true, Default: "light"}, "--label *string", "(default: light)"},
		{"optional nil string", FunctionParameter{Name: "label", Type: "*string", OptionalValue: true, HasDefaultValue: true, Default: "nil"}, "--label [=*string]", "(default: <unset>)"},
		{"required", FunctionParameter{Name: "count", Type: "*int", Required: true}, "--count *int", "(required)"},
		{"boolean", FunctionParameter{Name: "maybe", Type: "*bool"}, "--maybe *bool", ""},
		{"double pointer optional", FunctionParameter{Name: "tri", Type: "**string", OptionalValue: true}, "--tri [=**string]", ""},
		{"slice pointer optional", FunctionParameter{Name: "items", Type: "[]*string", OptionalValue: true}, "--items [=[]*string]", ""},
		{"nil slice", FunctionParameter{Name: "items", Type: "[]string", Default: "nil", HasDefaultValue: true}, "--items []string", "(default: <unset>)"},
		{"implicit pointer", FunctionParameter{Name: "label", Type: "*string"}, "--label *string", ""},
		{"scalar default nil string", FunctionParameter{Name: "label", Type: "string", Default: "nil", HasDefaultValue: true}, "--label string", `(default: "nil")`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.parameter.FlagString(); got != tt.flag {
				t.Errorf("FlagString() = %q, want %q", got, tt.flag)
			}
			if got := tt.parameter.UsageDefaultString(); got != tt.def {
				t.Errorf("UsageDefaultString() = %q, want %q", got, tt.def)
			}
		})
	}
}

func TestFunctionParameterUsageStreamHelp(t *testing.T) {
	tests := []struct {
		name        string
		parameter   FunctionParameter
		wantDefault string
		wantHelp    string
	}{
		{
			name:        "reader default",
			parameter:   FunctionParameter{Type: "io.Reader", Default: "-", HasDefaultValue: true, Description: "Input"},
			wantDefault: "(default: stdin via '-')",
			wantHelp:    "Input; use '-' for stdin",
		},
		{
			name:        "writer explicit stream",
			parameter:   FunctionParameter{Type: "io.WriteCloser", Description: "Output"},
			wantDefault: "",
			wantHelp:    "Output; use '-' for stdout",
		},
		{
			name:        "ordinary parameter",
			parameter:   FunctionParameter{Type: "string", Default: "-", HasDefaultValue: true, Description: "Path"},
			wantDefault: `(default: "-")`,
			wantHelp:    "Path",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.parameter.UsageDefaultString(); got != tt.wantDefault {
				t.Errorf("UsageDefaultString() = %q, want %q", got, tt.wantDefault)
			}
			if got := tt.parameter.UsageDescription(); got != tt.wantHelp {
				t.Errorf("UsageDescription() = %q, want %q", got, tt.wantHelp)
			}
		})
	}
}

func TestRequiredFlagPresentIgnoresInheritedParameters(t *testing.T) {
	params := []*FunctionParameter{
		{Name: "inherited", Required: true, Inherited: true},
	}
	if requiredFlagPresent(params) {
		t.Fatal("inherited required parameter must not be treated as a local required flag")
	}

	params = append(params, &FunctionParameter{Name: "local", Required: true})
	if !requiredFlagPresent(params) {
		t.Fatal("local required parameter must be treated as a required flag")
	}
}

func TestCommandAndSubCommandHelpers(t *testing.T) {
	rootDir := &FunctionParameter{Name: "rootDir", Type: "string", FlagAliases: []string{"root-dir"}, Default: "/tmp", Description: "root directory", DeclaredIn: "app", Required: true}
	root := &Command{
		MainCmdName:        "app",
		ImportPath:         "example.com/tools/app",
		CommandPackageName: "command",
		Parameters:         []*FunctionParameter{rootDir},
	}
	parentDir := &FunctionParameter{Name: "dir", Type: "string", FlagAliases: []string{"d", "dir"}, Default: ".", Description: "working directory", DeclaredIn: "parent"}
	parent := &SubCommand{Command: root, SubCommandName: "parent", Parameters: []*FunctionParameter{parentDir}}
	childDir := &FunctionParameter{Name: "d", Type: "string", DeclaredIn: "parent", InheritedFrom: "dir"}
	target := &FunctionParameter{Name: "target", Type: "string", IsPositional: true, PositionalArgIndex: 0, DeclaredIn: "child"}
	child := &SubCommand{
		Command:               root,
		Parent:                parent,
		SubCommandName:        "child",
		ImportPath:            "example.com/tools/app/child",
		SubCommandPackageName: "type",
		Parameters:            []*FunctionParameter{childDir, target},
	}
	parent.SubCommands = []*SubCommand{child}
	root.SubCommands = []*SubCommand{parent}

	root.ResolveInheritance()
	if childDir.Description != parentDir.Description || childDir.Default != parentDir.Default || !reflect.DeepEqual(childDir.FlagAliases, parentDir.FlagAliases) {
		t.Fatalf("inherited parameter = %#v, want values from %#v", childDir, parentDir)
	}
	if !root.HasRequiredFlags() || parent.HasRequiredFlags() {
		t.Fatal("required flag detection did not distinguish root and parent flags")
	}
	if pathReq := child.PathRequiredFlags(); len(pathReq) != 1 || pathReq[0].Name != "rootDir" {
		t.Fatalf("child.PathRequiredFlags() = %#v, want [rootDir]", pathReq)
	}
	if !child.HasPathRequiredFlags() {
		t.Fatal("child.HasPathRequiredFlags() = false, want true")
	}
	root.ResolvedCLIParser = "plus-minus"
	if !child.HasPlusMinusInHierarchy() || !root.HasPlusMinusInHierarchy() {
		t.Fatal("HasPlusMinusInHierarchy() should be true when root is plus-minus")
	}
	if got := root.ImportAlias(); got != "command" {
		t.Errorf("Command.ImportAlias() = %q, want command", got)
	}
	if got := child.ImportAlias(); got != "type" {
		t.Errorf("SubCommand.ImportAlias() = %q, want type", got)
	}

	// Test scope identity for shadowed vs inherited required flags
	rootToken := &FunctionParameter{Name: "token", Type: "string", Required: true, DeclaredIn: "app"}
	rootScopeCmd := &Command{
		MainCmdName:       "app",
		ResolvedCLIParser: "plus-minus",
		Parameters:        []*FunctionParameter{rootToken},
	}
	// Case A: child shadows token with independent optional parameter
	shadowParam := &FunctionParameter{Name: "token", Type: "string", Required: false, DeclaredIn: "shadow"}
	shadowChild := &SubCommand{
		Command:              rootScopeCmd,
		SubCommandName:       "shadow",
		SubCommandStructName: "ShadowCmd",
		ResolvedCLIParser:    "plus-minus",
		Parameters:           []*FunctionParameter{shadowParam},
	}
	shadowReqs := shadowChild.PathRequiredFlags()
	if len(shadowReqs) != 1 || shadowReqs[0].Name != "token" {
		t.Fatalf("shadowChild.PathRequiredFlags() = %#v, want 1 flag for root token", shadowReqs)
	}
	if len(shadowReqs[0].Satisfiers) != 1 || shadowReqs[0].Satisfiers[0].Accessor != "RootCmd" {
		t.Fatalf("shadowChild Root token satisfiers = %#v, want only RootCmd satisfier", shadowReqs[0].Satisfiers)
	}

	// Case B: child shadows token with independent REQUIRED parameter
	bothReqParam := &FunctionParameter{Name: "token", Type: "string", Required: true, DeclaredIn: "bothreq"}
	bothReqChild := &SubCommand{
		Command:              rootScopeCmd,
		SubCommandName:       "bothreq",
		SubCommandStructName: "BothReqCmd",
		ResolvedCLIParser:    "plus-minus",
		Parameters:           []*FunctionParameter{bothReqParam},
	}
	bothReqs := bothReqChild.PathRequiredFlags()
	if len(bothReqs) != 2 {
		t.Fatalf("bothReqChild.PathRequiredFlags() len = %d, want 2 distinct required flags", len(bothReqs))
	}
	if bothReqs[0].DeclaringCommand != "app" || len(bothReqs[0].Satisfiers) != 1 || bothReqs[0].Satisfiers[0].Accessor != "RootCmd" {
		t.Fatalf("bothReqs[0] = %#v, want app declaration with RootCmd satisfier", bothReqs[0])
	}
	if bothReqs[1].DeclaringCommand != "bothreq" || len(bothReqs[1].Satisfiers) != 1 || bothReqs[1].Satisfiers[0].Accessor != "" {
		t.Fatalf("bothReqs[1] = %#v, want bothreq declaration with self satisfier", bothReqs[1])
	}

	// Case C: child inherits token from parent
	inheritedParam := &FunctionParameter{Name: "token", Type: "string", Inherited: true, InheritedFrom: "token", DeclaredIn: "app"}
	inheritedChild := &SubCommand{
		Command:              rootScopeCmd,
		SubCommandName:       "inherited",
		SubCommandStructName: "InheritedCmd",
		ResolvedCLIParser:    "plus-minus",
		Parameters:           []*FunctionParameter{inheritedParam},
	}
	inheritedReqs := inheritedChild.PathRequiredFlags()
	if len(inheritedReqs) != 1 {
		t.Fatalf("inheritedChild.PathRequiredFlags() len = %d, want 1", len(inheritedReqs))
	}
	if len(inheritedReqs[0].Satisfiers) != 2 {
		t.Fatalf("inheritedChild Root token satisfiers len = %d, want 2 (RootCmd and self)", len(inheritedReqs[0].Satisfiers))
	}
	if inheritedReqs[0].Satisfiers[0].Accessor != "RootCmd" || inheritedReqs[0].Satisfiers[1].Accessor != "" {
		t.Fatalf("inheritedChild satisfiers = %#v, want RootCmd and self", inheritedReqs[0].Satisfiers)
	}
	if got := child.SubCommandSequence(); got != "parent child" {
		t.Errorf("SubCommandSequence() = %q", got)
	}
	if got := child.ParentCmdName(); got != "parent" {
		t.Errorf("ParentCmdName() = %q", got)
	}
	if !parent.HasSubcommands() || child.HasSubcommands() {
		t.Error("HasSubcommands() returned incorrect values")
	}
	if got := child.ProgName(); got != "app parent child" {
		t.Errorf("ProgName() = %q", got)
	}
	if got := child.FullUsageString(); got != "app [flags...] parent [flags...] child [flags...] <target>" {
		t.Errorf("FullUsageString() = %q", got)
	}

	all := child.AllParameters()
	if len(all) != 3 || all[0] != childDir || all[1] != target || all[2] != rootDir {
		t.Errorf("AllParameters() = %#v, want child inherited, target, root", all)
	}
	groups := child.ParameterGroups()
	gotGroups := make([]string, len(groups))
	for i, group := range groups {
		gotGroups[i] = group.CommandName
	}
	if want := []string{"app", "parent"}; !reflect.DeepEqual(gotGroups, want) {
		t.Errorf("ParameterGroups() = %v, want %v", gotGroups, want)
	}
	if child.MaxFlagLength() == 0 || child.MaxDefaultLength() == 0 {
		t.Error("expected flag and default widths for inherited parameters")
	}
	if !root.IsAppRoot() || root.CommandPath() != nil {
		t.Errorf("root.IsAppRoot() = %v, CommandPath() = %v", root.IsAppRoot(), root.CommandPath())
	}
	rootWrapper := &SubCommand{Command: root, SubCommandName: ""}
	explicitRootChild := &SubCommand{Command: root, SubCommandName: "root", SubCommandFunctionName: "Root"}
	if !rootWrapper.IsAppRoot() || rootWrapper.CommandPath() != nil {
		t.Errorf("rootWrapper.IsAppRoot() = %v, CommandPath() = %v", rootWrapper.IsAppRoot(), rootWrapper.CommandPath())
	}
	if explicitRootChild.IsAppRoot() || !reflect.DeepEqual(explicitRootChild.CommandPath(), []string{"root"}) {
		t.Errorf("explicitRootChild.IsAppRoot() = %v, CommandPath() = %v", explicitRootChild.IsAppRoot(), explicitRootChild.CommandPath())
	}
	if !reflect.DeepEqual(child.CommandPath(), []string{"parent", "child"}) {
		t.Errorf("child.CommandPath() = %v, want [parent child]", child.CommandPath())
	}
}

func TestValidate_OSFile_Fails(t *testing.T) {
	cmd := &Command{
		MainCmdName: "test",
		Parameters: []*FunctionParameter{
			{
				Name:         "myFile",
				Type:         "*os.File",
				IsPositional: true,
			},
		},
	}
	err := cmd.Validate()
	if err == nil {
		t.Fatalf("expected error for *os.File parameter, got nil")
	}
	expectedMsg := `parameter "myFile" has type *os.File but no implicit file access mode; use io.Reader/io.ReadCloser for input, io.Writer/io.WriteCloser for output, or configure an explicit provider`
	if err.Error() != expectedMsg {
		t.Errorf("expected error message %q, got %q", expectedMsg, err.Error())
	}
}

func TestEffectiveCLIParser(t *testing.T) {
	root := &Command{CLIParser: "gnu"}
	explicit := &SubCommand{Command: root, CLIParser: "go-flag"}
	inheritedRoot := &SubCommand{Command: root}
	inheritedChild := &SubCommand{Command: root, Parent: explicit}
	overrideBack := &SubCommand{Command: root, Parent: explicit, CLIParser: "gnu"}

	tests := []struct {
		name string
		cmd  *SubCommand
		want string
	}{
		{name: "child explicit", cmd: explicit, want: "go-flag"},
		{name: "child inherits root", cmd: inheritedRoot, want: "gnu"},
		{name: "descendant inherits nearest explicit ancestor", cmd: inheritedChild, want: "go-flag"},
		{name: "descendant overrides back to gnu", cmd: overrideBack, want: "gnu"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.cmd.EffectiveCLIParser(); got != tt.want {
				t.Fatalf("EffectiveCLIParser() = %q, want %q", got, tt.want)
			}
		})
	}

	unsetRoot := &Command{}
	unsetChild := &SubCommand{Command: unsetRoot}
	if got := unsetRoot.EffectiveCLIParser(); got != "" {
		t.Fatalf("unset root EffectiveCLIParser() = %q, want empty", got)
	}
	if got := unsetChild.EffectiveCLIParser(); got != "" {
		t.Fatalf("unset child EffectiveCLIParser() = %q, want empty", got)
	}
}

func TestCommandValidateNoCommand(t *testing.T) {
	for _, tc := range []struct {
		name    string
		command Command
		valid   bool
	}{
		{"default", Command{MainCmdName: "app"}, true},
		{"error", Command{MainCmdName: "app", NoCommand: NoCommandError}, true},
		{"unknown", Command{MainCmdName: "app", NoCommand: "unknown"}, false},
		{"action", Command{MainCmdName: "app", NoCommand: NoCommandError, FunctionName: "Run"}, false},
		{"route", Command{MainCmdName: "app", NoCommand: NoCommandError, DefaultRoute: "help"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.command.Validate(); (err == nil) != tc.valid {
				t.Fatalf("error=%v valid=%t", err, tc.valid)
			}
		})
	}
}

func TestCommandValidate_AliasesAndDefaultRoutes(t *testing.T) {
	t.Run("aliases without action rejected", func(t *testing.T) {
		cmd := &Command{
			MainCmdName:  "app",
			FunctionName: "",
			Aliases:      []string{"run"},
		}
		err := cmd.Validate()
		if err == nil || err.Error() != "command app: aliases (run) cannot be declared on root command without an action" {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("empty default route rejected", func(t *testing.T) {
		cmd := &Command{
			MainCmdName:  "app",
			DefaultRoute: "   ",
		}
		err := cmd.Validate()
		if err == nil || err.Error() != "command app: empty default route" {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("subcommand alias cannot alias itself", func(t *testing.T) {
		sc := &SubCommand{
			SubCommandName: "simple",
			Aliases:        []string{"simple"},
		}
		err := sc.Validate()
		if err == nil || err.Error() != "command simple: alias \"simple\" on subcommand \"simple\" cannot alias itself" {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

func TestOptionalValueSourceDiagnostics(t *testing.T) {
	tests := []struct {
		name  string
		param FunctionParameter
		want  []string
	}{
		{
			name:  "positional",
			param: FunctionParameter{Name: "path", Type: "string", IsPositional: true, PositionalArgIndex: 1, OptionalValue: true},
			want:  []string{`command "app list"`, `parameter "path"`, "(optional value)", "named flags", "positional @N", "(default:"},
		},
		{
			name:  "variadic positional",
			param: FunctionParameter{Name: "files", Type: "[]string", IsPositional: true, IsVarArg: true, OptionalValue: true},
			want:  []string{`command "app list"`, `parameter "files"`, "(optional value)", "variadic positional", "zero-minimum"},
		},
		{
			name: "generator same parameter",
			param: FunctionParameter{
				Name: "dest", Type: "string", OptionalValue: true,
				Generator: GeneratorConfig{Type: SourceTypeGenerator, Func: &FuncRef{FunctionName: "Convert"}, Inputs: []string{"raw"}},
			},
			want: []string{`command "app list"`, `parameter "dest"`, "conflicting value sources", "same parameter", "separate parameters", "Convert(raw)"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateParameters([]*FunctionParameter{&tt.param}, "app list")
			if err == nil {
				t.Fatal("expected invalid source combination")
			}
			for _, part := range tt.want {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("diagnostic %q missing %q", err, part)
				}
			}
		})
	}
}

func TestOptionalValueValidSeparateSourcesAndOmittablePositionals(t *testing.T) {
	// A positional default and a zero-minimum variadic tail are omittable,
	// but neither needs the optional-value flag annotation.
	params := []*FunctionParameter{
		{Name: "path", Type: "string", IsPositional: true, PositionalArgIndex: 1, HasDefaultValue: true, Default: "."},
		{Name: "files", Type: "[]string", IsPositional: true, IsVarArg: true, VarArgMin: 0},
		{Name: "raw", Type: "[]*string", OptionalValue: true},
		{Name: "dest", Type: "*Result", Generator: GeneratorConfig{Type: SourceTypeGenerator, Func: &FuncRef{FunctionName: "Convert"}, Inputs: []string{"raw"}}},
	}
	if err := validateParameters(params, "app list"); err != nil {
		t.Fatalf("valid optional positional and generator conversion rejected: %v", err)
	}
}

func TestOptionalPositionalValidation(t *testing.T) {
	t.Run("valid optional positional", func(t *testing.T) {
		params := []*FunctionParameter{
			{Name: "url", Type: "string", IsPositional: true, PositionalArgIndex: 1, Optional: true},
		}
		if err := validateParameters(params, "app"); err != nil {
			t.Fatalf("expected valid, got: %v", err)
		}
	})

	t.Run("cannot be both required and optional", func(t *testing.T) {
		params := []*FunctionParameter{
			{Name: "url", Type: "string", IsPositional: true, PositionalArgIndex: 1, Required: true, Optional: true},
		}
		err := validateParameters(params, "app")
		if err == nil || !strings.Contains(err.Error(), "cannot be both required and optional") {
			t.Fatalf("expected both required and optional error, got: %v", err)
		}
	})

	t.Run("required after optional is rejected", func(t *testing.T) {
		params := []*FunctionParameter{
			{Name: "opt", Type: "string", IsPositional: true, PositionalArgIndex: 1, Optional: true},
			{Name: "req", Type: "string", IsPositional: true, PositionalArgIndex: 2},
		}
		err := validateParameters(params, "app")
		if err == nil || !strings.Contains(err.Error(), "required positional argument req appears after an optional positional argument") {
			t.Fatalf("expected required after optional error, got: %v", err)
		}
	})

	t.Run("optional after required is valid", func(t *testing.T) {
		params := []*FunctionParameter{
			{Name: "req", Type: "string", IsPositional: true, PositionalArgIndex: 1},
			{Name: "opt", Type: "string", IsPositional: true, PositionalArgIndex: 2, Optional: true},
		}
		if err := validateParameters(params, "app"); err != nil {
			t.Fatalf("expected valid, got: %v", err)
		}
	})

	t.Run("named flag cannot be marked optional", func(t *testing.T) {
		params := []*FunctionParameter{
			{Name: "flag", Type: "string", Optional: true},
		}
		err := validateParameters(params, "app")
		if err == nil || !strings.Contains(err.Error(), "(optional value)") {
			t.Fatalf("expected error directing to (optional value), got: %v", err)
		}
	})

	t.Run("variadic cannot be marked optional", func(t *testing.T) {
		params := []*FunctionParameter{
			{Name: "args", Type: "[]string", IsPositional: true, IsVarArg: true, Optional: true},
		}
		err := validateParameters(params, "app")
		if err == nil || !strings.Contains(err.Error(), "cannot be used on a variadic parameter") {
			t.Fatalf("expected variadic optional error, got: %v", err)
		}
	})

	t.Run("inherited parameter cannot be marked optional", func(t *testing.T) {
		params := []*FunctionParameter{
			{Name: "parent", Type: "string", Inherited: true, Optional: true},
		}
		err := validateParameters(params, "app")
		if err == nil || !strings.Contains(err.Error(), "cannot be used on an inherited parameter") {
			t.Fatalf("expected inherited optional error, got: %v", err)
		}
	})

	t.Run("constructor parameter cannot be marked optional", func(t *testing.T) {
		params := []*FunctionParameter{
			{Name: "state", Type: "string", Generator: GeneratorConfig{Type: SourceTypeConstructor}, Optional: true},
		}
		err := validateParameters(params, "app")
		if err == nil || !strings.Contains(err.Error(), "cannot be used on a constructor parameter") {
			t.Fatalf("expected constructor optional error, got: %v", err)
		}
	})

	t.Run("generator parameter cannot be marked optional", func(t *testing.T) {
		params := []*FunctionParameter{
			{Name: "dep", Type: "string", Generator: GeneratorConfig{Type: SourceTypeGenerator}, Optional: true},
		}
		err := validateParameters(params, "app")
		if err == nil || !strings.Contains(err.Error(), "cannot be used on a generator/provider parameter") {
			t.Fatalf("expected generator optional error, got: %v", err)
		}
	})
}

func TestPositionalString(t *testing.T) {
	req := &FunctionParameter{Name: "target", IsPositional: true}
	if got := req.PositionalString(); got != "<target>" {
		t.Errorf("PositionalString() = %q, want %q", got, "<target>")
	}

	opt := &FunctionParameter{Name: "url", IsPositional: true, Optional: true}
	if got := opt.PositionalString(); got != "[url]" {
		t.Errorf("PositionalString() = %q, want %q", got, "[url]")
	}

	def := &FunctionParameter{Name: "out", IsPositional: true, HasDefaultValue: true, Default: "a.txt"}
	if got := def.PositionalString(); got != "[out]" {
		t.Errorf("PositionalString() = %q, want %q", got, "[out]")
	}

	va := &FunctionParameter{Name: "files", IsPositional: true, IsVarArg: true}
	if got := va.PositionalString(); got != "[files...]" {
		t.Errorf("PositionalString() = %q, want %q", got, "[files...]")
	}
}

func TestValidateParametersUnmatchedArgv(t *testing.T) {
	valid := []*FunctionParameter{
		{Name: "flag", Type: "string"},
		{Name: "unmatched", Type: "[]string", IsUnmatchedArgv: true},
	}
	if err := validateParameters(valid, "app"); err != nil {
		t.Fatalf("unexpected error for valid unmatched param: %v", err)
	}

	invalidCases := []struct {
		name   string
		params []*FunctionParameter
		want   string
	}{
		{
			name: "non-[]string type",
			params: []*FunctionParameter{
				{Name: "args", Type: "string", IsUnmatchedArgv: true},
			},
			want: "must have type []string",
		},
		{
			name: "positional",
			params: []*FunctionParameter{
				{Name: "args", Type: "[]string", IsUnmatchedArgv: true, IsPositional: true, PositionalArgIndex: 1},
			},
			want: "cannot combine (unmatched) with positional metadata",
		},
		{
			name: "vararg",
			params: []*FunctionParameter{
				{Name: "args", Type: "[]string", IsUnmatchedArgv: true, IsVarArg: true},
			},
			want: "cannot combine (unmatched) with positional metadata",
		},
		{
			name: "required",
			params: []*FunctionParameter{
				{Name: "args", Type: "[]string", IsUnmatchedArgv: true, Required: true},
			},
			want: "cannot combine (unmatched) with required metadata",
		},
		{
			name: "inherited",
			params: []*FunctionParameter{
				{Name: "args", Type: "[]string", IsUnmatchedArgv: true, Inherited: true},
			},
			want: "cannot be inherited",
		},
		{
			name: "generator",
			params: []*FunctionParameter{
				{Name: "args", Type: "[]string", IsUnmatchedArgv: true, Generator: GeneratorConfig{Type: SourceTypeGenerator, Func: &FuncRef{FunctionName: "Gen"}}},
			},
			want: "cannot combine (unmatched) with provider or constructor",
		},
		{
			name: "optional value",
			params: []*FunctionParameter{
				{Name: "args", Type: "[]string", IsUnmatchedArgv: true, OptionalValue: true},
			},
			want: "cannot combine (unmatched) with (optional value)",
		},
		{
			name: "default value",
			params: []*FunctionParameter{
				{Name: "args", Type: "[]string", IsUnmatchedArgv: true, HasDefaultValue: true, Default: "foo"},
			},
			want: "cannot combine (unmatched) with default value",
		},
		{
			name: "flag aliases",
			params: []*FunctionParameter{
				{Name: "args", Type: "[]string", IsUnmatchedArgv: true, FlagAliases: []string{"-a"}},
			},
			want: "cannot combine (unmatched) with flag aliases or flags",
		},
		{
			name: "plus-minus modifier",
			params: []*FunctionParameter{
				{Name: "args", Type: "[]string", IsUnmatchedArgv: true, PlusBare: PlusOperationConfig{Mode: "reset"}},
			},
			want: "cannot combine (unmatched) with plus-minus modifiers",
		},
		{
			name: "multiple unmatched",
			params: []*FunctionParameter{
				{Name: "args1", Type: "[]string", IsUnmatchedArgv: true},
				{Name: "args2", Type: "[]string", IsUnmatchedArgv: true},
			},
			want: "multiple parameters marked with (unmatched)",
		},
		{
			name: "unmatched with positional on same command",
			params: []*FunctionParameter{
				{Name: "pos", Type: "string", IsPositional: true, PositionalArgIndex: 1},
				{Name: "args", Type: "[]string", IsUnmatchedArgv: true},
			},
			want: "cannot combine (unmatched) argv filter with positional arguments",
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateParameters(tc.params, "app")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got: %v", tc.want, err)
			}
		})
	}
}

func TestIssue549GeneratedIdentifierDisambiguation(t *testing.T) {
	ioParam := &FunctionParameter{Name: "IO", Type: "string", Generator: GeneratorConfig{Type: SourceTypeConstructor}}
	nameParam := &FunctionParameter{Name: "name", Type: "string", Generator: GeneratorConfig{Type: SourceTypeConstructor}}
	cmd := &Command{
		MainCmdName: "app",
		Parameters: []*FunctionParameter{
			{Name: "Stdin", Type: "string"},
			{Name: "Stdout", Type: "string"},
			{Name: "Stderr", Type: "string"},
			{Name: "stdout", Type: "string"},
			ioParam,
			nameParam,
		},
		SharedProviders: []*SharedProviderConfig{
			{
				Name: "stdout",
				Type: "string",
				Func: &FuncRef{FunctionName: "ProvideStdout"},
			},
		},
	}

	if err := cmd.ResolveSharedProviders(); err != nil {
		t.Fatalf("ResolveSharedProviders: %v", err)
	}

	if got := cmd.StdinFieldName(); got != "stdinStream" {
		t.Errorf("StdinFieldName() = %q, want stdinStream", got)
	}
	if got := cmd.StdoutFieldName(); got != "stdoutStream" {
		t.Errorf("StdoutFieldName() = %q, want stdoutStream", got)
	}
	if got := cmd.StderrFieldName(); got != "stderrStream" {
		t.Errorf("StderrFieldName() = %q, want stderrStream", got)
	}
	if got := cmd.RootOptionsIOFieldName(); got != "Streams" {
		t.Errorf("RootOptionsIOFieldName() = %q, want Streams", got)
	}
	if got := cmd.ConstructorArgName(ioParam); got != "IO" {
		t.Errorf("ConstructorArgName(ioParam) = %q, want IO", got)
	}
	if got := cmd.ConstructorArgName(nameParam); got != "nameArg" {
		t.Errorf("ConstructorArgName(nameParam) = %q, want nameArg", got)
	}

	sp := cmd.SharedProviders[0]
	if got := sp.MethodName(); got != "ProvideStdout" {
		t.Errorf("sp.MethodName() = %q, want ProvideStdout", got)
	}
	if got := sp.ValueFieldName(); got != "stdoutValue" {
		t.Errorf("sp.ValueFieldName() = %q, want stdoutValue", got)
	}
}
