package app

type Resource struct{}

func Open() (*Resource, error)                { return &Resource{}, nil }
func Seed() (int, error)                      { return 7, nil }
func Initialize() error                       { return nil }
func ParseLabel(value string) (string, error) { return "parsed:" + value, nil }

// Ordinary application functions retain arbitrary result shapes.
func Value() string       { return "value" }
func Pair() (string, int) { return "value", 7 }

// Method is a subcommand `app method` -- Methods are not annotated actions.
func (*Resource) Method() string { return "method" }

// Run is a subcommand `app` -- Supporting functions keep their result contracts.
// Initializer: Initialize
// Requires: Open, Seed (always)
// Flags:
//
//	resource: Shared resource.
//	label: (parser: ParseLabel) --label Label to convert.
func Run(resource *Resource, label string) error { return nil }
