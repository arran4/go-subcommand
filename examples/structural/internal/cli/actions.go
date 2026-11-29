package cli

import (
	"fmt"
	"io"
	"strings"
	"time"

	"example.com/structural/cmd"
	"example.com/structural/internal/interactive"
	"example.com/structural/internal/management"
	errors "example.com/structural/internal/other"
)

// Root is a subcommand `application` -- Application management.
// Aliases: run
// Flags:
//
//	context: (root context) Caller-owned application context.
func Root(context management.Context) { fmt.Println("standalone:root") }

// Context is a subcommand `application context` -- Context commands.
// Flags:
//
//	context: (from parent) Caller-owned application context.
func Context(context management.Context) {}

// ShowContext is a subcommand `application context show` -- Show inherited context.
// Flags:
//
//	context: (from parent) Caller-owned context.
func ShowContext(context management.Context) { fmt.Println("context:" + context.Label) }

// Session is a command `application session` -- Session management.
// Initializer: "example.com/structural/internal/management".InitializeSession

// List is a subcommand `application session list` -- List sessions.
// Aliases: ls
// Flags:
//
//	all: --all List all sessions.
func List(all bool) error { management.List(all); return nil }

// Switch is a subcommand `application session switch` -- Switch session.
// Flags:
//
//	name: (parser: "example.com/structural/internal/management".ParseName) @1 Session name.
func Switch(name management.Name) error { management.Switch(name); return nil }

// History is a subcommand `application history screen` -- Show screen history.
func History() { fmt.Println("standalone:history") }

// Shell is a subcommand `application shell` -- Run commands in the interactive session.
func Shell() error { return interactive.Demo() }

// Echo is a subcommand `application echo` -- Echo words.
// Flags:
//
//	words: ... Words to echo.
func Echo(words ...string) { fmt.Println(strings.Join(words, "/")) }

// Arguments is a subcommand `application arguments` -- Parse ordinary Go values.
// Flags:
//
//	verbose: --verbose Enable verbose output.
//	count: --count Number of items.
//	delay: --delay Delay duration.
//	label: --label Optional label pointer.
//	items: --item Repeated items.
//	name: @1 Positional name.
func Arguments(verbose bool, count int, delay time.Duration, label *string, items []string, name string) {
	labelValue := "<nil>"
	if label != nil {
		labelValue = *label
	}
	fmt.Printf("arguments:verbose=%t count=%d delay=%s label=%s items=%v name=%s\n", verbose, count, delay, labelValue, items, name)
}

// Count is a subcommand `application count` -- Preserve named argument and return types.
// Flags:
//
//	count: (parser: "example.com/structural/internal/management".ParseCount) --count Count value.
func Count(count management.Count) management.Count {
	fmt.Printf("count:%d\n", count)
	return count
}

// Write is a subcommand `application write` -- Write using an owned or borrowed stream.
// Requires: management.Open, management.Guard
// Flags:
//
//	resource: Required provider resource.
//	out: (default: "-") --out Output stream.
func Write(resource *management.Resource, out io.WriteCloser) error { return management.Write(out) }

// Inspect is a subcommand `application inspect` -- Preserve anonymous return types.
func Inspect() struct{ Name management.Name } {
	fmt.Println("standalone:inspect")
	return struct{ Name management.Name }{Name: "standalone"}
}

// Read is a subcommand `application read` -- Read a borrowed input stream.
// Flags:
//
//	in: (default: "-") --in Input stream.
func Read(in io.ReadCloser) error {
	data, err := io.ReadAll(in)
	fmt.Print(string(data))
	return err
}

// Fail is a subcommand `application fail` -- Preserve process error conventions.
// Flags:
//
//	kind: @1 Error kind.
func Fail(kind string) error {
	switch kind {
	case "exit":
		return &cmd.ErrExitCode{Code: 7}
	case "usage-error":
		return cmd.ErrUsage
	case "print-help":
		return cmd.ErrPrintHelp
	default:
		return fmt.Errorf("action failed")
	}
}

// Save is a subcommand `application save` -- Write a positional output stream.
// Flags:
//
//	out: @1 Output stream.
func Save(out io.Writer) error { return management.Write(out) }

// Pair is a subcommand `application pair` -- Preserve types with colliding package names.
// Flags:
//
//	value: (parser: "example.com/structural/internal/other".ParseName) --value Shared named value.
func Pair(value errors.Name) management.Name { return management.Name(value) }
