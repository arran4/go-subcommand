package management

import (
	"fmt"
	"io"
	"strconv"
)

type Named struct{}

func (Named) Name() Name { return "named" }

type Context struct{ Label string }

type Name string

func ParseName(s string) (Name, error) {
	if s == "" {
		return "", fmt.Errorf("empty session name")
	}
	return Name(s), nil
}

type Count int

func ParseCount(s string) (Count, error) { n, err := strconv.Atoi(s); return Count(n), err }

var Events []string
var FailProvider, FailGuard, FailInitializer bool

func InitializeSession() error {
	Events = append(Events, "init:session")
	if FailInitializer {
		return fmt.Errorf("initializer failed")
	}
	return nil
}

type Resource struct{}

func (*Resource) Close() error { Events = append(Events, "close"); return nil }
func Open() (*Resource, error) {
	Events = append(Events, "open")
	if FailProvider {
		return nil, fmt.Errorf("provider failed")
	}
	return &Resource{}, nil
}
func Guard(resource *Resource) error {
	Events = append(Events, "guard")
	if FailGuard {
		return fmt.Errorf("guard failed")
	}
	return nil
}
func List(all bool)             { fmt.Printf("standalone:list all=%t\n", all) }
func Switch(name Name)          { fmt.Printf("standalone:switch %s\n", name) }
func Write(out io.Writer) error { _, err := fmt.Fprintln(out, "standalone:write"); return err }
