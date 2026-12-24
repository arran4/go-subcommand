---
title: "Flags & Parameters"
weight: 3
---

# Flags and parameters

Annotated action parameters map to CLI flags by default. Prefer an indented `Flags:` block; inline parameter comments and preceding parameter comments are also supported, in that priority order.

## Defaults in parameter comments

**Since version:** v0.0.36 for the parameter comment association fix.

A trailing comment supplies metadata to the parameter declaration it follows.
A standalone comment immediately above a declaration supplies its preceding
metadata. A `Flags:` entry for that parameter takes precedence.

Save this as `mainflags.go` in a fresh Go module.

```go
package mainflags

import "fmt"

// Show is a subcommand `settings` -- Show the selected settings.
func Show(
	label string, // --label (default: "light") Display label.
	path string,  // --path Settings path.
) {
	fmt.Printf("label=%q path=%q\n", label, path)
}
```

In a module with gosubc v0.0.36 registered, generate and run the CLI.

```sh
go tool gosubc generate --emit-go-generate=false
go run ./cmd/settings
go run ./cmd/settings --help
```

The action prints `label="light" path=""`. Help shows a default for
`--label` and leaves the default column empty for `--path`.

## Positional arguments

Fixed-arity actions reject surplus positional arguments before acquiring
providers or calling the action. To intentionally accept and discard surplus
arguments for one action, declare a blank variadic parameter:

```go
// Greet is a subcommand `app greet`.
// Flags:
//
//     name: @1 Name
func Greet(name string, _ ...string) { fmt.Println(name) }
```

The required name still has to be supplied. The blank variadic is not a flag
or a value exposed to the action; use a named variadic when the action needs
the remaining words. A blank `...any` is also valid, while a named `...any`
retains its mixed-tail behavior. Explicit variadic bounds and unmatched
captures are unchanged. `--` ends flag parsing, not argument validation.

## Copyable example

Save the following as `complex.go` in a fresh Go module. This is the action source from [examples/complex](https://github.com/arran4/go-subcommand/tree/v0.0.33/examples/complex), excluding its generation directive.

```go
package complex

import (
	"fmt"
	"time"
)

// TopLevel is a subcommand `complex toplevel` -- A top level command
//
// This command demonstrates a top level command with a string argument.
// It prints the name provided.
//
// Flags:
//
//	name: --name -n (default: "world") The name to greet
func TopLevel(name string) {
	fmt.Printf("TopLevel command executed with name: %s\n", name)
}

// Nested is a subcommand `complex toplevel nested` -- A nested command
//
// This command demonstrates a nested command under 'toplevel'.
// It takes an integer and a boolean.
//
// Flags:
//
//	count: --count -c (default: 1) Number of times to repeat
//	verbose: --verbose -v (default: false) Enable verbose output
func Nested(count int, verbose bool) {
	fmt.Printf("Nested command executed with count: %d, verbose: %v\n", count, verbose)
}

// Another is a subcommand `complex another` -- Another top level command
//
// This command demonstrates using a duration parameter.
//
// Flags:
//
//	wait: --wait -w (default: 1s) How long to wait
func Another(wait time.Duration) {
	fmt.Printf("Another command executed, waiting for %s\n", wait)
}
```

```sh
go run github.com/arran4/go-subcommand/cmd/gosubc@v0.0.34 generate --emit-go-generate=false
go run ./cmd/complex toplevel -n test
go run ./cmd/complex toplevel nested -c 3 -v
go run ./cmd/complex another --wait=2s
```

The first invocation prints `TopLevel command executed with name: test`. The nested action accepts an integer and boolean; the last accepts a Go duration.

## Parameter declarations

| Form | Meaning | Availability |
| --- | --- | --- |
| `name: --name -n (default: "world") Name` | Named flag, alias, default and description | v0.0.33 |
| `src: @1 Source` | First positional | v0.0.33 |
| `src: @1 (optional) Source` | Explicitly omittable positional | Root support since version: v0.0.33 |
| `args: ... Remaining arguments` with `args ...string` | Variadic positional tail | v0.0.33 |
| `count: --count (required)` | Require explicit flag | v0.0.33 |
| `verbose: (from parent)` | Explicit inheritance | v0.0.33 |
| `seen: (flag presence)` on `map[string]bool` | Explicit flag presence | v0.0.32 |
| `raw: --raw (optional value)` | Optional flag value (GNU only) | Since version: v0.0.32 |
| `value: (generator: BuildValue)` | Local provider dependency | Provider DI since version: v0.0.32 |
| `config: (root context)` | Constructor-injected parameter | Since version: v0.0.32 |
| `args: (unmatched)` on `[]string` | Raw unmatched collector (plus-minus only) | Since version: v0.0.33 |

Use `(default: ...)` for explicit defaults. Do not assume a variadic declaration enforces a minimum count; validate application-specific limits in the action unless a documented generator contract applies.

Common types include strings, booleans, integers, floats, durations, pointers, repeated slices, and typed I/O interfaces. For `io.Reader` and `io.Writer`, only `-` borrows the corresponding invocation stream; other values are filenames. See [I/O examples](../examples/#file-and-stream-arguments). GNU is the default CLI parser; [plus/minus](../../advanced/plus-minus-parser/) and Go-flag have distinct token rules.

Generated flag help retains Go type notation (for example, `*string`). An explicit nil pointer, slice or map default is displayed as `(default: <unset>)`, distinct from an explicitly empty string `(default: "")`. This is display only; argument binding and optional-value behavior are unchanged. **Since version:** unreleased.

A final `...any` tail can also bind [mixed typed arguments](../mixed-arguments/).

See [feature versions](../feature-versions/) and the [full syntax reference](https://github.com/arran4/go-subcommand/blob/main/README.md#comment-syntax-guide).


### Legacy boolean values (Go flag backend)

**Since version:** unreleased.

For an application migrating from a parser that accepts a boolean value as the
next word, add `(legacy bool values)` to the corresponding named flag:

```go
// Run is a subcommand `app run`.
// CLI-Parser: go-flag
// Flags:
//
//     enabled: (legacy bool values) --enabled Enable the operation
func Run(enabled *bool) {
    if enabled != nil { fmt.Println(*enabled) }
}
```

`app run --enabled no` prints `false`; `app run -enabled=ON` prints
`true`; a missing flag leaves `enabled` nil. Bare flags set true.
The recognized values are true, t, 1, yes, on, false, f, 0, no and off,
case-insensitively, ignoring surrounding whitespace. A following recognized command name or alias takes
precedence, while any unrecognized word and `--` retain their usual routing
or positional meaning. Use `=` if the literal also names a command.
Repeated bool slices retain occurrences in order.

This annotation is only for named built-in bool, *bool, []bool and []*bool
flags with the Go flag backend; it is not a replacement for custom conversion
or the existing optional-value syntax. All unannotated flags remain unchanged.
