---
title: "Entry-point rendering and status"
weight: 13
---

**Since version:** unreleased.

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
