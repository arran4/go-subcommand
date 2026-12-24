package model

import (
	"fmt"
	"go/token"
	"path"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// ReservedKeywords is a list of Go keywords and other reserved words that cannot be used as package names or identifiers
// without collision issues in the generated code.
var ReservedKeywords = []string{
	"error", "string", "int", "bool", "byte", "rune", "float32", "float64",
	"complex64", "complex128", "uint", "uint8", "uint16", "uint32", "uint64",
	"uintptr", "true", "false", "iota", "nil",
	"break", "default", "func", "interface", "select",
	"case", "defer", "go", "map", "struct",
	"chan", "else", "goto", "package", "switch",
	"const", "fallthrough", "if", "range", "type",
	"continue", "for", "import", "return", "var",
	"strconv", "time", "flag", "fmt", "os", "strings", "slices",
}

// Provenance holds metadata about the code generation process.
type Provenance struct {
	Version           string
	Commit            string
	Dirty             bool
	ReplacedTemplates bool
	TemplateID        string
	ProjectCommit     string
	ProjectDirty      bool
	Timestamp         string
}

// DataModel represents the parsed data model of the Go files, containing commands and package information.
type DataModel struct {
	// FileSet is the token.FileSet used for parsing.
	FileSet *token.FileSet
	// PackageName is the name of the package where the main command is defined.
	PackageName string
	// Commands is the list of top-level commands found.
	Commands []*Command
	// GoVersion is the Go version from go.mod.
	GoVersion string
	// Provenance holds code generation metadata.
	Provenance *Provenance
}

type SourceType string

const (
	SourceTypeFlag      SourceType = "flag"
	SourceTypeGenerator SourceType = "generator"
	// SourceTypeConstructor is supplied once when the generated root is
	// constructed. It is neither parsed from argv nor acquired at execution.
	SourceTypeConstructor SourceType = "constructor"
	// SourceTypeFlagPresence supplies the parser's per-invocation presence map.
	SourceTypeFlagPresence SourceType = "flag-presence"
)

type ParserType string

const (
	ParserTypeImplicit ParserType = "implicit"
	ParserTypeCustom   ParserType = "custom"
	ParserTypeIdentity ParserType = "identity"
)

type FuncRef struct {
	PackagePath        string
	ImportPath         string
	CommandPackageName string
	FunctionName       string
}

type GeneratorConfig struct {
	Type SourceType
	Func *FuncRef
	// Inputs names parameters made available to a provider. They are resolved
	// within the command's generated field graph, not through globals.
	Inputs              []string
	ExplicitlyQualified bool                       `json:"-"`
	MixedInputs         map[int]MixedProviderInput `json:"-"`
	SignatureParams     []ResolvedParamSpec        `json:"-"`
}

// InitializerConfig specifies a mandatory initialization guard attached to a command node.
type InitializerConfig struct {
	Name            string
	Func            *FuncRef
	Inputs          []string
	ReturnsError    bool
	SignatureParams []ResolvedParamSpec `json:",omitempty"`
	SignatureKnown  bool                `json:",omitempty"`
	Filename        string              `json:",omitempty"`
	Line            int                 `json:",omitempty"`
	ResolvedInputs  []DependencyInput   `json:"-"`
	IdentityKey     string              `json:"-"`
}

func (ic *InitializerConfig) CallFor(receiver string) string {
	if ic.Func == nil || ic.Func.FunctionName == "" {
		return ""
	}
	args := make([]string, 0, len(ic.Inputs))
	for _, input := range ic.Inputs {
		if receiver != "" {
			args = append(args, receiver+"."+input)
		} else {
			args = append(args, input)
		}
	}
	argumentList := strings.Join(args, ", ")
	if ic.Func.CommandPackageName != "" {
		return fmt.Sprintf("%s.%s(%s)", ic.Func.CommandPackageName, ic.Func.FunctionName, argumentList)
	}
	return fmt.Sprintf("%s(%s)", ic.Func.FunctionName, argumentList)
}

// SharedProviderConfig specifies a memoized, invocation-scoped typed provider hosted on a common ancestor.
type SharedProviderConfig struct {
	Name                    string
	Type                    string
	TypeImportPath          string
	TypePackageName         string
	CanonicalTypeKey        string          `json:",omitempty"`
	TypeImports             []TypeImportRef `json:",omitempty"`
	Func                    *FuncRef
	Inputs                  []string
	ReturnsError            bool
	SignatureParams         []ResolvedParamSpec `json:",omitempty"`
	SignatureKnown          bool                `json:",omitempty"`
	Filename                string              `json:",omitempty"`
	Line                    int                 `json:",omitempty"`
	ResolvedInputs          []DependencyInput   `json:"-"`
	IdentityKey             string              `json:"-"`
	GeneratedByResolver     bool                `json:"-"`
	AllocatedMethodName     string              `json:"-"`
	AllocatedOnceFieldName  string              `json:"-"`
	AllocatedValueFieldName string              `json:"-"`
	AllocatedErrorFieldName string              `json:"-"`
}

func (sp *SharedProviderConfig) MethodName() string {
	if sp.AllocatedMethodName != "" {
		return sp.AllocatedMethodName
	}
	return toPascalCase(sp.Name)
}

func (sp *SharedProviderConfig) OnceFieldName() string {
	if sp.AllocatedOnceFieldName != "" {
		return sp.AllocatedOnceFieldName
	}
	return toCamelCase(sp.Name) + "Once"
}

func (sp *SharedProviderConfig) ValueFieldName() string {
	if sp.AllocatedValueFieldName != "" {
		return sp.AllocatedValueFieldName
	}
	return toCamelCase(sp.Name)
}

func (sp *SharedProviderConfig) ErrorFieldName() string {
	if sp.AllocatedErrorFieldName != "" {
		return sp.AllocatedErrorFieldName
	}
	return toCamelCase(sp.Name) + "Err"
}

func isPredeclaredGoTypeName(name string) bool {
	switch name {
	case "any", "bool", "byte", "complex64", "complex128", "error", "float32", "float64",
		"int", "int8", "int16", "int32", "int64", "rune", "string",
		"uint", "uint8", "uint16", "uint32", "uint64", "uintptr":
		return true
	default:
		return false
	}
}

func (sp *SharedProviderConfig) QualifiedType() string {
	if sp.Type == "" {
		return "any"
	}
	if sp.TypePackageName != "" && sp.TypePackageName != "main" && !strings.Contains(sp.Type, ".") {
		trimmed := strings.TrimPrefix(sp.Type, "[]*")
		trimmed = strings.TrimPrefix(trimmed, "[]")
		trimmed = strings.TrimLeft(trimmed, "*")
		if isPredeclaredGoTypeName(trimmed) || strings.ContainsAny(trimmed, "[](){}* ") {
			return sp.Type
		}
		if strings.HasPrefix(sp.Type, "*") {
			return "*" + sp.TypePackageName + "." + strings.TrimPrefix(sp.Type, "*")
		}
		if strings.HasPrefix(sp.Type, "[]*") {
			return "[]*" + sp.TypePackageName + "." + strings.TrimPrefix(sp.Type, "[]*")
		}
		if strings.HasPrefix(sp.Type, "[]") {
			return "[]" + sp.TypePackageName + "." + strings.TrimPrefix(sp.Type, "[]")
		}
		return sp.TypePackageName + "." + sp.Type
	}
	return sp.Type
}

// ResolvedCallFor renders the provider invocation using resolved graph inputs when available.
func (sp *SharedProviderConfig) ResolvedCallFor(receiver string) string {
	if sp.Func == nil || sp.Func.FunctionName == "" {
		return ""
	}
	if len(sp.ResolvedInputs) == 0 && len(sp.Inputs) > 0 {
		return sp.CallFor(receiver)
	}
	args := make([]string, 0, len(sp.ResolvedInputs))
	for i, in := range sp.ResolvedInputs {
		if in.Kind == DependencyInputProvider {
			args = append(args, fmt.Sprintf("dep%d", i))
			continue
		}
		expr := in.ParamExpr
		if expr == "" {
			expr = in.ParamName
		}
		if in.ExpandMixed {
			expr += "..."
		}
		if receiver != "" {
			args = append(args, receiver+"."+expr)
		} else {
			args = append(args, expr)
		}
	}
	argumentList := strings.Join(args, ", ")
	if sp.Func.CommandPackageName != "" {
		return fmt.Sprintf("%s.%s(%s)", sp.Func.CommandPackageName, sp.Func.FunctionName, argumentList)
	}
	return fmt.Sprintf("%s(%s)", sp.Func.FunctionName, argumentList)
}

func (sp *SharedProviderConfig) CallFor(receiver string) string {
	if sp.Func == nil || sp.Func.FunctionName == "" {
		return ""
	}
	args := make([]string, 0, len(sp.Inputs))
	for _, input := range sp.Inputs {
		if receiver != "" {
			args = append(args, receiver+"."+input)
		} else {
			args = append(args, input)
		}
	}
	argumentList := strings.Join(args, ", ")
	if sp.Func.CommandPackageName != "" {
		return fmt.Sprintf("%s.%s(%s)", sp.Func.CommandPackageName, sp.Func.FunctionName, argumentList)
	}
	return fmt.Sprintf("%s(%s)", sp.Func.FunctionName, argumentList)
}

func toPascalCase(s string) string {
	if s == "" {
		return ""
	}
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == '_' || r == '-' || r == ' '
	})
	var sb strings.Builder
	for _, p := range parts {
		if p == "" {
			continue
		}
		sb.WriteString(strings.ToUpper(p[:1]) + p[1:])
	}
	return sb.String()
}

func toCamelCase(s string) string {
	p := toPascalCase(s)
	if p == "" {
		return ""
	}
	return strings.ToLower(p[:1]) + p[1:]
}

func ExtractCallableReturnType(fnType string) string {
	fnType = strings.TrimSpace(fnType)
	if !strings.HasPrefix(fnType, "func()") {
		return fnType
	}
	ret := strings.TrimSpace(strings.TrimPrefix(fnType, "func()"))
	ret = strings.TrimPrefix(ret, "(")
	ret = strings.TrimSuffix(ret, ")")
	parts := strings.Split(ret, ",")
	if len(parts) > 0 {
		return strings.TrimSpace(parts[0])
	}
	return strings.TrimSpace(ret)
}

type ParserConfig struct {
	Type ParserType
	Func *FuncRef
}

type PlusOperationConfig struct {
	Mode string   `json:",omitempty"`
	Func *FuncRef `json:",omitempty"`
}

// Command represents a top-level command.
type Command struct {
	*DataModel
	// Metadata records an explicit functionless declaration, independently of FunctionName.
	Metadata        *CommandMetadata
	ManSections     []ManSection
	Initializers    []*InitializerConfig
	SharedProviders []*SharedProviderConfig
	Requirements    []*RequirementConfig
	ExecutionSteps  []*ExecutionStep `json:"-"`
	// MainCmdName is the name of the command (usually derived from the function name).
	MainCmdName string
	// SubCommands is the list of direct subcommands for this command.
	SubCommands []*SubCommand
	// PackagePath is the full package path (module path + relative path).
	PackagePath string
	// ImportPath is the import path for the package containing the command.
	ImportPath string
	// CommandPackageName is the package name where the command function is defined.
	CommandPackageName string
	// Description is a short description of the command.
	Description string
	// ExtendedHelp is the long description/help text for the command.
	ExtendedHelp string
	// FunctionName is the name of the function definition.
	FunctionName string
	// DefinitionFile is the path to the file where the command is defined.
	DefinitionFile string
	// DocStart is the starting position of the documentation comment.
	DocStart token.Pos
	// DocEnd is the ending position of the documentation comment.
	DocEnd token.Pos
	// Parameters is the list of parameters (flags and arguments) for the command.
	Parameters []*FunctionParameter
	// ReturnsError indicates if the command function returns an error.
	ReturnsError bool
	// ReturnCount is the number of return values.
	ReturnCount          int
	ActionSignatureError string          `json:"-"`
	ActionSignature      string          `json:"-"`
	ActionTypeImports    []TypeImportRef `json:"-"`
	ActionCanonicalPath  string          `json:"-"`
	DispatchMethod       string          `json:"-"`

	// Aliases holds aliases defined on the application root.
	Aliases []string
	// DefaultRoute specifies an explicit default route for bare invocation (e.g. "help simple" or "tools docs simple").
	DefaultRoute string
	// NoCommand is independent of executable default routing.
	NoCommand NoCommandPolicy
	// CLIParser is the explicit runtime CLI parser backend selected for this command.
	CLIParser string
	// ResolvedCLIParser is the validated runtime CLI parser backend after inheritance and generator defaults.
	ResolvedCLIParser string
	// GeneratedPackageName is the package selected for generated command code.
	// It is empty for the compatible executable mode, which uses package main.
	// Separated generation sets it to an importable package name.
	GeneratedPackageName string
	// SuppressGoGenerate omits the nested regeneration directive from generated
	// main.go. Its zero value retains the compatible default of emitting it.
	SuppressGoGenerate bool
	// RegenerationCommand is the documented project-owned generation command.
	RegenerationCommand string
}

