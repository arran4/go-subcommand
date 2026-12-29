package model

import "fmt"

// NoCommandPolicy controls a root invocation without a selected command.
type NoCommandPolicy string

const (
	NoCommandDefault NoCommandPolicy = ""
	NoCommandError   NoCommandPolicy = "error"
)

// CommandMetadata describes a command without registering an executable action.
// Metadata may enrich an action discovered independently from Go source.
type CommandMetadata struct {
	Path             string
	Description      string
	ExtendedHelp     string
	Aliases          []string
	DefaultRoute     string
	NoCommand        NoCommandPolicy
	VersionFormatter *FuncRef `json:",omitempty"`
	ErrorFormatter   *FuncRef `json:",omitempty"`
	ExitStatus       *FuncRef `json:",omitempty"`
	CLIParser        string
	Filename         string
	Line             int
	Initializers     []*InitializerConfig
	SharedProviders  []*SharedProviderConfig
	Requirements     []*RequirementConfig
}

// ManSection is a validated, command-scoped manual appendix.
type ManSection struct {
	Name string
	Text string
}

func metadataError(metadata *CommandMetadata, err error) error {
	if metadata == nil || err == nil {
		return err
	}
	return fmt.Errorf("%s:%d: %w", metadata.Filename, metadata.Line, err)
}

// EntryPointFunctions returns the statically selected root-only rendering
// and status functions. They are not action or provider registrations.
func (c *Command) EntryPointFunctions() []*FuncRef {
	if c.Metadata == nil {
		return nil
	}
	return []*FuncRef{c.Metadata.VersionFormatter, c.Metadata.ErrorFormatter, c.Metadata.ExitStatus}
}

func (r *FuncRef) QualifiedName() string {
	if r.CommandPackageName != "" {
		return r.CommandPackageName + "." + r.FunctionName
	}
	return r.FunctionName
}
