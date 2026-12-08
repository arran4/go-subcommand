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

## Generate and run the example

The [structural example](https://github.com/arran4/go-subcommand/tree/main/examples/structural)
is a standalone module with annotated [CLI actions](https://github.com/arran4/go-subcommand/blob/main/examples/structural/internal/cli/actions.go),
and an [interactive consumer](https://github.com/arran4/go-subcommand/blob/main/examples/structural/internal/interactive/interactive.go).
The generated command files and tests are created locally, not checked in.
Until a release includes this feature, use the implementation checkout:

```sh
cd examples/structural
go generate .
go test ./...
go run ./cmd/application session list --all
go run ./cmd/application session switch work
go run ./cmd/application session list --help
go run ./cmd/application shell
```

The first two commands print:

```text
standalone:list all=true
standalone:switch work
```

The help command prints generated usage. The last invocation starts the
example's interactive action and prints:

```text
embedded:list session=initial all=true
embedded:list session=work all=false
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

This is the session subset of the generated example. `go build ./cmd/application` and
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
main -> cli -> interactive -> dispatch
main -> dispatch
dispatch -> generated templates and shared errors
```

In a larger application, the dispatcher also imports shared types, parsers,
providers and guards when needed.
It does not import CLI implementations just to call their actions. Main's
complete `defaultDispatcher` adapter makes those calls. Types must retain their
actual Go identity: a named `management.Name` stays that type. Put shared
infrastructure in an importable package that keeps this graph acyclic. A type
alias in `cli` can still introduce `cli -> interactive -> dispatch -> cli`;
ordinary Go compiler diagnostics report consumer-created import cycles.

## Supply an application-owned partial receiver

The [complete receiver](https://github.com/arran4/go-subcommand/blob/main/examples/structural/internal/interactive/interactive.go) stores the current session and output writer:

```go
// Receiver implements only the commands that can run inside the shell.
type Receiver struct {
	Session string
	Out     io.Writer
}

func (r *Receiver) SessionList(all bool) error {
	_, err := fmt.Fprintf(r.Out, "embedded:list session=%s all=%t\n", r.Session, all)
	return err
}

func (r *Receiver) SessionSwitch(name string) error {
	r.Session = name
	return nil
}

func Execute(receiver any, streams dispatch.CommandIO, args []string) error {
	// Keep application state in the receiver, but create a fresh root per invocation.
	root, err := dispatch.NewRootWithOptions("application", "dev", "none", "unknown", dispatch.RootOptions{
		Dispatcher: receiver,
		IO:         streams,
	})
	if err != nil {
		return err
	}
	return root.Execute(args)
}
```

The receiver implements `SessionList(bool) error` and `SessionSwitch(string) error`,
but not `HistoryScreen`. Its state persists across fresh roots. A shell can
check `*dispatch.ErrDispatcherMethodNotImplemented` directly and decide whether
to execute the original argv externally, as the example does (without actually
spawning a process).

For an application with constructor-bound context, separated mode exports the
constructor-option fields in `RootOptions` (for example, `context` becomes
`Context`). Supply both the receiver and any required context through
`NewRootWithOptions`.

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
providers, guards, initializers and the action. Argument validation, including
typed flag value conversion, runs before the method check. Unknown commands and
malformed argv remain usage errors. Providers retain their own failures, and
accepted actions keep ordinary error wrapping. Parser backends retain their
existing grammars, including Go-flag's behavior for unused trailing root arguments.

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

An action package can also contain a custom parser, provider, initializer,
default expression or named type, provided importing that package does not
create a cycle. For example:

```go
package operations

import (
	"fmt"
	"strings"
)

func ParseName(value string) (string, error) {
	return strings.TrimSpace(value), nil
}

// Run is a subcommand `support`.
// Flags:
//
//	name: (parser: ParseName) --name Name to display.
func Run(name string) error {
	_, err := fmt.Println(name)
	return err
}
```

The generated dispatcher imports `operations` for the parser; generated main
calls the action. If the action package also imports the dispatcher, move the
shared parser into an appropriate independent package. Go's normal import
rules apply.

## Generated tests

Both modes emit one test file per root and subcommand. Separated tests supply
private test-only receivers with exact action signatures. Error-returning methods
use `return nil`.
Each invocation constructs a fresh root, checks that the selected method ran,
and compares captured arguments with the parsed fields and known input values.

Help and unknown-flag checks remain independent of action implementations;
unknown-flag checks are omitted for commands that explicitly capture unmatched
argv. Action tests also check the typed missing-method error and canonical path.
A custom parser's valid input or a provider/guard/initializer's external resources
cannot be invented safely: affected execution cases call `t.Skip` with a reason.
Required custom values can also prevent a generated missing-method case. These
cases need application-specific tests. Default expressions and custom
parsers can still execute during construction or binding and should be pure.

Run the generated tests with `go test ./...` after generation. No production test hooks or calls to the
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