// GeneratedPackage returns the package name used by generated command source.
// Keeping the default here makes existing models and template callers retain the
// established package main output.
func (c *Command) GeneratedPackage() string {
	if c == nil || c.GeneratedPackageName == "" {
		return "main"
	}
	return c.GeneratedPackageName
}

// Separated reports whether this command tree is generated as an
// importable package rather than an executable package main.
func (c *Command) Separated() bool {
	return c != nil && c.GeneratedPackageName != ""
}

// EffectiveCLIParser returns the nearest explicit parser selection. It does not
// apply a generator default or validate that a backend is implemented.
func (c *Command) EffectiveCLIParser() string {
	if c == nil {
		return ""
	}
	return c.CLIParser
}

// FunctionParameter represents a parameter of a command function, which can be a flag or a positional argument.

func (c *Command) ImportAlias() string {
	if c == nil || c.CommandPackageName == "" || c.CommandPackageName == "main" {
		return ""
	}
	if c.ImportPath == "" {
		return ""
	}
	base := path.Base(c.ImportPath)
	if c.CommandPackageName != base || slices.Contains(ReservedKeywords, c.CommandPackageName) {
		return c.CommandPackageName
	}
	return ""
}

func (c *Command) CallPackage() string {
	if c == nil || c.CommandPackageName == "" || c.CommandPackageName == "main" {
		return ""
	}
	alias := c.ImportAlias()
	if alias != "" {
		return alias
	}
	return c.CommandPackageName
}

func (c *Command) HasAction() bool {
	return c != nil && c.FunctionName != ""
}

type FunctionParameter struct {
	DeferPositionalIO bool `json:"-"`
	// Name is the name of the parameter in the function signature.
	Name string
	// Type is the Go type of the parameter (e.g., "string", "int", "[]string").
	Type string
	// FlagAliases is a list of alternative names for the flag (e.g., "v" for "verbose").
	FlagAliases []string
	// Default is the default value for the parameter if not provided.
	Default string
	// HasDefaultValue indicates if a default value was explicitly provided.
	HasDefaultValue bool
	// Description is the help text for the parameter.
	Description string
	// IsPositional indicates if the parameter is a positional argument (not a flag).
	IsPositional bool
	// PositionalArgIndex is the index of the positional argument (0-based).
	PositionalArgIndex int
	// IsVarArg indicates if the parameter captures remaining arguments (variadic).
	IsVarArg bool
	// VarArgMin is the minimum number of arguments required for a variadic parameter.
	VarArgMin int
	// VarArgMax is the maximum number of arguments allowed for a variadic parameter.
	VarArgMax int
	// DeclaredIn is the name of the command where this parameter was originally declared (used for inheritance).
	DeclaredIn string
	// Required indicates if the parameter is mandatory.
	Required bool
	// Optional indicates if the parameter is explicitly optional (e.g. via `(optional)`).
	Optional bool
	// OptionalValue marks a flag whose durable value observes whether it was
	// omitted, supplied without a value, or supplied with an explicit value.
	// It binds directly to native Go scalar types, pointers, and slices, preserving
	// three-state semantics where the declared type can represent them.
	OptionalValue bool
	// LegacyBoolValues opts a named Go-flag bool into recognized adjacent literals.
	LegacyBoolValues bool `json:",omitempty"`
	// Generator specifies the source of the parameter value.
	Generator GeneratorConfig
	// Parser holds configuration for value parsing.
	Parser ParserConfig
	// DefaultExpr holds metadata if the default value is a function call or constant expression.
	DefaultExpr *FuncRef
	// Inherited indicates if the parameter was inherited from a parent command.
	Inherited bool
	// InheritedFrom is the parent parameter name referenced by a differently named child parameter.
	// It is parser metadata and is intentionally excluded from serialized models.
	InheritedFrom string `json:"-"`

	// ShortAliases is the list of short option names (e.g., "v", "q") distinct from long names.
	ShortAliases []string `json:",omitempty"`
	// LongAliases is the list of long option names (e.g., "verbose", "quiet", "a") distinct from short names.
	LongAliases []string `json:",omitempty"`
	// PlusBare configures an explicit bare plus operation (+flag or ++flag without a value).
	PlusBare PlusOperationConfig `json:",omitempty"`
	// PlusValue configures an explicit assigned plus operation (+flag=val or ++flag=val).
	PlusValue PlusOperationConfig `json:",omitempty"`

	// MixedFlag declares a flag value that enters the action's ...any tail.
	MixedFlag bool `json:",omitempty"`
	// MixedTail identifies the ...any action parameter.
	MixedTail bool `json:",omitempty"`
	// TypedUnmatched identifies []<module>/cmd.Unmatched.
	TypedUnmatched bool `json:",omitempty"`
	// FlagValueBase is the parser's underlying type for a defined flag value.
	FlagValueBase  string `json:"-"`
	MixedAggregate bool   `json:"-"`

	MixedOwnerPath     string `json:"-"`
	MixedOwnerField    string `json:"-"`
	MixedOwnerAccessor string `json:"-"`

	MixedInheritedSource bool `json:"-"`
	// IsUnmatchedArgv indicates that the parameter receives otherwise-unrecognized argv tokens.
	IsUnmatchedArgv bool `json:",omitempty"`

	TypeImportPath        string
	TypePackageName       string
	TypeName              string
	CanonicalTypeKey      string          `json:"-"`
	TypeImports           []TypeImportRef `json:"-"`
	HasExplicitCLISpec    bool            `json:"-"`
	CallableReturnTypeKey string          `json:"-"`
	CallableReturnsError  bool            `json:"-"`
	IsCallableInfallible  bool            `json:"-"`
	BoundByResolver       bool            `json:"-"`

	SharedProvider *SharedProviderConfig
	IsLazyCallable bool
}

func (p *FunctionParameter) IsLazyCallableType() bool {
	return strings.HasPrefix(p.Type, "func()")
}

// IsBuiltinCLIType reports whether p has a built-in CLI flag/positional type
// that must never be silently converted into an implicitly bound provider.
func (p *FunctionParameter) IsBuiltinCLIType() bool {
	if p.IsLazyCallableType() || p.IsFlagPresence() {
		return false
	}
	if p.IsReader() || p.IsWriter() || p.IsDuration() {
		return true
	}
	if strings.Contains(p.Type, "map[") || strings.Contains(p.Type, "func(") || strings.Contains(p.Type, "chan ") || strings.Contains(p.Type, "<-chan") || strings.Contains(p.Type, "interface{") || strings.Contains(p.Type, "struct{") {
		return false
	}
	if p.TypeImportPath != "" {
		return false
	}
	return isPredeclaredGoTypeName(p.BaseType()) && p.BaseType() != "error" && p.BaseType() != "any" && p.BaseType() != "uintptr"
}

