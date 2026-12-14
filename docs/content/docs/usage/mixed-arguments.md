---
title: "Mixed typed arguments"
weight: 7
---

# Mixed typed arguments

**Since version:** v0.0.36.

Use a final `opts ...any` parameter to receive named typed flags and positional
strings in the order the user supplied them. Keep fixed flags, fixed `@N`
positions and provider dependencies in the action's named Go parameters.

## Standalone example

The [mixed example](https://github.com/arran4/go-subcommand/tree/main/examples/mixed)
includes the complete action source below, the generated GNU CLI and tests that
build and execute it. From `examples/mixed/`, verify the example with Go 1.22 or
newer. To regenerate the checked-in `cmd/` tree with the containing checkout's
generator, run `go generate .` with Go 1.26 or newer.

```sh
go test -count=1 ./...
go run ./cmd/mixed run input.txt a --tag=red --limit=2 b --profile=ci -t blue --foreign=x -- --tag=literal
```

The second command prints each value in binding order.

```text
input "input.txt"
profile "ci"
word "a"
tag "red"
limit 2
word "b"
tag "blue"
foreign "--foreign=x"
word "--tag=literal"
```

`input` and `profile` bind to the fixed parameters. Both tags enter the mixed
tail as `Tag` values. The integer option, unmatched option and positional
strings enter the same tail. `--` makes the final token a literal string.

```sh
go run ./cmd/mixed run input.txt a
go run ./cmd/mixed collect input.txt --foreign=x extra
```

The first command prints the defaults for `--profile` and `--tag`.

```text
input "input.txt"
profile "local"
tag "plain"
word "a"
```

The collector prints the unclaimed tokens that follow the input positional.

```text
input "input.txt", foreign ["--foreign=x" "extra"]
```

### Copy the actions into a new module

Run `go mod init example.com/mixed` and `go mod edit -go=1.22` in a fresh directory.
Save the following as `actions.go`. Generation creates the leaf
`example.com/mixed/cmd` package that defines `Unmatched`.

```go
// Package mixed demonstrates typed flags interleaved with positional arguments.
package mixed

import (
	"fmt"

	"example.com/mixed/cmd"
)

// Tag distinguishes a label from a positional string in the mixed tail.
type Tag string

// Run is a subcommand `mixed run` -- Print arguments in order.
//
// Flags:
//
//	input: @1 Input file name.
//	profile: --profile (default: "local") Profile name.
//	tag: (as: Tag; default: "plain") -t --tag Label.
//	limit: (as: int) --limit Numeric limit.
//	opts: ... (unmatched) Remaining arguments.
func Run(input, profile string, opts ...any) {
	fmt.Printf("input %q\nprofile %q\n", input, profile)
	for _, value := range opts {
		switch item := value.(type) {
		case Tag:
			fmt.Printf("tag %q\n", item)
		case int:
			fmt.Printf("limit %d\n", item)
		case cmd.Unmatched:
			fmt.Printf("foreign %q\n", item)
		case string:
			fmt.Printf("word %q\n", item)
		}
	}
}

// Collect is a subcommand `mixed collect` -- Collect unclaimed tokens.
//
// Flags:
//
//	input: @1 Input file name.
//	foreign: Unclaimed tokens.
func Collect(input string, foreign []cmd.Unmatched) {
	fmt.Printf("input %q, foreign %q\n", input, foreign)
}
```

In the new module, register gosubc with Go 1.26 or newer.

```sh
go get -tool github.com/arran4/go-subcommand/cmd/gosubc@v0.0.36
```

From the new module, generate and run the CLI.

```sh
go tool gosubc generate --cli-parser gnu --emit-go-generate=false
go run ./cmd/mixed run input.txt a
```

The command prints the same four default-case lines shown above. Pass
`--separate-dispatch` to generate reusable structural dispatch and the same
standalone executable.

## Binding and ordering

- An `as:` declaration uses the value's Go type. A defined string type such
  as `type Tag string` is distinct from positional `string`. A type alias to
  string has the same identity as string. Use a supported scalar, a pointer
  to it or a type with an explicit `parser:`.
- Mixed commands scan options between words on GNU, Go-flag and plus-minus.
  Backend spellings and optional-value rules still apply. A valid subcommand
  at the routing boundary selects its own action. After a word or unmatched
  token commits the current action, later words stay with that action.
- Repeated typed flags appear in user order. When an explicitly defaulted
  flag is absent, its default appears once before the argv-derived entries.
  Defaults follow the source declaration order. Explicit empty, false and
  zero defaults count.
- A declared `(from parent)` binding shares the ancestor declaration. An
  ancestor flag used by a selected guard or provider is also applicable.
  An unambiguous applicable flag can appear after the selected subcommand.
  Use an owner-specific alias or supply the flag at its owner when aliases
  collide. Supplying an ancestor-only flag on an unrelated route is a usage
  error.
- A local provider can explicitly request the source name, for example
  `config: (generator: BuildConfig(tag))`. The action receives `config` as
  a normal parameter. A `Tag` provider argument accepts at most one supplied
  occurrence. A `[]Tag` or `...Tag` provider argument receives the aggregate
  in argv order through a single call. The same source can also bind a
  matching named Requires parameter. Provider values stay in the named
  action parameters.
- GNU and Go-flag retain their first-positional boundary for existing
  `...string` actions. The legacy plus-minus `[]string (unmatched)` collector
  retains its existing semantics.

## Unmatched arguments

With `opts: ... (unmatched)`, an unknown option is a single
`cmd.Unmatched` string. An attached assignment stays intact. A following
word is handled as a separate token. An effective `--` leaves subsequent
tokens as positional strings in the mixed tail. A malformed known option is
a usage error.

Choose `[]cmd.Unmatched` for actions that want a typed collector without a
mixed tail. Fixed positional slots and any declared `...string` tail claim
their words first. The typed collector receives the remaining original
tokens, including overflow words when there is no positional tail. Use one
unmatched destination per action.
