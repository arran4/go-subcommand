---
title: "Entry-point rendering and status"
weight: 13
---

**Since version:** v0.0.39.

The generated executable owns version dispatch and the process boundary. To adapt
its output without replacing a generated template, declare any combination of
three root-only metadata directives. They refer to ordinary, exported,
non-generic functions in importable Go packages. The generator checks each
signature before writing files. They are not executable CLI actions, do not
register new providers or mutable callbacks, and work with ordinary and
separated generated dispatch.

Create a module `example.com/app` with this file in `commands/commands.go`:

```go
// App is a command `app` -- Manage jobs.
// No command: error
// Version formatter: FormatVersion
// Error formatter: FormatError
// Exit status: ExitStatus
package commands

import (
    "errors"
    "fmt"
    "example.com/app/cmd"
)

func FormatVersion(version, commit, date string) string {
    return fmt.Sprintf("App %s, commit %s, built at %s", version, commit, date)
}
func FormatError(err error) string { return fmt.Sprintln(err) }
func ExitStatus(err error) int {
    var usage *cmd.UsageError
    if errors.As(err, &usage) {
        if usage.Kind == cmd.UsageNoCommand { return 255 }
        return 2
    }
    return 3
}

// Run is a subcommand `app run`.
func Run() { fmt.Println("ran") }
```

Generate and build with the candidate generator:

```sh
gosubc generate --emit-go-generate=false
go build -ldflags='-X main.version=1.2.3 -X main.commit=abc -X main.date=today' -o app ./cmd/app
./app version
```

Output (no final newline):

```text
App 1.2.3, commit abc, built at today
```

`./app run` prints `ran` and succeeds, and a bare `./app` writes
`no command provided` to stderr and exits 255. The built-in version and help
paths do not acquire business providers. The version formatter's result goes
to the configured stdout, and error formatter output to configured stderr,
exactly as returned; add a newline yourself when desired. Only main calls
`os.Exit`.

Each directive is optional and has a fixed signature:

| Directive | Go function signature | When called |
| --- | --- | --- |
| `Version formatter` | `func(string, string, string) string` | Built-in version, supplying version, commit, date in that order |
| `Error formatter` | `func(error) string` | Non-nil error after the existing explicit exit-error unwrapping |
| `Exit status` | `func(error) int` | Non-nil error without an explicit exit override |

Explicit `cmd.ErrExitCode` takes precedence over the selector; a nil inner
cause still suppresses diagnostics, and successful invocations always exit 0.
Status selectors return 1–255; out-of-range results fall back to 1.
Unconfigured errors retain default rendering and status 1. Error categories are
typed (see [Generated errors](../generated-errors/)); this feature does not
change parser grammar or recover information not present in the error.

Native command metadata may use exact quoted import paths instead of Go
aliases. In the example, replace the package comment with this configuration:

~~~text
format-version: 1

# Commands

```command: app
Description: Manage jobs.
No command: error
Version formatter: "example.com/app/commands".FormatVersion
Error formatter: "example.com/app/commands".FormatError
Exit status: "example.com/app/commands".ExitStatus
```
~~~

The Go source functions remain unchanged. The built-in version command remains
reserved; do not declare a separate action named `app version`. Keep formatting
and classification in these small pure functions rather than replacing the
generated main.


## Pure root flag validation

**Since version:** unreleased.

An application can opt into a pure root-input validator before built-in help,
usage, version or an action is dispatched. Create a module `example.com/app`
and put this in `commands/commands.go`:

```go
// App is a command `app` -- Manage jobs.
// Validate flags: Validate
package commands

import (
    "fmt"
    "strings"
    "example.com/app/cmd"
)

func Validate(flags []cmd.FlagOccurrence) error {
    for _, f := range flags {
        if strings.TrimLeft(f.Flag, "-") == "name" &&
            (f.Value == "" || (f.Form == cmd.FlagSeparate && f.Value == "version")) {
            return &cmd.ErrExitCode{Code: 2, Err: fmt.Errorf("name needs a value")}
        }
    }
    return nil
}

// Root is a subcommand `app`.
//
// Flags:
//
//	name: --name
func Root(name string) { fmt.Println(name) }
```

Generate the ordinary Go-flag executable:

```sh
gosubc generate --cli-parser=go-flag --emit-go-generate=false
go build -o app ./cmd/app
./app --name=version version
./app --name version version
```

The first prints ordinary linked version information and exits 0. The second
reports `Error: name needs a value` and exits 2. The ordinary root action is
not called by either built-in.

The fixed validator signature is `func([]cmd.FlagOccurrence) error`. The
generator checks it before writing files. Each occurrence holds the supplied
`Flag` spelling, including dashes but not an attached value; its effective
parser-text `Value` (legacy boolean values are normalized when configured);
and `Form` (`cmd.FlagBare`, `cmd.FlagAttached`, or `cmd.FlagSeparate`).
Occurrences are in argument order, including duplicates and aliases. Omitted
flags and defaults are not occurrences; an explicit empty string is present.
Validation runs once after successful root flag parsing, before dispatch;
a parser failure already ends the invocation. This is root-scoped, not a
second scan of child flags or positional arguments. For explicit help flags,
validation covers only the successfully parsed prefix before the help flag.

Supply the same metadata in native command configuration with
`Validate flags: "example.com/app/commands".Validate`. This opt-in currently
supports ordinary Go-flag trees (with or without separated dispatch), not
mixed bindings or other root backends; unsupported configurations fail
generation. The function is for input checks only: do not acquire resources,
change external state, or log argument values, which may contain secrets.
Returned errors follow the existing error/status policy; no mutable callback
or go-subcommand runtime dependency is installed.