func (dm *DataModel) Validate() error {
	for _, cmd := range dm.Commands {
		if err := cmd.ResolveSharedProviders(); err != nil {
			return err
		}
		if err := cmd.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func (cmd *Command) Validate() (err error) {
	defer func() { err = metadataError(cmd.Metadata, err) }()
	seenInits := make(map[string]bool)
	for _, ic := range cmd.Initializers {
		if ic.Func == nil || ic.Func.FunctionName == "" {
			return fmt.Errorf("command %s: initializer declaration has no function", cmd.MainCmdName)
		}
		if seenInits[ic.Name] {
			return fmt.Errorf("command %s: duplicate initializer %q", cmd.MainCmdName, ic.Name)
		}
		seenInits[ic.Name] = true
		if len(ic.ResolvedInputs) != len(ic.Inputs) {
			for _, in := range ic.Inputs {
				if cmd.FindParameter(in) == nil {
					return fmt.Errorf("command %s: initializer %q references unknown parameter %q", cmd.MainCmdName, ic.Name, in)
				}
			}
		}
	}
	seenShared := make(map[string]bool)
	for _, sp := range cmd.SharedProviders {
		if sp.Func == nil || sp.Func.FunctionName == "" {
			return fmt.Errorf("command %s: shared provider declaration has no function", cmd.MainCmdName)
		}
		if !sp.GeneratedByResolver {
			if seenShared[sp.Name] {
				return fmt.Errorf("command %s: duplicate shared provider %q", cmd.MainCmdName, sp.Name)
			}
			seenShared[sp.Name] = true
		}
		if len(sp.ResolvedInputs) != len(sp.Inputs) {
			for _, in := range sp.Inputs {
				if cmd.FindParameter(in) == nil {
					return fmt.Errorf("command %s: shared provider %q references unknown parameter %q", cmd.MainCmdName, sp.Name, in)
				}
			}
		}
	}
	switch cmd.NoCommand {
	case NoCommandDefault:
	case NoCommandError:
		if cmd.FunctionName != "" || cmd.DefaultRoute != "" {
			return fmt.Errorf("command %s: No command: error conflicts with a root action or Default route", cmd.MainCmdName)
		}
	default:
		return fmt.Errorf("command %s: unsupported No command policy %q", cmd.MainCmdName, cmd.NoCommand)
	}
	if cmd.DefaultRoute != "" {
		if err := cmd.validateDefaultRoute(); err != nil {
			return err
		}
	}
	if err := cmd.validateRootAliases(); err != nil {
		return err
	}
	if err := validateParameters(cmd.Parameters, cmd.MainCmdName); err != nil {
		return err
	}
	for _, parameter := range cmd.Parameters {
		if parameter.HasConstructor() && (parameter.IsPositional || parameter.Inherited) {
			return fmt.Errorf("root context parameter %q in command %q cannot be positional or inherited", parameter.Name, cmd.MainCmdName)
		}
	}
	if err := validateSubCommandCollisions(cmd.MainCmdName, true, cmd.SubCommands); err != nil {
		return err
	}
	for _, sc := range cmd.SubCommands {
		if err := sc.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func (cmd *Command) validateDefaultRoute() error {
	parts := cmd.DefaultRouteParts()
	if len(parts) == 0 {
		return fmt.Errorf("command %s: empty default route", cmd.MainCmdName)
	}

	// Self-reference check:
	if len(parts) == 1 && strings.EqualFold(parts[0], cmd.MainCmdName) {
		return fmt.Errorf("command %s: default route cannot reference the root command itself", cmd.MainCmdName)
	}

	if cmd.IsHelpDefaultRoute() {
		targetPath := parts[1:]
		if len(targetPath) == 0 {
			// Bare "help" or "usage"
			return nil
		}
		targetSc := cmd.FindSubCommand(targetPath)
		if targetSc == nil {
			return fmt.Errorf("command %s: default route target %q not found in command tree", cmd.MainCmdName, cmd.DefaultRoute)
		}
		return nil
	}

	// An action default route is ambiguous if the root command already defines its own action
	if cmd.FunctionName != "" {
		return fmt.Errorf("command %s: cannot declare default route %q when root command already has an action (%s)", cmd.MainCmdName, cmd.DefaultRoute, cmd.FunctionName)
	}

	targetSc := cmd.FindSubCommand(parts)
	if targetSc == nil {
		return fmt.Errorf("command %s: default route target %q not found in command tree", cmd.MainCmdName, cmd.DefaultRoute)
	}
	if targetSc.IsAppRoot() {
		return fmt.Errorf("command %s: default route cycle detected", cmd.MainCmdName)
	}
	return nil
}

func (cmd *Command) validateRootAliases() error {
	seenAliases := make(map[string]bool)
	for _, rawAlias := range cmd.Aliases {
		alias := strings.TrimSpace(rawAlias)
		aliasLower := strings.ToLower(alias)
		if aliasLower == "" {
			return fmt.Errorf("command %s: invalid empty alias on root command", cmd.MainCmdName)
		}
		segments := strings.Fields(alias)
		if len(segments) == 1 && strings.EqualFold(segments[0], cmd.MainCmdName) {
			return fmt.Errorf("command %s: alias %q cannot alias the root command itself", cmd.MainCmdName, rawAlias)
		}
		if strings.EqualFold(segments[0], "help") || strings.EqualFold(segments[0], "usage") || strings.EqualFold(segments[0], "version") {
			return fmt.Errorf("command %s: alias %q conflicts with built-in command %q", cmd.MainCmdName, rawAlias, strings.ToLower(segments[0]))
		}
		if seenAliases[aliasLower] {
			return fmt.Errorf("command %s: duplicate alias %q on root command", cmd.MainCmdName, rawAlias)
		}
		seenAliases[aliasLower] = true

		if cmd.FunctionName == "" {
			return fmt.Errorf("command %s: aliases (%s) cannot be declared on root command without an action", cmd.MainCmdName, rawAlias)
		}

		if existing := cmd.FindSubCommand(segments); existing != nil {
			if existing.SubCommandFunctionName != "" && existing.SubCommandFunctionName != cmd.FunctionName {
				return fmt.Errorf("command %s: alias %q on root command conflicts with subcommand %q", cmd.MainCmdName, rawAlias, strings.Join(segments, " "))
			}
		}
	}
	return nil
}

func (sc *SubCommand) Validate() (err error) {
	defer func() { err = metadataError(sc.Metadata, err) }()
	seenInits := make(map[string]bool)
	for _, ic := range sc.Initializers {
		if ic.Func == nil || ic.Func.FunctionName == "" {
			return fmt.Errorf("command %s: initializer declaration has no function", sc.ProgName())
		}
		if seenInits[ic.Name] {
			return fmt.Errorf("command %s: duplicate initializer %q", sc.ProgName(), ic.Name)
		}
		seenInits[ic.Name] = true
		if len(ic.ResolvedInputs) != len(ic.Inputs) {
			for _, in := range ic.Inputs {
				if sc.FindParameter(in) == nil {
					return fmt.Errorf("command %s: initializer %q references unknown parameter %q", sc.ProgName(), ic.Name, in)
				}
			}
		}
	}
	seenShared := make(map[string]bool)
	for _, sp := range sc.SharedProviders {
		if sp.Func == nil || sp.Func.FunctionName == "" {
			return fmt.Errorf("command %s: shared provider declaration has no function", sc.ProgName())
		}
		if !sp.GeneratedByResolver {
			if seenShared[sp.Name] {
				return fmt.Errorf("command %s: duplicate shared provider %q", sc.ProgName(), sp.Name)
			}
			seenShared[sp.Name] = true
		}
		if len(sp.ResolvedInputs) != len(sp.Inputs) {
			for _, in := range sp.Inputs {
				if sc.FindParameter(in) == nil {
					return fmt.Errorf("command %s: shared provider %q references unknown parameter %q", sc.ProgName(), sp.Name, in)
				}
			}
		}
	}
	for _, alias := range sc.Aliases {
		if strings.EqualFold(alias, sc.SubCommandName) {
			return fmt.Errorf("command %s: alias %q on subcommand %q cannot alias itself", sc.ProgName(), alias, sc.SubCommandName)
		}
	}
	if err := validateParameters(sc.Parameters, sc.SubCommandName); err != nil {
		return err
	}
	for _, parameter := range sc.Parameters {
		if parameter.HasConstructor() && !parameter.Inherited {
			return fmt.Errorf("constructor context parameter %q is only supported on the root command", parameter.Name)
		}
	}
	if err := validateSubCommandCollisions(sc.ProgName(), false, sc.SubCommands); err != nil {
		return err
	}
	for _, child := range sc.SubCommands {
		if err := child.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// HasIOParameters reports whether this command tree needs generated file
// acquisition helpers for reader or writer parameters.
func (cmd *Command) HasIOParameters() bool {
	for _, p := range cmd.Parameters {
		if !p.HasGenerator() && !p.HasConstructor() && (p.IsReader() || p.IsWriter()) {
			return true
		}
	}
	for _, sc := range cmd.SubCommands {
		if sc.HasIOParameters() {
			return true
		}
	}
	return false
}

// ConstructorParameters are root-owned values supplied by the caller when it
// creates a generated command tree.
func (cmd *Command) ConstructorParameters() []*FunctionParameter {
	var result []*FunctionParameter
	for _, parameter := range cmd.Parameters {
		if parameter.HasConstructor() && !parameter.Inherited {
			result = append(result, parameter)
		}
	}
	return result
}

func (cmd *Command) HasConstructorParameters() bool {
	return len(cmd.ConstructorParameters()) > 0
}

func pickUniqueName(preferred string, fallbacks []string, numberedPrefix string, used ...map[string]bool) string {
	isUsed := func(name string) bool {
		if name == "" {
			return true
		}
		for _, m := range used {
			if m[name] {
				return true
			}
		}
		return false
	}
	if !isUsed(preferred) {
		return preferred
	}
	for _, fb := range fallbacks {
		if !isUsed(fb) {
			return fb
		}
	}
	base := numberedPrefix
	if base == "" {
		base = preferred
	}
	for i := 2; ; i++ {
		cand := fmt.Sprintf("%s%d", base, i)
		if !isUsed(cand) {
			return cand
		}
	}
}

func (cmd *Command) streamFieldNames() (stdin, stdout, stderr string) {
	used := map[string]bool{
		"FlagSet":         true,
		"Commands":        true,
		"Version":         true,
		"Commit":          true,
		"Date":            true,
		"CommandAction":   true,
		"plusMinusCommit": true,
		"seenFlags":       true,
		"cleanups":        true,
		"cleanupMu":       true,
		"resets":          true,
		"registerCleanup": true,
		"registerReset":   true,
		"outputStdout":    true,
		"outputStderr":    true,
		"inputStdin":      true,
		"commitAll":       true,
		"hasSeenFlag":     true,
		"Usage":           true,
		"usageError":      true,
		"commandPath":     true,
		"UsageRecursive":  true,
		"Execute":         true,
	}
	for _, p := range cmd.Parameters {
		used[p.Name] = true
	}
	for _, sp := range cmd.SharedProviders {
		used[sp.MethodName()] = true
		used[sp.ValueFieldName()] = true
		used[sp.OnceFieldName()] = true
		used[sp.ErrorFieldName()] = true
	}
	for _, sc := range cmd.SubCommands {
		used[sc.ConstructorMethodName] = true
	}

	stdin = pickUniqueName("Stdin", []string{"stdinStream"}, "stdinStream", used)
	used[stdin] = true
	stdout = pickUniqueName("Stdout", []string{"stdoutStream"}, "stdoutStream", used)
	used[stdout] = true
	stderr = pickUniqueName("Stderr", []string{"stderrStream"}, "stderrStream", used)
	used[stderr] = true
	return stdin, stdout, stderr
}

func (cmd *Command) StdinFieldName() string {
	stdin, _, _ := cmd.streamFieldNames()
	return stdin
}

func (cmd *Command) StdoutFieldName() string {
	_, stdout, _ := cmd.streamFieldNames()
	return stdout
}

func (cmd *Command) StderrFieldName() string {
	_, _, stderr := cmd.streamFieldNames()
	return stderr
}

func (cmd *Command) RootOptionsIOFieldName() string {
	used := make(map[string]bool)
	for _, p := range cmd.ConstructorParameters() {
		used[cmd.ConstructorOptionFieldName(p)] = true
	}
	return pickUniqueName("IO", []string{"Streams", "CommandIO"}, "IO", used)
}

func (cmd *Command) ConstructorArgName(target *FunctionParameter) string {
	fixed := map[string]bool{
		"name":    true,
		"version": true,
		"commit":  true,
		"date":    true,
	}
	if !fixed[target.Name] {
		return target.Name
	}
	used := map[string]bool{
		"name":    true,
		"version": true,
		"commit":  true,
		"date":    true,
	}
	for _, p := range cmd.ConstructorParameters() {
		if p != target && !fixed[p.Name] {
			used[p.Name] = true
		}
	}
	for _, p := range cmd.ConstructorParameters() {
		if !fixed[p.Name] {
			continue
		}
		cand := pickUniqueName(p.Name+"Arg", nil, p.Name+"Arg", used)
		if p == target {
			return cand
		}
		used[cand] = true
	}
	return target.Name
}

// HasIOParameters reports whether this subcommand tree needs generated file
// acquisition helpers for reader or writer parameters.
func (sc *SubCommand) HasIOParameters() bool {
	for _, p := range sc.Parameters {
		if !p.HasGenerator() && !p.HasConstructor() && (p.IsReader() || p.IsWriter()) {
			return true
		}
	}
	for _, child := range sc.SubCommands {
		if child.HasIOParameters() {
			return true
		}
	}
	return false
}

func validateSubCommandCollisions(parentName string, isRoot bool, subCommands []*SubCommand) error {
	seenCanonical := make(map[string]string)
	for _, sc := range subCommands {
		canonLower := strings.ToLower(sc.SubCommandName)
		if canonLower == "help" || canonLower == "usage" || (isRoot && canonLower == "version") {
			return fmt.Errorf("command %s: subcommand %q conflicts with built-in command %q", parentName, sc.SubCommandName, canonLower)
		}
		if _, ok := seenCanonical[sc.SubCommandName]; ok {
			return fmt.Errorf("command %s: duplicate subcommand %q", parentName, sc.SubCommandName)
		}
		seenCanonical[sc.SubCommandName] = sc.SubCommandName
	}

	seenAliases := make(map[string]string)
	for _, sc := range subCommands {
		seenChildAliases := make(map[string]bool)
		for _, rawAlias := range sc.Aliases {
			alias := strings.TrimSpace(rawAlias)
			aliasLower := strings.ToLower(alias)
			if aliasLower == "" || strings.ContainsAny(aliasLower, " \t\r\n") {
				return fmt.Errorf("command %s: invalid alias %q on subcommand %q", parentName, rawAlias, sc.SubCommandName)
			}
			if aliasLower == "help" || aliasLower == "usage" || (isRoot && aliasLower == "version") {
				return fmt.Errorf("command %s: alias %q on subcommand %q conflicts with built-in command %q", parentName, rawAlias, sc.SubCommandName, aliasLower)
			}
			for canon := range seenCanonical {
				if strings.EqualFold(alias, canon) {
					return fmt.Errorf("command %s: alias %q on subcommand %q conflicts with subcommand %q", parentName, rawAlias, sc.SubCommandName, canon)
				}
			}
			if seenChildAliases[aliasLower] {
				return fmt.Errorf("command %s: duplicate alias %q on subcommand %q", parentName, rawAlias, sc.SubCommandName)
			}
			if otherOwner, exists := seenAliases[aliasLower]; exists {
				return fmt.Errorf("command %s: alias %q on subcommand %q conflicts with alias on subcommand %q", parentName, rawAlias, sc.SubCommandName, otherOwner)
			}
			seenChildAliases[aliasLower] = true
			seenAliases[aliasLower] = sc.SubCommandName
		}
	}
	return nil
}

// IsRequiredPositional reports whether this positional parameter is strictly mandatory.
func (p *FunctionParameter) IsRequiredPositional() bool {
	return p.IsPositional && !p.IsVarArg && !p.HasDefaultValue && !p.Optional
}

func validateParameters(params []*FunctionParameter, cmdName string) error {
	var hasOptionalPos bool
	var hasVarArg bool
	var hasPositionalOrVarArg bool
	var legacyUnmatched bool
	var hasMixedTail bool
	var unmatchedCount int
	for _, p := range params {
		if p.IsPositional || p.IsVarArg {
			hasPositionalOrVarArg = true
		}
		hasMixedTail = hasMixedTail || p.MixedTail
		if p.IsUnmatchedArgv {
			unmatchedCount++
			legacyUnmatched = legacyUnmatched || !p.MixedTail && !p.TypedUnmatched
			if !p.MixedTail && !p.TypedUnmatched && p.Type != "[]string" {
				return fmt.Errorf("command %s: parameter %s with (unmatched) must have type []string, got %s", cmdName, p.Name, p.Type)
			}
			if !p.MixedTail && (p.IsPositional || p.IsVarArg) {
				return fmt.Errorf("command %s: parameter %s cannot combine (unmatched) with positional metadata", cmdName, p.Name)
			}
			if p.Required {
				return fmt.Errorf("command %s: parameter %s cannot combine (unmatched) with required metadata", cmdName, p.Name)
			}
			if p.Inherited {
				return fmt.Errorf("command %s: parameter %s cannot be inherited", cmdName, p.Name)
			}
			if p.HasGenerator() || p.HasConstructor() {
				return fmt.Errorf("command %s: parameter %s cannot combine (unmatched) with provider or constructor", cmdName, p.Name)
			}
			if p.OptionalValue {
				return fmt.Errorf("command %s: parameter %s cannot combine (unmatched) with (optional value)", cmdName, p.Name)
			}
			if p.HasDefaultValue {
				return fmt.Errorf("command %s: parameter %s cannot combine (unmatched) with default value", cmdName, p.Name)
			}
			if len(p.FlagAliases) > 0 || len(p.ShortAliases) > 0 || len(p.LongAliases) > 0 {
				return fmt.Errorf("command %s: parameter %s cannot combine (unmatched) with flag aliases or flags", cmdName, p.Name)
			}
			if p.PlusBare.Mode != "" || p.PlusBare.Func != nil || p.PlusValue.Mode != "" || p.PlusValue.Func != nil {
				return fmt.Errorf("command %s: parameter %s cannot combine (unmatched) with plus-minus modifiers", cmdName, p.Name)
			}
		}
		if p.IsFlagPresence() && (p.Type != "map[string]bool" || p.IsPositional || p.IsVarArg || p.Required || p.HasDefaultValue || p.Inherited || len(p.FlagAliases) != 0 || p.Parser.Type != "" || p.Generator.Func != nil) {
			return fmt.Errorf("parameter %q: flag presence requires map[string]bool without positional, inherited, required, default, parser or provider options", p.Name)
		}
		if p.Optional {
			if p.Required {
				return fmt.Errorf("command %s: parameter %s cannot be both required and optional", cmdName, p.Name)
			}
			if p.Inherited {
				return fmt.Errorf("command %s: parameter %s: (optional) annotation cannot be used on an inherited parameter", cmdName, p.Name)
			}
			if p.HasConstructor() {
				return fmt.Errorf("command %s: parameter %s: (optional) annotation cannot be used on a constructor parameter", cmdName, p.Name)
			}
			if p.HasGenerator() {
				return fmt.Errorf("command %s: parameter %s: (optional) annotation cannot be used on a generator/provider parameter", cmdName, p.Name)
			}
			if p.IsVarArg {
				return fmt.Errorf("command %s: parameter %s: (optional) annotation cannot be used on a variadic parameter; variadic arguments are already omittable", cmdName, p.Name)
			}
			if !p.IsPositional {
				return fmt.Errorf("command %s: parameter %s: (optional) annotation applies only to positional parameters; for named flags with optional values use (optional value)", cmdName, p.Name)
			}
		}
		if !p.IsPositional {
			continue
		}

		if p.IsVarArg {
			hasVarArg = true
			continue
		}

		if hasVarArg {
			return fmt.Errorf("command %s: positional argument %s appears after a variadic argument", cmdName, p.Name)
		}

		if !p.IsRequiredPositional() {
			hasOptionalPos = true
		} else {
			if hasOptionalPos {
				return fmt.Errorf("command %s: required positional argument %s appears after an optional positional argument", cmdName, p.Name)
			}
		}
	}

	if unmatchedCount > 1 {
		return fmt.Errorf("command %s: multiple parameters marked with (unmatched)", cmdName)
	}
	if legacyUnmatched && hasPositionalOrVarArg {
		return fmt.Errorf("command %s: cannot combine (unmatched) argv filter with positional arguments", cmdName)
	}

	for _, p := range params {
		if p.TypedUnmatched && hasMixedTail {
			return fmt.Errorf("command %s: parameter %s cannot combine a typed unmatched slice with a mixed variadic tail", cmdName, p.Name)
		}
		if p.OptionalValue {
			if p.IsVarArg {
				return fmt.Errorf("command %q, parameter %q: (optional value) applies to named flags, not a variadic positional argument; use a zero-minimum variadic tail to make positional arguments omittable, or declare a separate named flag", cmdName, p.Name)
			}
			if p.IsPositional {
				return fmt.Errorf("command %q, parameter %q: (optional value) applies to named flags (--name or --name=value), not positional @N; use a positional default (for example, @1 with (default: \".\")) to make an argument omittable", cmdName, p.Name)
			}
			if p.HasGenerator() {
				return fmt.Errorf("command %q, parameter %q: conflicting value sources: (optional value) binds a CLI flag while (generator: ...) supplies the same parameter; declare separate parameters, e.g. raw []*string with (optional value) --raw, and dest with (generator: Convert(raw))", cmdName, p.Name)
			}
			if !p.IsSupportedOptionalValueType() {
				return fmt.Errorf("command %s: parameter %s has type %s which is unsupported for (optional value); supported types are scalar primitives (T), pointers (*T, **T), and slices ([]T, []*T)", cmdName, p.Name, p.Type)
			}
		}
		if p.IsFile() && !p.HasGenerator() && !p.HasConstructor() && !p.HasCustomParser() {
			return fmt.Errorf("parameter %q has type *os.File but no implicit file access mode; use io.Reader/io.ReadCloser for input, io.Writer/io.WriteCloser for output, or configure an explicit provider", p.Name)
		}
		if strings.Contains(p.Type, "map[") && !p.IsFlagPresence() && !p.HasGenerator() && !p.HasConstructor() && !p.HasCustomParser() {
			return fmt.Errorf("parameter %s: unsupported type %s without (flag presence)", p.Name, p.Type)
		}
		if p.IsLazyCallableType() && !p.HasGenerator() && !p.HasConstructor() {
			return fmt.Errorf("command %s: parameter %q has lazy callable type %s without a matching provider in scope", cmdName, p.Name, p.Type)
		}
	}
	return validateGeneratorDependencies(params, cmdName)
}

func validateGeneratorDependencies(params []*FunctionParameter, cmdName string) error {
	all := make(map[string]*FunctionParameter)
	providers := make(map[string]*FunctionParameter)
	for _, param := range params {
		all[param.Name] = param
		if param.Generator.Type == SourceTypeGenerator && !param.Inherited && param.SharedProvider == nil {
			providers[param.Name] = param
		}
	}
	state := make(map[string]uint8)
	var visit func(*FunctionParameter) error
	visit = func(provider *FunctionParameter) error {
		switch state[provider.Name] {
		case 1:
			return fmt.Errorf("command %s: generator dependency cycle includes %s", cmdName, provider.Name)
		case 2:
			return nil
		}
		state[provider.Name] = 1
		for _, input := range provider.Generator.Inputs {
			param, ok := all[input]
			if !ok {
				return fmt.Errorf("command %s: generator %s references unknown dependency %s", cmdName, provider.Name, input)
			}
			if dependency := providers[param.Name]; dependency != nil {
				if err := visit(dependency); err != nil {
					return err
				}
			}
		}
		state[provider.Name] = 2
		return nil
	}
	for _, provider := range params {
		if providers[provider.Name] == nil {
			continue
		}
		if err := visit(provider); err != nil {
			return err
		}
	}
	return nil
}

func (p *FunctionParameter) FlagString() string {
	var parts []string
	if len(p.FlagAliases) > 0 {
		for _, f := range p.FlagAliases {
			prefix := "-"
			if len(f) > 1 {
				prefix = "--"
			}
			parts = append(parts, prefix+f)
		}
	} else {
		prefix := "-"
		if len(p.Name) > 1 {
			prefix = "--"
		}
		parts = append(parts, prefix+p.Name)
	}
	flags := strings.Join(parts, ", ")

	typeStr := ""
	if p.OptionalValue {
		typeStr = " [=" + p.Type + "]"
	} else if p.Type != "bool" {
		typeStr = " " + p.Type
	}
	return flags + typeStr
}

func (p *FunctionParameter) PrimaryFlagName() string {
	name := p.Name
	if len(p.FlagAliases) > 0 {
		name = p.FlagAliases[0]
	}
	if len(name) > 1 {
		return "--" + name
	}
	return "-" + name
}

// ValueFieldName returns the generated command field that supplies this argument.
func (p *FunctionParameter) ValueFieldName() string {
	if p.MixedOwnerAccessor != "" {
		return p.MixedOwnerAccessor + "." + p.MixedOwnerField
	}
	if p.InheritedFrom != "" {
		return p.InheritedFrom
	}
	return p.Name
}

func (p *FunctionParameter) DefaultString() string {
	if p.Required {
		return "(required)"
	}
	// For flags, we historically printed empty string if Default is empty string and HasDefaultValue is false
	// Let's restore the original logic for formatting flag output correctly.
	if p.Default == "" && !p.HasDefaultValue {
		return ""
	}
	def := p.Default
	if p.Type == "string" && !strings.HasPrefix(def, "\"") {
		def = fmt.Sprintf("%q", def)
	}
	if p.Type == "string" && def == "\"\"" && !p.HasDefaultValue {
		return ""
	}
	if def == "" && p.HasDefaultValue {
		def = "\"\""
	} else if def == "" {
		return ""
	}
	return fmt.Sprintf("(default: %s)", def)
}

// UsageDefaultString returns the default text shown in generated usage. IO
// parameters use '-' as a stream selector, so their help must describe the
// stream rather than leave users to infer that '-' is not a literal filename.
func (p *FunctionParameter) UsageDefaultString() string {
	// Distinguish an explicitly unset Go value from an empty string or
	// collection, without hiding the Go type in the flag syntax.
	if !p.Required && p.HasDefaultValue && p.Default == "nil" && (p.HasPointer() || p.IsSlice() || strings.HasPrefix(p.Type, "map[")) {
		return "(default: <unset>)"
	}
	if p.HasDefaultValue && p.Default == "-" {
		if p.IsReader() {
			return "(default: stdin via '-')"
		}
		if p.IsWriter() {
			return "(default: stdout via '-')"
		}
	}
	return p.DefaultString()
}

// UsageDescription returns help text with the explicit standard-stream
// spelling for IO parameters. Other parameter descriptions remain unchanged.
func (p *FunctionParameter) UsageDescription() string {
	stream := ""
	if p.IsReader() {
		stream = "stdin"
	} else if p.IsWriter() {
		stream = "stdout"
	}
	if stream == "" {
		return p.Description
	}
	if p.Description == "" {
		return fmt.Sprintf("Use '-' for %s", stream)
	}
	return fmt.Sprintf("%s; use '-' for %s", p.Description, stream)
}

// IsSlice returns true if the type is a slice.
func (p *FunctionParameter) IsSlice() bool {
	return strings.HasPrefix(p.Type, "[]")
}

// HasPointer returns true if the type is a pointer (or slice of pointers).
func (p *FunctionParameter) HasPointer() bool {
	t := p.Type
	t = strings.TrimPrefix(t, "[]")
	return strings.HasPrefix(t, "*")
}

// PointerDepth returns the number of pointer indirections on the scalar type.
func (p *FunctionParameter) PointerDepth() int {
	t := p.Type
	t = strings.TrimPrefix(t, "[]")
	depth := 0
	for strings.HasPrefix(t, "*") {
		depth++
		t = strings.TrimPrefix(t, "*")
	}
	return depth
}

// BaseType returns the underlying Go type spelling (stripping * and []).
// It deliberately preserves source import qualifiers so the result remains
// valid Go syntax (for example, stream.Reader).
func (p *FunctionParameter) BaseType() string {
	t := p.Type
	t = strings.TrimPrefix(t, "[]")
	for strings.HasPrefix(t, "*") {
		t = strings.TrimPrefix(t, "*")
	}
	return t
}

// CanonicalBaseType returns the semantic identity of the underlying type.
// Unlike BaseType, an imported type is qualified by its import path and must
// not be emitted as Go source.
func (p *FunctionParameter) CanonicalBaseType() string {
	if p.TypeImportPath != "" && p.TypeName != "" {
		return p.TypeImportPath + "." + p.TypeName
	}
	return p.BaseType()
}

// GeneratedType returns the valid Go type spelling used in generated files.
// Built-in IO provider types use the generator's canonical io identifier;
// other imported types retain their source qualifier.
func (p *FunctionParameter) GeneratedType() string {
	if !p.IsReader() && !p.IsWriter() {
		return p.Type
	}
	prefix := strings.TrimSuffix(p.Type, p.BaseType())
	return prefix + p.CanonicalBaseType()
}

// BareValueCode returns the Go expression representing the bare/default value of the parameter.
func (p *FunctionParameter) BareValueCode() string {
	if p.HasDefaultValue && p.Default != "" {
		if p.IsString() && !strings.HasPrefix(p.Default, `"`) {
			return fmt.Sprintf("%q", p.Default)
		}
		return p.Default
	}
	if p.IsBool() {
		return "true"
	}
	if p.IsString() {
		return `""`
	}
	if p.IsDuration() {
		return "0"
	}
	base := p.BaseType()
	switch base {
	case "int", "int64", "int32", "int16", "int8",
		"uint", "uint64", "uint32", "uint16", "uint8",
		"float64", "float32":
		return "0"
	}
	return fmt.Sprintf("*new(%s)", base)
}

// ZeroValueCode returns the Go expression representing the zero value of the parameter.
func (p *FunctionParameter) ZeroValueCode() string {
	if p.IsBool() {
		return "false"
	}
	if p.IsString() {
		return `""`
	}
	if p.IsDuration() {
		return "0"
	}
	base := p.BaseType()
	switch base {
	case "int", "int64", "int32", "int16", "int8",
		"uint", "uint64", "uint32", "uint16", "uint8",
		"float64", "float32":
		return "0"
	}
	return fmt.Sprintf("*new(%s)", base)
}

// DefaultValueCode returns the Go expression representing the default value or zero value.
func (p *FunctionParameter) DefaultValueCode() string {
	if p.HasDefaultValue && p.Default != "" {
		if p.IsString() && !strings.HasPrefix(p.Default, `"`) {
			return fmt.Sprintf("%q", p.Default)
		}
		return p.Default
	}
	return p.ZeroValueCode()
}

// SupportsBarePlus returns true if the parameter supports a bare plus operation (+flag or ++flag).
func (p *FunctionParameter) SupportsBarePlus() bool {
	if p.IsBool() {
		return true
	}
	return p.PlusBare.Mode != "" || (p.PlusBare.Func != nil && p.PlusBare.Func.FunctionName != "")
}

// SupportsValuePlus returns true if the parameter supports an assigned plus operation (+flag=val or ++flag=val).
func (p *FunctionParameter) SupportsValuePlus() bool {
	return p.PlusValue.Mode != "" || (p.PlusValue.Func != nil && p.PlusValue.Func.FunctionName != "")
}

// BarePlusCall returns the expression to evaluate for a bare plus operation.
func (p *FunctionParameter) BarePlusCall() string {
	if p.PlusBare.Func != nil && p.PlusBare.Func.FunctionName != "" {
		if p.PlusBare.Func.CommandPackageName != "" {
			return fmt.Sprintf("%s.%s()", p.PlusBare.Func.CommandPackageName, p.PlusBare.Func.FunctionName)
		}
		return fmt.Sprintf("%s()", p.PlusBare.Func.FunctionName)
	}
	if p.PlusBare.Mode == "zero" {
		return p.ZeroValueCode()
	}
	if p.PlusBare.Mode == "reset" {
		return p.DefaultValueCode()
	}
	return ""
}

// ValuePlusCall returns the expression to evaluate for an assigned plus operation.
func (p *FunctionParameter) ValuePlusCall(valName string) string {
	if p.PlusValue.Func != nil && p.PlusValue.Func.FunctionName != "" {
		if p.PlusValue.Func.CommandPackageName != "" {
			return fmt.Sprintf("%s.%s(%s)", p.PlusValue.Func.CommandPackageName, p.PlusValue.Func.FunctionName, valName)
		}
		return fmt.Sprintf("%s(%s)", p.PlusValue.Func.FunctionName, valName)
	}
	if p.PlusValue.Mode == "set" {
		return valName
	}
	return valName
}

// IsSupportedOptionalValueType returns true if the parameter type is supported
// by the optional-value flag contract.
func (p *FunctionParameter) IsSupportedOptionalValueType() bool {
	if p.IsReader() || p.IsWriter() || p.IsFile() || p.IsFlagPresence() {
		return false
	}
	depth := p.PointerDepth()
	if p.IsSlice() {
		if depth > 1 {
			return false
		}
	} else {
		if depth > 2 {
			return false
		}
	}
	base := p.parserBaseType()
	if p.HasCustomParser() {
		return true
	}
	switch base {
	case "string", "bool", "time.Duration",
		"int", "int64", "int32", "int16", "int8",
		"uint", "uint64", "uint32", "uint16", "uint8",
		"float64", "float32":
		return true
	default:
		return false
	}
}

func (p *FunctionParameter) IsBool() bool {
	return p.parserBaseType() == "bool"
}

func (p *FunctionParameter) IsString() bool {
	return p.parserBaseType() == "string"
}

func (p *FunctionParameter) IsDuration() bool {
	return p.CanonicalBaseType() == "time.Duration"
}

func (p *FunctionParameter) IsWriter() bool {
	return p.CanonicalBaseType() == "io.Writer" || p.CanonicalBaseType() == "io.WriteCloser"
}

func (p *FunctionParameter) IsReader() bool {
	return p.CanonicalBaseType() == "io.Reader" || p.CanonicalBaseType() == "io.ReadCloser"
}

func (p *FunctionParameter) IsCloser() bool {
	return p.CanonicalBaseType() == "io.WriteCloser" || p.CanonicalBaseType() == "io.ReadCloser" || p.CanonicalBaseType() == "os.File"
}

func (p *FunctionParameter) IsFile() bool {
	return p.CanonicalBaseType() == "os.File"
}

func (p *FunctionParameter) HasCustomParser() bool {
	return p.Parser.Type == ParserTypeCustom && p.Parser.Func != nil && p.Parser.Func.FunctionName != ""
}

func (p *FunctionParameter) parserBaseType() string {
	if p.FlagValueBase != "" {
		return p.FlagValueBase
	}
	return p.BaseType()
}

func (p *FunctionParameter) ParserCall(valName string) string {
	if p.HasCustomParser() {
		if p.Parser.Func.CommandPackageName != "" {
			return fmt.Sprintf("%s.%s(%s)", p.Parser.Func.CommandPackageName, p.Parser.Func.FunctionName, valName)
		}
		return fmt.Sprintf("%s(%s)", p.Parser.Func.FunctionName, valName)
	}

	t := p.parserBaseType()
	if p.IsWriter() || p.IsReader() || p.IsFile() {
		// Handled specially in templates
		return ""
	}
	if t == "int" {
		return fmt.Sprintf("strconv.Atoi(%s)", valName)
	}
	if t == "time.Duration" {
		return fmt.Sprintf("time.ParseDuration(%s)", valName)
	}
	if t == "bool" {
		return fmt.Sprintf("strconv.ParseBool(%s)", valName)
	}
	if strings.HasPrefix(t, "int") {
		bits := t[3:]
		if bits == "" {
			bits = "0"
		}
		return fmt.Sprintf("strconv.ParseInt(%s, 10, %s)", valName, bits)
	}
	if strings.HasPrefix(t, "uint") {
		bits := t[4:]
		if bits == "" {
			bits = "64"
		}
		return fmt.Sprintf("strconv.ParseUint(%s, 10, %s)", valName, bits)
	}
	if strings.HasPrefix(t, "float") {
		bits := t[5:]
		return fmt.Sprintf("strconv.ParseFloat(%s, %s)", valName, bits)
	}
	return ""
}

func (p *FunctionParameter) CastCode(valName string) string {
	t := p.BaseType()
	// No cast needed if types match the parser return type
	switch t {
	case "int", "int64", "float64", "bool", "time.Duration", "string":
		return valName
	case "uint64":
		return valName // ParseUint returns uint64
	}
	return fmt.Sprintf("%s(%s)", t, valName)
}

func (p *FunctionParameter) TypeDescription() string {
	t := p.CanonicalBaseType()
	switch t {
	case "int":
		return "integer"
	case "bool":
		return "boolean"
	case "time.Duration":
		return "duration"
	case "io.Writer", "io.WriteCloser":
		return "file path (or '-' for stdout)"
	case "io.Reader", "io.ReadCloser":
		return "file path (or '-' for stdin)"
	default:
		return t
	}
}

// SubCommand represents a subcommand within a command tree.
type SubCommand struct {
	Metadata        *CommandMetadata
	ManSections     []ManSection
	Initializers    []*InitializerConfig
	SharedProviders []*SharedProviderConfig
	Requirements    []*RequirementConfig
	ExecutionSteps  []*ExecutionStep `json:"-"`
	*Command
	// Parent points to the parent command.
	Parent *SubCommand
	// SubCommands is the list of children subcommands.
	SubCommands []*SubCommand
	// SubCommandName is the name of this subcommand (the word used in the CLI).
	SubCommandName string
	// Aliases is a list of alternative names for this subcommand.
	Aliases []string
	// DefaultRoute specifies an explicit default route configured on or inherited by this subcommand.
	DefaultRoute string
	// IsDefault indicates whether this subcommand is marked as the application's default command on bare invocation.
	IsDefault bool
	// SubCommandStructName is the name of the generated struct for this subcommand.
	SubCommandStructName string
	// ConstructorMethodName is the name of the generated constructor method.
	ConstructorMethodName string
	// SubCommandFunctionName is the name of the function that implements this subcommand.
	SubCommandFunctionName string
	// SubCommandDescription is a short description.
	SubCommandDescription string
	// SubCommandExtendedHelp is the long help text.
	SubCommandExtendedHelp string
	// ImportPath is the import path where the subcommand is defined.
	ImportPath string
	// SubCommandPackageName is the package name where the subcommand is defined.
	SubCommandPackageName string
	// UsageFileName is the name of the file containing usage documentation.
	UsageFileName string
	// DefinitionFile is the path to the source file.
	DefinitionFile string
	// DocStart is the starting position of the docs.
	DocStart token.Pos
	// DocEnd is the ending position of the docs.
	DocEnd token.Pos
	// Parameters is the list of parameters for this subcommand.
	Parameters             []*FunctionParameter
	MixedDisplayParameters []*FunctionParameter `json:"-"`
	// ReturnsError indicates if the function returns an error.
	ReturnsError bool
	// ReturnCount is the number of return values.
	ReturnCount          int
	ActionSignatureError string          `json:"-"`
	ActionSignature      string          `json:"-"`
	ActionTypeImports    []TypeImportRef `json:"-"`
	ActionCanonicalPath  string          `json:"-"`
	DispatchMethod       string          `json:"-"`

	// CLIParser is the explicit runtime CLI parser backend selected for this subcommand.
	CLIParser string
	// ResolvedCLIParser is the validated runtime CLI parser backend after inheritance and generator defaults.
	ResolvedCLIParser string
}

// EffectiveCLIParser returns the nearest explicit parser selection. It does not
// apply a generator default or validate that a backend is implemented.
func (sc *SubCommand) EffectiveCLIParser() string {
	if sc == nil {
		return ""
	}
	if sc.CLIParser != "" {
		return sc.CLIParser
	}
	if sc.Parent != nil {
		return sc.Parent.EffectiveCLIParser()
	}
	if sc.Command != nil {
		return sc.Command.EffectiveCLIParser()
	}
	return ""
}

func (sc *SubCommand) ImportAlias() string {
	if sc == nil || sc.SubCommandPackageName == "" || sc.SubCommandPackageName == "main" {
		return ""
	}
	if sc.ImportPath == "" {
		return ""
	}
	base := path.Base(sc.ImportPath)
	if sc.SubCommandPackageName != base || slices.Contains(ReservedKeywords, sc.SubCommandPackageName) {
		return sc.SubCommandPackageName
	}
	return ""
}

func (sc *SubCommand) CallPackage() string {
	if sc == nil || sc.SubCommandPackageName == "" || sc.SubCommandPackageName == "main" {
		return ""
	}
	alias := sc.ImportAlias()
	if alias != "" {
		return alias
	}
	return sc.SubCommandPackageName
}

func (sc *SubCommand) HasAction() bool {
	return sc != nil && sc.SubCommandFunctionName != ""
}

// IsAppRoot reports whether c represents the application-level root command.
func (c *Command) IsAppRoot() bool {
	return c != nil
}

// CommandPath returns the subcommand path segments for the application root (always nil).
func (c *Command) CommandPath() []string {
	return nil
}

// DefaultRouteParts splits DefaultRoute into whitespace-delimited tokens.
func (c *Command) DefaultRouteParts() []string {
	if c == nil || c.DefaultRoute == "" {
		return nil
	}
	return strings.Fields(c.DefaultRoute)
}

// IsHelpDefaultRoute reports whether DefaultRoute targets the built-in help system.
func (c *Command) IsHelpDefaultRoute() bool {
	parts := c.DefaultRouteParts()
	return len(parts) > 0 && (strings.EqualFold(parts[0], "help") || strings.EqualFold(parts[0], "usage"))
}

// FindSubCommand looks up a subcommand path (e.g. ["tools", "docs", "simple"]) within the command tree,
// resolving canonical names and aliases at each intermediate and leaf step.
func (c *Command) FindSubCommand(path []string) *SubCommand {
	if c == nil || len(path) == 0 {
		return nil
	}
	currentList := c.SubCommands
	var found *SubCommand
	for _, segment := range path {
		found = nil
		for _, sc := range currentList {
			if strings.EqualFold(sc.SubCommandName, segment) {
				found = sc
				break
			}
			for _, alias := range sc.Aliases {
				if strings.EqualFold(alias, segment) {
					found = sc
					break
				}
			}
		}
		if found == nil {
			return nil
		}
		currentList = found.SubCommands
	}
	return found
}

// IsAppRoot reports whether sc is the synthetic application-root usage wrapper
// rather than a subcommand on a command path (even if that subcommand is named "root").
func (sc *SubCommand) IsAppRoot() bool {
	return sc != nil && sc.Parent == nil && sc.SubCommandName == ""
}

// CommandPath returns the explicit subcommand path segments relative to the application root.
func (sc *SubCommand) CommandPath() []string {
	if sc == nil || sc.IsAppRoot() {
		return nil
	}
	if sc.Parent == nil || sc.Parent.IsAppRoot() {
		return []string{sc.SubCommandName}
	}
	parentPath := sc.Parent.CommandPath()
	path := make([]string, 0, len(parentPath)+1)
	path = append(path, parentPath...)
	path = append(path, sc.SubCommandName)
	return path
}

func (sc *SubCommand) SubCommandSequence() string {
	return strings.Join(sc.CommandPath(), " ")
}

// HasDistinctRecursiveSubcommands reports whether recursive help renders a
// different subcommand listing (either additional descendants or different
// command-sequence labels) than shallow help.
func (sc *SubCommand) HasDistinctRecursiveSubcommands() bool {
	if sc == nil {
		return false
	}
	for _, child := range sc.SubCommands {
		if len(child.SubCommands) > 0 || child.SubCommandSequence() != child.SubCommandName {
			return true
		}
	}
	return false
}

func (sc *SubCommand) ParentCmdName() string {
	if sc.Parent != nil {
		return sc.Parent.SubCommandName
	}
	return ""
}

func (sc *SubCommand) HasSubcommands() bool {
	return len(sc.SubCommands) > 0
}

func displayWidth(s string) int {
	width := 0
	for i := 0; i < len(s); {
		if s[i] == '\x1b' && i+1 < len(s) && s[i+1] == '[' {
			i += 2
			for i < len(s) && ((s[i] >= '0' && s[i] <= '9') || s[i] == ';') {
				i++
			}
			if i < len(s) {
				i++
			}
			continue
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
		width++
	}
	return width
}

// UsageSubcommandWidth returns the width required by the labels visible in a
// usage listing. Recursive listings use complete command sequences; shallow
// listings use direct child names. Built-in help rows participate when they
// are displayed so their descriptions align with generated commands.
func (sc *SubCommand) UsageSubcommandWidth(recursive bool) int {
	if len(sc.SubCommands) == 0 {
		return 0
	}
	max := 0
	consider := func(label string) {
		if l := displayWidth(label); l > max {
			max = l
		}
	}
	var visit func([]*SubCommand)
	visit = func(commands []*SubCommand) {
		for _, child := range commands {
			if recursive {
				consider(child.SubCommandSequence())
			} else {
				consider(child.SubCommandName)
			}
			if recursive {
				visit(child.SubCommands)
			}
		}
	}
	visit(sc.SubCommands)
	if sc.HasAction() {
		consider("help")
		consider("usage")
	}
	return max
}

func (sc *SubCommand) ProgName() string {
	if sc == nil {
		return ""
	}
	prefix := ""
	if sc.Command != nil && sc.MainCmdName != "" {
		prefix = sc.MainCmdName + " "
	}
	return prefix + sc.SubCommandSequence()
}

func (sc *SubCommand) MaxFlagLength() int {
	max := 0
	for _, p := range sc.AllParameters() {
		if p.HasGenerator() || p.HasConstructor() || p.IsPositional || p.IsUnmatchedArgv {
			continue
		}
		l := displayWidth(p.FlagString())
		if l > max {
			max = l
		}
	}
	if len(sc.SubCommands) == 0 && sc.HasAction() {
		if l := displayWidth("-h, --help"); l > max {
			max = l
		}
	}
	return max
}

func (cmd *Command) HasUnmatchedArgv() bool {
	if cmd == nil {
		return false
	}
	return cmd.UnmatchedArgvParam() != nil
}

func (cmd *Command) UnmatchedArgvParam() *FunctionParameter {
	if cmd == nil {
		return nil
	}
	for _, p := range cmd.Parameters {
		if p.IsUnmatchedArgv {
			return p
		}
	}
	return nil
}

func requiredFlagPresent(params []*FunctionParameter) bool {
	for _, p := range params {
		if p.Required && !p.Inherited && !p.IsPositional && !p.HasGenerator() && !p.HasConstructor() && !p.IsUnmatchedArgv {
			return true
		}
	}
	return false
}

func (cmd *Command) HasRequiredFlags() bool {
	return requiredFlagPresent(cmd.Parameters)
}

// HasPlusMinusInHierarchy reports whether the root command uses the plus-minus runtime CLI parser backend.
func (cmd *Command) HasPlusMinusInHierarchy() bool {
	if cmd == nil {
		return false
	}
	return cmd.ResolvedCLIParser == "plus-minus"
}

// RequiredFlagSatisfier specifies a command receiver in the active command hierarchy
// and flag name that can satisfy a required parameter.
type RequiredFlagSatisfier struct {
	// Accessor is the receiver path relative to the executing subcommand struct (e.g. "RootCmd", "ParentCmd", or "" for self).
	Accessor string
	// FlagKey is the parameter key in seenFlags for that scope.
	FlagKey string
}

// PathRequiredFlag describes a required flag along the active command path,
// including its declaration command and the valid scope satisfiers.
type PathRequiredFlag struct {
	*FunctionParameter
	DeclaringCommand string
	Satisfiers       []RequiredFlagSatisfier
}

// PathRequiredFlags returns all non-positional required flags for the root command.
func (cmd *Command) PathRequiredFlags() []*PathRequiredFlag {
	if cmd == nil {
		return nil
	}
	var result []*PathRequiredFlag
	for _, p := range cmd.Parameters {
		if p.Required && !p.IsPositional && !p.HasGenerator() && !p.HasConstructor() {
			result = append(result, &PathRequiredFlag{
				FunctionParameter: p,
				DeclaringCommand:  cmd.MainCmdName,
				Satisfiers: []RequiredFlagSatisfier{
					{
						Accessor: "",
						FlagKey:  p.Name,
					},
				},
			})
		}
	}
	return result
}

// HasPathRequiredFlags reports whether there are required flags for the root command.
func (cmd *Command) HasPathRequiredFlags() bool {
	return len(cmd.PathRequiredFlags()) > 0
}

func (sc *SubCommand) HasRequiredFlags() bool {
	return requiredFlagPresent(sc.Parameters)
}

func (sc *SubCommand) HasUnmatchedArgv() bool {
	if sc == nil {
		return false
	}
	return sc.UnmatchedArgvParam() != nil
}

func (sc *SubCommand) UnmatchedArgvParam() *FunctionParameter {
	if sc == nil {
		return nil
	}
	for _, p := range sc.Parameters {
		if p.IsUnmatchedArgv {
			return p
		}
	}
	return nil
}

// HasPlusMinusInHierarchy reports whether this subcommand or any of its ancestors uses plus-minus.
func (sc *SubCommand) HasPlusMinusInHierarchy() bool {
	if sc == nil {
		return false
	}
	if sc.ResolvedCLIParser == "plus-minus" {
		return true
	}
	if sc.Parent != nil {
		return sc.Parent.HasPlusMinusInHierarchy()
	}
	if sc.Command != nil {
		return sc.Command.ResolvedCLIParser == "plus-minus"
	}
	return false
}

// PathRequiredFlags returns all non-positional required flags across the command hierarchy
// from root down to this subcommand, tracking declaration ownership and all valid scope satisfiers.
func (sc *SubCommand) PathRequiredFlags() []*PathRequiredFlag {
	if sc == nil {
		return nil
	}

	type scopeInfo struct {
		cmdName     string
		structName  string
		accessor    string
		params      []*FunctionParameter
		isPlusMinus bool
	}

	var scopes []scopeInfo
	if sc.Command != nil {
		scopes = append(scopes, scopeInfo{
			cmdName:     sc.MainCmdName,
			structName:  "RootCmd",
			accessor:    "RootCmd",
			params:      sc.Command.Parameters,
			isPlusMinus: sc.Command.ResolvedCLIParser == "plus-minus",
		})
	}

	var ancestors []*SubCommand
	for curr := sc.Parent; curr != nil; curr = curr.Parent {
		ancestors = append([]*SubCommand{curr}, ancestors...)
	}
	for _, a := range ancestors {
		scopes = append(scopes, scopeInfo{
			cmdName:     a.SubCommandName,
			structName:  a.SubCommandStructName,
			accessor:    a.SubCommandStructName,
			params:      a.Parameters,
			isPlusMinus: a.ResolvedCLIParser == "plus-minus",
		})
	}

	scopes = append(scopes, scopeInfo{
		cmdName:     sc.SubCommandName,
		structName:  sc.SubCommandStructName,
		accessor:    "", // self
		params:      sc.Parameters,
		isPlusMinus: sc.ResolvedCLIParser == "plus-minus",
	})

	type paramDeclaration struct {
		declaringScopeIndex int
		paramName           string
		primaryParam        *FunctionParameter
		isRequired          bool
	}

	var decls []*paramDeclaration

	for i, scope := range scopes {
		for _, p := range scope.params {
			if p.IsPositional || p.HasGenerator() || p.HasConstructor() || p.IsUnmatchedArgv {
				continue
			}

			isInherited := p.Inherited || (p.DeclaredIn != "" && p.DeclaredIn != scope.cmdName)
			if isInherited {
				targetName := p.Name
				if p.InheritedFrom != "" {
					targetName = p.InheritedFrom
				}
				var matched *paramDeclaration
				for idx := len(decls) - 1; idx >= 0; idx-- {
					d := decls[idx]
					if d.declaringScopeIndex < i {
						if p.DeclaredIn != "" && scopes[d.declaringScopeIndex].cmdName == p.DeclaredIn && d.paramName == targetName {
							matched = d
							break
						} else if p.DeclaredIn == "" && d.paramName == targetName {
							matched = d
							break
						}
					}
				}
				if matched != nil {
					if p.Required {
						matched.isRequired = true
					}
					continue
				}
			}

			decls = append(decls, &paramDeclaration{
				declaringScopeIndex: i,
				paramName:           p.Name,
				primaryParam:        p,
				isRequired:          p.Required,
			})
		}
	}

	var result []*PathRequiredFlag
	for _, decl := range decls {
		if !decl.isRequired {
			continue
		}

		var satisfiers []RequiredFlagSatisfier
		satisfiers = append(satisfiers, RequiredFlagSatisfier{
			Accessor: scopes[decl.declaringScopeIndex].accessor,
			FlagKey:  decl.paramName,
		})

		for k := decl.declaringScopeIndex + 1; k < len(scopes); k++ {
			scope := scopes[k]
			shadowed := false
			for _, pk := range scope.params {
				if pk.IsPositional || pk.HasGenerator() || pk.HasConstructor() || pk.IsUnmatchedArgv {
					continue
				}
				pkInherited := pk.Inherited || (pk.DeclaredIn != "" && pk.DeclaredIn != scope.cmdName)
				if !pkInherited && pk.Name == decl.paramName {
					shadowed = true
					break
				}
			}
			if shadowed {
				break
			}

			explicitlyInherited := false
			for _, pk := range scope.params {
				if pk.IsPositional || pk.HasGenerator() || pk.HasConstructor() || pk.IsUnmatchedArgv {
					continue
				}
				pkInherited := pk.Inherited || (pk.DeclaredIn != "" && pk.DeclaredIn != scope.cmdName)
				if pkInherited {
					matches := false
					if pk.DeclaredIn != "" && pk.DeclaredIn == scopes[decl.declaringScopeIndex].cmdName {
						if pk.InheritedFrom != "" && pk.InheritedFrom == decl.paramName {
							matches = true
						} else if pk.InheritedFrom == "" && pk.Name == decl.paramName {
							matches = true
						}
					} else if pk.InheritedFrom != "" && pk.InheritedFrom == decl.paramName {
						matches = true
					} else if pk.InheritedFrom == "" && pk.Name == decl.paramName {
						matches = true
					}
					if matches {
						explicitlyInherited = true
						satisfiers = append(satisfiers, RequiredFlagSatisfier{
							Accessor: scope.accessor,
							FlagKey:  pk.Name,
						})
						break
					}
				}
			}

			if explicitlyInherited {
				continue
			}

			if scope.isPlusMinus {
				satisfiers = append(satisfiers, RequiredFlagSatisfier{
					Accessor: scope.accessor,
					FlagKey:  decl.paramName,
				})
			}
		}

		result = append(result, &PathRequiredFlag{
			FunctionParameter: decl.primaryParam,
			DeclaringCommand:  scopes[decl.declaringScopeIndex].cmdName,
			Satisfiers:        satisfiers,
		})
	}

	return result
}

// HasPathRequiredFlags reports whether there are required flags across the path.
func (sc *SubCommand) HasPathRequiredFlags() bool {
	return len(sc.PathRequiredFlags()) > 0
}

// ParentAncestors returns the subcommand's ancestors ordered from top-most child
// of the root command down to sc.Parent.
func (sc *SubCommand) ParentAncestors() []*SubCommand {
	if sc == nil || sc.Parent == nil {
		return nil
	}
	var chain []*SubCommand
	for curr := sc.Parent; curr != nil; curr = curr.Parent {
		chain = append(chain, curr)
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	return chain
}

func (sc *SubCommand) ResolveInheritance() {
	for _, p := range sc.Parameters {
		if p.DeclaredIn != sc.SubCommandName && p.DeclaredIn != "" {
			ancestor := sc.FindAncestor(p.DeclaredIn)
			if ancestor != nil {
				// Find matching parameter in ancestor
				var parentParam *FunctionParameter
				for _, pp := range ancestor.Parameters {
					if pp.Name == p.Name || pp.Name == p.InheritedFrom {
						parentParam = pp
						break
					}
				}

				if parentParam != nil {
					if p.Description == "" {
						p.Description = parentParam.Description
					}
					if p.Default == "" {
						p.Default = parentParam.Default
					}
					if len(p.FlagAliases) == 0 {
						p.FlagAliases = parentParam.FlagAliases
					}
					if p.Generator.Type == "" && parentParam.Generator.Type != "" {
						p.Generator = parentParam.Generator
					}
					if p.Parser.Type == "" && parentParam.Parser.Type != "" {
						p.Parser = parentParam.Parser
					}
				}
			} else if sc.Command != nil && sc.MainCmdName == p.DeclaredIn {
				// Declared in Root Command
				for _, pp := range sc.Command.Parameters {
					if pp.Name == p.Name || pp.Name == p.InheritedFrom {
						if p.Description == "" {
							p.Description = pp.Description
						}
						if p.Default == "" {
							p.Default = pp.Default
						}
						if len(p.FlagAliases) == 0 {
							p.FlagAliases = pp.FlagAliases
						}
						if p.Generator.Type == "" && pp.Generator.Type != "" {
							p.Generator = pp.Generator
						}
						if p.Parser.Type == "" && pp.Parser.Type != "" {
							p.Parser = pp.Parser
						}
						break
					}
				}
			}
		}
	}
	for _, child := range sc.SubCommands {
		child.ResolveInheritance()
	}
}

func (sc *SubCommand) FindAncestor(name string) *SubCommand {
	curr := sc.Parent
	for curr != nil {
		if curr.SubCommandName == name {
			return curr
		}
		curr = curr.Parent
	}
	return nil
}

func (cmd *Command) ResolveInheritance() {
	for _, sc := range cmd.SubCommands {
		sc.ResolveInheritance()
	}
}

func (sc *SubCommand) HierarchyInitializers() []*InitializerConfig {
	var inits []*InitializerConfig
	if sc.Command != nil {
		inits = append(inits, sc.Command.Initializers...)
	}
	var ancestors []*SubCommand
	for curr := sc.Parent; curr != nil; curr = curr.Parent {
		ancestors = append(ancestors, curr)
	}
	for i := len(ancestors) - 1; i >= 0; i-- {
		inits = append(inits, ancestors[i].Initializers...)
	}
	inits = append(inits, sc.Initializers...)
	return inits
}

func (cmd *Command) HierarchyInitializers() []*InitializerConfig {
	return cmd.Initializers
}

// HasLifecycle reports whether any command in the tree uses shared providers, initializers, or execution steps.
func (cmd *Command) HasLifecycle() bool {
	if len(cmd.Initializers) > 0 || len(cmd.SharedProviders) > 0 || len(cmd.ExecutionSteps) > 0 {
		return true
	}
	for _, sc := range cmd.SubCommands {
		if sc.HasLifecycle() {
			return true
		}
	}
	return false
}

func (sc *SubCommand) HasLifecycle() bool {
	if len(sc.Initializers) > 0 || len(sc.SharedProviders) > 0 || len(sc.ExecutionSteps) > 0 {
		return true
	}
	for _, child := range sc.SubCommands {
		if child.HasLifecycle() {
			return true
		}
	}
	return false
}

// RootHasLifecycle reports whether the owning command tree uses shared lifecycle cleanup.
func (cmd *Command) RootHasLifecycle() bool {
	return cmd.HasLifecycle()
}

// RootHasLifecycle reports whether the owning command tree uses shared lifecycle cleanup.
func (sc *SubCommand) RootHasLifecycle() bool {
	return sc.Command != nil && sc.Command.HasLifecycle()
}

func (cmd *Command) FindParameter(name string) *FunctionParameter {
	for _, p := range cmd.Parameters {
		if p.Name == name {
			return p
		}
	}
	return nil
}

func (sc *SubCommand) FindParameter(name string) *FunctionParameter {
	for _, p := range sc.AllParameters() {
		if p.Name == name {
			return p
		}
	}
	return nil
}

func (cmd *Command) ResolveSharedProviders() error {
	return cmd.ResolveDependencies()
}

func (cmd *Command) allocateSharedProviderNames() {
	var resetSub func(sc *SubCommand)
	resetSub = func(sc *SubCommand) {
		for _, sp := range sc.SharedProviders {
			sp.AllocatedMethodName = ""
			sp.AllocatedOnceFieldName = ""
			sp.AllocatedValueFieldName = ""
			sp.AllocatedErrorFieldName = ""
		}
		for _, child := range sc.SubCommands {
			resetSub(child)
		}
	}
	for _, sp := range cmd.SharedProviders {
		sp.AllocatedMethodName = ""
		sp.AllocatedOnceFieldName = ""
		sp.AllocatedValueFieldName = ""
		sp.AllocatedErrorFieldName = ""
	}
	for _, sc := range cmd.SubCommands {
		resetSub(sc)
	}

	builtIns := map[string]bool{
		"Execute": true, "Usage": true, "UsageRecursive": true,
		"usageError": true, "commandPath": true, "commitAll": true, "hasSeenFlag": true,
		"Flags": true, "SubCommands": true, "CommandAction": true,
		"plusMinusCommit": true, "seenFlags": true,
		"FlagSet": true, "Commands": true, "Version": true, "Commit": true, "Date": true,
		"Stdin": true, "Stdout": true, "Stderr": true,
		"cleanups": true, "cleanupMu": true, "resets": true,
		"registerCleanup": true, "registerReset": true,
		"outputStdout": true, "outputStderr": true, "inputStdin": true,
		"NewVersionCmd": true,
		// Embedded *flag.FlagSet methods on RootCmd
		"Arg": true, "Args": true, "Bool": true, "BoolFunc": true, "BoolVar": true,
		"Duration": true, "DurationVar": true, "ErrorHandling": true,
		"Float64": true, "Float64Var": true, "Func": true, "Init": true,
		"Int": true, "Int64": true, "Int64Var": true, "IntVar": true,
		"Lookup": true, "NArg": true, "NFlag": true, "Name": true, "Output": true,
		"Parse": true, "Parsed": true, "PrintDefaults": true, "Set": true, "SetOutput": true,
		"String": true, "StringVar": true, "TextVar": true,
		"Uint": true, "Uint64": true, "Uint64Var": true, "UintVar": true,
		"Var": true, "Visit": true, "VisitAll": true,
	}

	var collectSubtreeNames func(sc *SubCommand, dst map[string]bool)
	collectSubtreeNames = func(sc *SubCommand, dst map[string]bool) {
		for _, p := range sc.Parameters {
			dst[p.Name] = true
			dst[p.ValueFieldName()] = true
		}
		if sc.ConstructorMethodName != "" {
			dst[sc.ConstructorMethodName] = true
		}
		for _, child := range sc.SubCommands {
			collectSubtreeNames(child, dst)
		}
	}

	copySet := func(src map[string]bool) map[string]bool {
		dst := make(map[string]bool, len(src))
		for k, v := range src {
			dst[k] = v
		}
		return dst
	}

	allocateHost := func(providers []*SharedProviderConfig, hostMembers, subtreeMethodBlockers map[string]bool) {
		for _, sp := range providers {
			nameBase := sp.Name
			if nameBase == "" && sp.Func != nil {
				nameBase = deriveDefaultProviderName(sp.Func.FunctionName, sp.Func.CommandPackageName)
			}
			baseMethod := toPascalCase(nameBase)
			if baseMethod == "" {
				baseMethod = "Resource"
			}
			methodName := pickUniqueName(baseMethod, []string{"Provide" + baseMethod}, baseMethod, hostMembers, subtreeMethodBlockers)
			if methodName != toPascalCase(sp.Name) {
				sp.AllocatedMethodName = methodName
			}
			hostMembers[methodName] = true
			subtreeMethodBlockers[methodName] = true

			baseField := toCamelCase(nameBase)
			if baseField == "" {
				baseField = "resource"
			}
			valField := pickUniqueName(baseField, []string{baseField + "Value"}, baseField, hostMembers)
			if valField != toCamelCase(sp.Name) {
				sp.AllocatedValueFieldName = valField
			}
			hostMembers[valField] = true

			onceField := pickUniqueName(baseField+"Once", nil, baseField+"Once", hostMembers)
			if onceField != toCamelCase(sp.Name)+"Once" {
				sp.AllocatedOnceFieldName = onceField
			}
			hostMembers[onceField] = true

			errField := pickUniqueName(baseField+"Err", nil, baseField+"Err", hostMembers)
			if errField != toCamelCase(sp.Name)+"Err" {
				sp.AllocatedErrorFieldName = errField
			}
			hostMembers[errField] = true
		}
	}

	rootMembers := copySet(builtIns)
	rootMethodBlockers := copySet(builtIns)
	rootAncestorParams := make(map[string]bool)
	for _, p := range cmd.Parameters {
		rootMembers[p.Name] = true
		rootMethodBlockers[p.Name] = true
		rootAncestorParams[p.Name] = true
	}
	for _, sc := range cmd.SubCommands {
		if sc.ConstructorMethodName != "" {
			rootMembers[sc.ConstructorMethodName] = true
			rootMethodBlockers[sc.ConstructorMethodName] = true
		}
		collectSubtreeNames(sc, rootMethodBlockers)
	}
	allocateHost(cmd.SharedProviders, rootMembers, rootMethodBlockers)

	var visitSub func(sc *SubCommand, ancestorMethods, ancestorParams map[string]bool)
	visitSub = func(sc *SubCommand, ancestorMethods, ancestorParams map[string]bool) {
		members := copySet(builtIns)
		for k := range ancestorMethods {
			members[k] = true
		}
		for k := range ancestorParams {
			members[k] = true
		}
		if sc.Parent != nil && sc.Parent.SubCommandStructName != "" {
			members[sc.Parent.SubCommandStructName] = true
		} else {
			members["RootCmd"] = true
		}
		methodBlockers := copySet(members)
		nextAncestorParams := copySet(ancestorParams)
		for _, p := range sc.Parameters {
			methodBlockers[p.Name] = true
			methodBlockers[p.ValueFieldName()] = true
			if !p.Inherited {
				members[p.Name] = true
				nextAncestorParams[p.Name] = true
			}
		}
		for _, child := range sc.SubCommands {
			if child.ConstructorMethodName != "" {
				members[child.ConstructorMethodName] = true
				methodBlockers[child.ConstructorMethodName] = true
			}
			collectSubtreeNames(child, methodBlockers)
		}
		allocateHost(sc.SharedProviders, members, methodBlockers)
		nextAncestorMethods := copySet(ancestorMethods)
		for _, sp := range sc.SharedProviders {
			nextAncestorMethods[sp.MethodName()] = true
		}
		for _, child := range sc.SubCommands {
			visitSub(child, nextAncestorMethods, nextAncestorParams)
		}
	}

	rootAncestorMethods := copySet(builtIns)
	for _, sp := range cmd.SharedProviders {
		rootAncestorMethods[sp.MethodName()] = true
	}
	for _, sc := range cmd.SubCommands {
		visitSub(sc, rootAncestorMethods, rootAncestorParams)
	}
}

func (sc *SubCommand) AllParameters() []*FunctionParameter {
	if sc.MixedDisplayParameters != nil {
		return sc.MixedDisplayParameters
	}
	var params []*FunctionParameter
	seen := make(map[string]bool)

	addParams := func(ps []*FunctionParameter) {
		for _, p := range ps {
			key := p.Name
			if p.InheritedFrom != "" {
				key = p.InheritedFrom
			}
			if !seen[key] {
				seen[key] = true
				params = append(params, p)
			}
		}
	}

	current := sc
	for current != nil {
		addParams(current.Parameters)
		current = current.Parent
	}

	if sc.Command != nil {
		addParams(sc.Command.Parameters)
	}
	return params
}

// ParameterGroup represents a group of parameters belonging to a specific command level.
// Used for displaying flags grouped by where they are defined.
type ParameterGroup struct {
	// CommandName is the name of the command that defines these parameters.
	CommandName string
	// Parameters is the list of parameters in this group.
	Parameters []*FunctionParameter
}

func (sc *SubCommand) ParameterGroups() []ParameterGroup {
	allParams := sc.AllParameters()
	grouped := make(map[string][]*FunctionParameter)
	for _, p := range allParams {
		if p.IsPositional || p.HasGenerator() || p.HasConstructor() || p.IsUnmatchedArgv {
			continue
		}
		grouped[p.DeclaredIn] = append(grouped[p.DeclaredIn], p)
	}

	if len(sc.SubCommands) == 0 && sc.HasAction() {
		leafName := sc.SubCommandName
		if leafName == "" && sc.MainCmdName != "" {
			leafName = sc.MainCmdName
		}
		hasHelp := false
		for _, p := range allParams {
			if p.IsPositional || p.HasGenerator() || p.HasConstructor() {
				continue
			}
			if p.Name == "help" || p.Name == "h" {
				hasHelp = true
				break
			}
			for _, a := range p.FlagAliases {
				if a == "help" || a == "h" {
					hasHelp = true
					break
				}
			}
		}
		if !hasHelp {
			helpParam := &FunctionParameter{
				Name:        "help",
				Type:        "bool",
				FlagAliases: []string{"h", "help"},
				Description: "Print this help message",
				DeclaredIn:  leafName,
			}
			grouped[leafName] = append(grouped[leafName], helpParam)
		}
	}

	var groups []ParameterGroup

	// Traverse from root to current to ensure order
	var stack []*SubCommand
	current := sc
	for current != nil {
		stack = append(stack, current)
		current = current.Parent
	}

	// Add root command (SubCommand.Command)
	if sc.MainCmdName != "" {
		name := sc.MainCmdName
		if params, ok := grouped[name]; ok {
			groups = append(groups, ParameterGroup{
				CommandName: name,
				Parameters:  params,
			})
			delete(grouped, name)
		}
	}

	// Iterate stack in reverse (Root -> Parent -> Child)
	for i := len(stack) - 1; i >= 0; i-- {
		cmd := stack[i]
		name := cmd.SubCommandName
		if name == "" {
			continue
		}
		if params, ok := grouped[name]; ok {
			groups = append(groups, ParameterGroup{
				CommandName: name,
				Parameters:  params,
			})
			delete(grouped, name)
		}
	}

	// Add any remaining groups (shouldn't happen if DeclaredIn is correct)
	var keys []string
	for k := range grouped {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, name := range keys {
		params := grouped[name]
		if name == "" {
			name = sc.MainCmdName
		}
		if name == "" {
			name = "unknown"
		}
		groups = append(groups, ParameterGroup{
			CommandName: name,
			Parameters:  params,
		})
	}

	return groups
}

func appendFlagsUsage(parts *[]string, params []*FunctionParameter) {
	hasFlags := false
	for _, p := range params {
		if !p.IsPositional && !p.HasGenerator() && !p.HasConstructor() && !p.IsUnmatchedArgv {
			hasFlags = true
			break
		}
	}
	if hasFlags {
		*parts = append(*parts, "[flags...]")
	}
}

func (sc *SubCommand) FullUsageString() string {
	var parts []string

	// Add root command
	if sc.Command != nil {
		parts = append(parts, sc.MainCmdName)
		rootParams := sc.Command.Parameters
		if sc.SubCommandName == "" && len(rootParams) == 0 {
			rootParams = sc.Parameters
		}
		appendFlagsUsage(&parts, rootParams)
	}

	// Traverse from root to current
	var stack []*SubCommand
	current := sc
	for current != nil {
		stack = append(stack, current)
		current = current.Parent
	}

	for i := len(stack) - 1; i >= 0; i-- {
		cmd := stack[i]
		if cmd.SubCommandName == "" {
			continue
		}
		parts = append(parts, cmd.SubCommandName)
		appendFlagsUsage(&parts, cmd.Parameters)
	}

	// Add positional arguments for the LEAF command (sc)
	// We only show positionals for the command we are running.
	for _, p := range sc.Parameters {
		if p.IsPositional {
			parts = append(parts, p.PositionalString())
		}
	}

	if len(sc.SubCommands) > 0 {
		parts = append(parts, "<subcommand>")
	}

	return strings.Join(parts, " ")
}

func (p *FunctionParameter) PositionalString() string {
	if p.IsVarArg {
		return fmt.Sprintf("[%s...]", p.Name)
	}
	if p.HasDefaultValue || p.Optional {
		return fmt.Sprintf("[%s]", p.Name)
	}
	return fmt.Sprintf("<%s>", p.Name)
}

func (sc *SubCommand) MaxPositionalLength() int {
	max := 0
	for _, p := range sc.Parameters {
		if !p.IsPositional {
			continue
		}
		if l := displayWidth(p.PositionalString()); l > max {
			max = l
		}
	}
	return max
}

func (sc *SubCommand) MaxDefaultLength() int {
	max := 0
	for _, p := range sc.AllParameters() {
		if p.IsPositional || p.HasGenerator() || p.HasConstructor() || p.IsUnmatchedArgv {
			continue
		}
		l := displayWidth(p.DefaultString())
		if l > max {
			max = l
		}
	}
	return max
}

// MaxUsageDefaultLength reports the display width of defaults after applying
// usage-specific stream descriptions.
func (sc *SubCommand) MaxUsageDefaultLength() int {
	max := 0
	for _, p := range sc.AllParameters() {
		if p.IsPositional || p.HasGenerator() || p.HasConstructor() || p.IsUnmatchedArgv {
			continue
		}
		l := len(p.UsageDefaultString())
		if l > max {
			max = l
		}
	}
	return max
}

func (p *FunctionParameter) HasGenerator() bool {
	return p.Generator.Type == SourceTypeGenerator || p.IsFlagPresence() || p.SharedProvider != nil
}

func (p *FunctionParameter) IsFlagPresence() bool {
	return p.Generator.Type == SourceTypeFlagPresence
}

// HasConstructor reports whether this value is supplied to the generated root
// constructor instead of the command-line parser or an execution-time provider.
func (p *FunctionParameter) HasConstructor() bool {
	return p.Generator.Type == SourceTypeConstructor
}

func (p *FunctionParameter) GeneratorCall() string {
	return p.GeneratorCallFor("", false)
}

// GeneratorCallFor renders a provider invocation using fields owned by receiver.
// Validation resolves and orders Inputs before templates use this method.
func (p *FunctionParameter) GeneratorCallFor(receiver string, fields bool) string {
	if p.Generator.Func != nil && p.Generator.Func.FunctionName != "" {
		args := make([]string, 0, len(p.Generator.Inputs))
		for i, input := range p.Generator.Inputs {
			mode := p.Generator.MixedInputs[i]
			if mode.Field != "" {
				input = mode.Field
			}
			if mode.Aggregate {
				input = MixedAggregateField(input)
			}
			if mode.Accessor != "" {
				input = mode.Accessor + "." + input
			}
			if mode.Expand {
				input += "..."
			}
			if fields && receiver != "" {
				args = append(args, receiver+"."+input)
			} else {
				args = append(args, input)
			}
		}
		argumentList := strings.Join(args, ", ")
		if p.Generator.Func.CommandPackageName != "" {
			return fmt.Sprintf("%s.%s(%s)", p.Generator.Func.CommandPackageName, p.Generator.Func.FunctionName, argumentList)
		}
		return fmt.Sprintf("%s(%s)", p.Generator.Func.FunctionName, argumentList)
	}
	return ""
}

// OrderedGenerators returns provider-backed local parameters in deterministic
// dependency order. Command validation must be called first.
func OrderedGenerators(params []*FunctionParameter) []*FunctionParameter {
	byName := make(map[string]*FunctionParameter)
	for _, param := range params {
		if param.Generator.Type == SourceTypeGenerator && !param.Inherited && param.SharedProvider == nil {
			byName[param.Name] = param
		}
	}
	state := make(map[string]uint8)
	var ordered []*FunctionParameter
	var visit func(*FunctionParameter)
	visit = func(param *FunctionParameter) {
		if state[param.Name] == 2 {
			return
		}
		state[param.Name] = 1
		for _, input := range param.Generator.Inputs {
			if dependency := byName[input]; dependency != nil {
				visit(dependency)
			}
		}
		state[param.Name] = 2
		ordered = append(ordered, param)
	}
	for _, param := range params {
		if param.Generator.Type == SourceTypeGenerator && !param.Inherited && param.SharedProvider == nil {
			visit(param)
		}
	}
	return ordered
}

// DispatchMethodName uses the same word normalization as generated provider names.
func DispatchMethodName(path string) string { return toPascalCase(path) }

// DispatcherFieldName keeps the optional receiver separate from application fields.
func (cmd *Command) DispatcherFieldName() string {
	used := map[string]bool{}
	for _, p := range cmd.Parameters {
		used[p.Name] = true
	}
	for _, sp := range cmd.SharedProviders {
		used[sp.ValueFieldName()] = true
		used[sp.OnceFieldName()] = true
		used[sp.ErrorFieldName()] = true
		used[sp.MethodName()] = true
	}
	for _, sc := range cmd.SubCommands {
		used[sc.ConstructorMethodName] = true
	}
	return pickUniqueName("dispatcher", []string{"actionReceiver"}, "dispatcher", used)
}

func (cmd *Command) RootOptionsDispatcherFieldName() string {
	used := map[string]bool{cmd.RootOptionsIOFieldName(): true}
	for _, p := range cmd.ConstructorParameters() {
		used[cmd.ConstructorOptionFieldName(p)] = true
	}
	return pickUniqueName("Dispatcher", []string{"ActionReceiver"}, "Dispatcher", used)
}

// ConstructorOptionFieldName exports constructor options from a reusable package.
// Ordinary mode retains the original field names and output.
func (cmd *Command) ConstructorOptionFieldName(target *FunctionParameter) string {
	if !cmd.Separated() {
		return target.Name
	}
	used := map[string]bool{}
	for _, p := range cmd.ConstructorParameters() {
		name := pickUniqueName(toPascalCase(p.Name), nil, toPascalCase(p.Name), used)
		if p == target {
			return name
		}
		used[name] = true
	}
	return toPascalCase(target.Name)
}

func actionParameters(params []*FunctionParameter) []*FunctionParameter {
	return slices.DeleteFunc(slices.Clone(params), func(p *FunctionParameter) bool { return p.MixedFlag })
}

func (cmd *Command) ActionParameters() []*FunctionParameter { return actionParameters(cmd.Parameters) }

func (sc *SubCommand) ActionParameters() []*FunctionParameter { return actionParameters(sc.Parameters) }

func mixedMode(params []*FunctionParameter) bool {
	return slices.ContainsFunc(params, func(p *FunctionParameter) bool { return p.MixedTail || p.TypedUnmatched })
}

func (cmd *Command) MixedMode() bool { return mixedMode(cmd.Parameters) }

func (sc *SubCommand) MixedMode() bool { return mixedMode(sc.Parameters) }

func (cmd *Command) MixedTree() bool {
	return cmd.MixedMode() || slices.ContainsFunc(cmd.SubCommands, (*SubCommand).MixedTree)
}

func (sc *SubCommand) MixedTree() bool {
	return sc.MixedMode() || slices.ContainsFunc(sc.SubCommands, (*SubCommand).MixedTree)
}

func legacyBooleanFlags(params []*FunctionParameter) bool {
	return slices.ContainsFunc(params, func(p *FunctionParameter) bool { return p.LegacyBoolValues && !p.Inherited })
}
func (cmd *Command) LegacyBooleanTree() bool {
	return legacyBooleanFlags(cmd.Parameters) || slices.ContainsFunc(cmd.SubCommands, (*SubCommand).hasLegacyBooleanFlags)
}
func (sc *SubCommand) hasLegacyBooleanFlags() bool {
	return legacyBooleanFlags(sc.Parameters) || slices.ContainsFunc(sc.SubCommands, (*SubCommand).hasLegacyBooleanFlags)
}
func (sc *SubCommand) LegacyBooleanTree() bool { return sc.Command.LegacyBooleanTree() }

func (cmd *Command) MixedPath() string { return cmd.MainCmdName }

func (sc *SubCommand) MixedPath() string { return sc.ProgName() }

func ordinaryPositionalParams(params []*FunctionParameter) []*FunctionParameter {
	return slices.DeleteFunc(slices.Clone(params), func(p *FunctionParameter) bool { return p.MixedTail || p.TypedUnmatched })
}

func (cmd *Command) OrdinaryPositionalParams() []*FunctionParameter {
	return ordinaryPositionalParams(cmd.Parameters)
}

func (sc *SubCommand) OrdinaryPositionalParams() []*FunctionParameter {
	return ordinaryPositionalParams(sc.Parameters)
}

type MixedProviderInput struct {
	Aggregate bool
	Expand    bool
	Accessor  string
	Field     string
}

// IsMixedValueSource is also true for a fixed ancestor flag explicitly bound
// to a descendant's mixed tail.
func (p *FunctionParameter) IsMixedValueSource() bool {
	return p.MixedFlag || p.MixedInheritedSource
}

func (p *FunctionParameter) UsesMixedBinding() bool {
	return p.MixedFlag || p.TypedUnmatched || p.FlagValueBase != "" && p.FlagValueBase != p.BaseType()
}

func (p *FunctionParameter) MixedProviderBinding(sig ResolvedParamSpec) (MixedProviderInput, error) {
	key := p.CanonicalTypeKey
	switch {
	case sig.CanonicalTypeKey == key && !sig.IsVariadic:
		return MixedProviderInput{}, nil
	case sig.CanonicalTypeKey == "[]"+key:
		p.MixedAggregate = true
		return MixedProviderInput{Aggregate: true, Expand: sig.IsVariadic}, nil
	default:
		return MixedProviderInput{}, fmt.Errorf("flag %s supplies %s, which cannot bind to %s", p.Name, p.Type, sig.Type)
	}
}

func MixedAggregateField(name string) string { return "mixedValues_" + name }

func (p *FunctionParameter) MixedAggregateField() string { return MixedAggregateField(p.Name) }

// StrictPositionalsEnabled reports the nearest explicitly selected policy.
func (cmd *Command) StrictPositionalsEnabled() bool {
	return cmd.Metadata == nil || cmd.Metadata.AllowSurplusPositionals == nil || !*cmd.Metadata.AllowSurplusPositionals
}

func (sc *SubCommand) StrictPositionalsEnabled() bool {
	if sc.Metadata != nil && sc.Metadata.AllowSurplusPositionals != nil {
		return !*sc.Metadata.AllowSurplusPositionals
	}
	if sc.Parent != nil {
		return sc.Parent.StrictPositionalsEnabled()
	}
	return sc.Command == nil || sc.Command.StrictPositionalsEnabled()
}

// PositionalCapacity reports the fixed number of accepted words, or -1 when
// an argument captures a tail (its own bounds are checked by the binder).
func positionalCapacity(params []*FunctionParameter) int {
	capacity := 0
	for _, p := range params {
		if p.Inherited {
			continue
		}
		if p.IsUnmatchedArgv || p.MixedTail || p.IsVarArg {
			return -1
		}
		if p.IsPositional && p.PositionalArgIndex > capacity {
			capacity = p.PositionalArgIndex
		}
	}
	return capacity
}

func (cmd *Command) PositionalCapacity() int   { return positionalCapacity(cmd.Parameters) }
func (sc *SubCommand) PositionalCapacity() int { return positionalCapacity(sc.Parameters) }
