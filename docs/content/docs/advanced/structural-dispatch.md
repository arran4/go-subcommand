---
title: "Reusable structural action dispatch"
weight: 13
---

**Since version:** unreleased. Published v0.0.34 does not include this feature.
The generator requires Go 1.26.0; generated applications support Go 1.22 and
are compiled and exercised with Go 1.22.12 in the regression suite.

Use this optional mode when an application must run its generated command grammar
inside another package, such as an interactive shell. Ordinary generation keeps
its existing executable layout and direct function calls.

## Generate and run the complete example

The [structural example](https://github.com/arran4/go-subcommand/tree/main/examples/structural)
is a standalone module with annotated [CLI actions](https://github.com/arran4/go-subcommand/blob/main/examples/structural/internal/cli/actions.go),
shared [management infrastructure](https://github.com/arran4/go-subcommand/blob/main/examples/structural/internal/management/management.go),
and an [interactive consumer](https://github.com/arran4/go-subcommand/blob/main/examples/structural/internal/interactive/interactive.go).
Until a release includes this feature, use the implementation checkout:

```sh
cd examples/structural
go generate ./...
go test ./...
GOTOOLCHAIN=go1.22.12 go test ./...
go build ./cmd/application
go install ./cmd/application
./application session list --all
./application session switch work
./application session list --help
./application help
./application shell
```

The first two commands print:

```text
standalone:list all=true
standalone:switch work
```

Both help commands print generated usage. The last invocation starts the
example's interactive action and prints:

```text
embedded:list session=initial all=true calls=1
embedded:list session=work all=false calls=2
external decision: application history screen (HistoryScreen)
```

The complete example configuration is:

```text
format-version: 1
separate-dispatch: true
dispatcher-package: dispatch
emit-go-generate: false
project-provenance: false
timestamp: false
```

The example's `go:generate` directive runs the containing checkout's generator.
In an application using an installed version that includes the feature, use
`gosubc generate --config gosubc.mdc`. Explicit flags override file values.
`--separate-dispatch` enables the mode and `--dispatcher-package commands`
changes its package name. A package name alone does not enable the mode;
`--separate-dispatch=false` disables it independently of a configured name.
Names must be Go identifiers. `main`, `_`, and `templates` are reserved for executable or generated-layout
reasons. The default is outside Go’s `internal` boundary; an explicitly chosen
`internal` package follows Go’s usual import-access rules.

Programmatic callers use the existing typed `GenerateOptions` or
`GenerateCLIOptions`: set `SeparateDispatch: true` and optionally
`DispatcherPackage: "commands"`. Existing positional generator APIs remain
available. Existing template overlays still apply; the additional adapter uses
`dispatcher.go.gotmpl`, and dispatch-specific snippets live in
`templates/common/dispatch.gotmpl`.

## Generated layout and dependencies

```text
cmd/
    errors.go
    application/
        main.go
        process.go
        dispatcher.go
        dispatch/
            root.go
            root_test.go
            flag_helpers.go
            session.go
            session_list.go
            session_list_test.go
            session_switch.go
        templates/
            templates.go
            application_usage.txt
            session_usage.txt
            list_usage.txt
            switch_usage.txt
```

This is the session subset of the complete example's output; the linked example
also contains its other command files. `go build ./cmd/application` and
`go install ./cmd/application` retain the executable path. `main.version`,
`main.commit`, and `main.date` retain their linker names, for example:

```sh
go build -ldflags '-X main.version=demo -X main.commit=local -X main.date=today' -o application ./cmd/application
./application version
```

```text
Version: demo
Commit: local
Date: today
```

The existing shared errors and usage templates packages remain in place.
There is one additional generated package. No gosubc runtime is imported.

The example's import graph is:

```text
main -> cli -> interactive -> dispatch -> management
main -> dispatch
main -> cli -> management
dispatch -> generated templates and shared errors
```

The dispatcher imports shared types, parsers, providers and guards when needed.
It does not import CLI implementations just to call their actions. Main's
complete `defaultDispatcher` adapter makes those calls. Types must retain their
actual Go identity: a named `management.Name` stays that type. Put shared
infrastructure in an importable package that keeps this graph acyclic. A type
alias in `cli` can still introduce `cli -> interactive -> dispatch -> cli`;
ordinary Go compiler diagnostics report consumer-created import cycles.

## Supply an application-owned partial receiver

This is the complete interactive consumer from the tested example:

```go
package interactive

import (
	"fmt"
	"io"

	"example.com/structural/cmd/application/dispatch"
	"example.com/structural/internal/management"
)

type Session struct {
	Name  management.Name
	Lists int
}
type Receiver struct {
	Session *Session
	Out     io.Writer
}

func (r *Receiver) SessionList(all bool) error {
	r.Session.Lists++
	_, err := fmt.Fprintf(r.Out, "embedded:list session=%s all=%t calls=%d\n", r.Session.Name, all, r.Session.Lists)
	return err
}
func (r *Receiver) SessionSwitch(name management.Name) error { r.Session.Name = name; return nil }

// Execute creates independent flag/provider/cleanup state for each invocation.
// The application owns and may share the receiver and its session.
func Execute(receiver interface{}, streams dispatch.CommandIO, args []string) error {
	root, err := dispatch.NewRootWithOptions("application", "embedded", "none", "unknown", dispatch.RootOptions{
		Dispatcher: receiver,
		Context:    management.Context{Label: "embedded"},
		IO:         streams,
	})
	if err != nil {
		return err
	}
	return root.Execute(args)
}

func Demo() error {
	r := &Receiver{Session: &Session{Name: "initial"}, Out: io.Discard}
	var output stringWriter
	r.Out = &output
	streams := dispatch.CommandIO{Stdout: &output, Stderr: &output}
	for _, args := range [][]string{{"session", "list", "--all"}, {"session", "switch", "work"}, {"session", "ls"}} {
		if err := Execute(r, streams, args); err != nil {
			return err
		}
	}
	fmt.Print(string(output))
	err := Execute(r, streams, []string{"history", "screen"})
	if missing, ok := err.(*dispatch.ErrDispatcherMethodNotImplemented); ok {
		// The shell could execute the original argv externally here. This fixture
		// reports that decision; the generator never starts another process.
		fmt.Printf("external decision: %s (%s)\n", missing.Command, missing.Method)
		return nil
	}
	return err
}

type stringWriter string

func (s *stringWriter) Write(p []byte) (int, error) { *s += stringWriter(p); return len(p), nil }
```

The receiver implements only `SessionList(bool) error` and
`SessionSwitch(management.Name) error`; it carries the existing session and an
output writer. It has no `HistoryScreen` method. `Execute` supplies the same
typed constructor context and invocation streams through `RootOptions` while
creating independent flags, providers, and cleanup state for every call.
In separated mode, constructor-option fields are exported (`context` becomes
`Context`); the existing typed `NewRootWithContext` constructor is also retained.
Supply both a receiver and constructor context through `NewRootWithOptions`.

A nil interface receiver is valid for help/version and declines executable
actions. A typed nil pointer with the required methods satisfies Go's interface
assertion normally: its method must handle nil, or the caller must avoid it.
The generator does not use reflection to reinterpret typed nils.

Canonical paths omit the executable name and join normalized exported words:
`application session list` becomes `SessionList`, `instances list` becomes
`InstancesList`, and `history screen` becomes `HistoryScreen`. Hyphens,
underscores and word boundaries use the generator's existing Pascal-case
normalization. The root action is `Root`. Aliases, including root-action aliases,
use the original method. Collisions such as `session-list` versus `session list`,
or a root action versus an executable `root` subcommand, fail generation with
both canonical paths; names never gain arbitrary numeric suffixes.

Each selected action uses one inline structural assertion before its existing
execution pipeline. The default adapter forwards the exact Go signature,
including named parameters and variadic arguments. Annotated actions must return
no result or one `error`; named error results such as `(err error)` are accepted.
Non-error and multiple results are generation errors in both modes. Write output
in the action body. A single error retains the existing help, usage, explicit-exit
and action-error behavior, including `cmd.ErrExitCode`. Supporting functions keep
their existing result contracts; see [action results](../../usage/defining-commands/#action-results). Unexported signature types/members and
types defined in `package main` cannot form a reusable public method contract
and produce diagnostics. Action functions in `package main` must belong to
the generated executable package; put other entry actions in an importable
package such as `internal/cli`. Generic action functions require explicit type
arguments and are unsupported; a named exported concrete type is the usual
remedy. The supplied source parser must expose action signatures for this mode.

## Error and lifecycle boundary

A recognized action that lacks its required method returns
`*dispatch.ErrDispatcherMethodNotImplemented` with `Command` and `Method`.
This direct boundary error precedes generated file/stream acquisition,
providers, guards, initializers and the action. Lexical flag and positional
validation still runs first. Unknown commands and malformed argv remain usage
errors, providers retain their own failures, and accepted actions keep ordinary
error wrapping. Parser backends retain their existing grammars, including
Go-flag's behavior for unused trailing root arguments.

The example checks the direct missing-method result before deciding whether
external execution is appropriate. It does not launch anything. A shell owns
that policy and must not replay malformed arguments or a failed accepted action.
User-defined parsers, default expressions and flag conversions run during
binding and root construction: keep them free of business side effects if a
missing method may trigger replay. Do not classify arbitrary errors nested
inside an action failure as a declined invocation.

Help at the root, nested commands, aliases and recursive `help -deep`, plus the
built-in version command, works without action implementations and without
selected business initialization. Accepted actions still run all required
guards/providers and reverse-order cleanup. Borrowed invocation streams remain
caller-owned; files opened for a selected accepted invocation remain
invocation-owned. Receiver state belongs to the application and can be shared
across fresh roots. Reusing a single root as a resettable command engine is not
an additional contract of this feature.

## Supporting declarations in the action package

An action package can also own its custom parser, provider, initializer, default
expression and named types, provided that it does not import its generated
dispatcher. The example's complete [operations source](https://github.com/arran4/go-subcommand/blob/main/examples/structural/internal/operations/operations.go)
uses the existing annotations:

```go
// Package errors deliberately collides with the generated errors import.
package errors

import (
	"fmt"
)

func ParseName(value string) (string, error) {
	fmt.Println("parse:" + value)
	return "parsed:" + value, nil
}
func OpenResource() (string, error) { fmt.Println("provide:local"); return "local-resource", nil }
func Initialize() error             { fmt.Println("initialize:local"); return nil }
func DefaultLabel() string          { return "local-default" }

// Root is a subcommand `support` -- Same-package command infrastructure.
// Initializer: Initialize
// Flags:
//
//	name: (parser: ParseName) --name Name to convert.
//	resource: (generator: OpenResource) Local resource.
//	label: (default: errors.DefaultLabel()) --label Local default expression.
func Root(name, resource, label string) error {
	fmt.Printf("root:%s:%s:%s\n", name, resource, label)
	return nil
}
```

This complete root example uses the same declarations as the linked source.
It deliberately declares `package errors` to exercise alias collisions with
standard-library `errors`. Generated dispatch code imports it as `errors_2`
and calls its helpers. The sibling `supportvalues` package declares `package
testing`, imported as `alt` by the actions, exercising a distinct import path,
package name and source alias. Root and nested invocations work in both modes:

```sh
cd examples/structural
go generate ./...
GOTOOLCHAIN=go1.22.12 go run ./cmd/support --name Ada
GOTOOLCHAIN=go1.22.12 go run ./cmd/support remote work
```

```text
parse:Ada
initialize:local
provide:local
root:parsed:Ada:local-resource:local-default
parse-remote:work
initialize:local
initialize:remote
provide:remote
remote:remote:work:remote-resource:remote-default
```

## Generated tests

Both modes emit one test file per root and subcommand. Separated tests supply
private test-only receivers with exact action signatures. Error-returning methods
use `return nil`.
Each invocation constructs a fresh root, checks that the selected method ran,
and compares captured arguments with the parsed fields and known input values.
The `arguments` and `echo` commands exercise flags, positionals, pointers, slices,
durations and variadics. Constructor context retains its exact type.

Help and unknown-flag checks remain independent of action implementations;
unknown-flag checks are omitted for commands that explicitly capture unmatched
argv. Action tests also check the typed missing-method error and canonical path.
A custom parser's valid input or a provider/guard/initializer's external resources
cannot be invented safely: affected execution cases call `t.Skip` with a reason.
Required custom values can also prevent a generated missing-method case. These
cases need application fixtures; the example's interactive tests and supporting
executable invocations cover those dependencies. Default expressions and custom
parsers can still execute during construction or binding and should be pure.

Run the generated tests with `go test ./...` and
`GOTOOLCHAIN=go1.22.12 go test ./...`. No production test hooks or calls to the
real business actions are needed in separated tests. The ordinary test templates
retain their existing `CommandAction` convention, with explicit skips for inputs
and business dependencies that require an application fixture.

## Regeneration and adoption

When switching between ordinary and separated generation, or changing the
package name, use the established broad cleanup of generated output directories:

```sh
gosubc generate --clean --force --separate-dispatch
# Switch back to ordinary generation:
gosubc generate --clean --force --separate-dispatch=false
```

Validation and rendering finish before cleanup starts. Cleanup retains handwritten
files, and `--force` permits extra files in output directories. Treat generated
output directories as generator-owned: other generated code there can be removed
by cleanup. Keep handwritten extensions elsewhere where practical. An extension
of a moved package must be adapted by the application. Keep one pinned project
generation command and regenerate from source rather than editing generated
main or the forwarding adapter.

An interactive shell can remove its management-command switch, management flag
parser, argument-count checks and handwritten help text. It still owns shell
syntax, ordinary builtins, terminal/TTY state, signals, process execution,
explicit external-command escapes, and special raw `-c` or service startup
boundaries. Structured operations should continue to call management functions
directly. This example proves the upstream integration surface; it does not
migrate A4SH itself.
