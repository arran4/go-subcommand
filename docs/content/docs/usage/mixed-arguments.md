---
title: "Mixed typed arguments"
weight: 7
---

# Mixed typed arguments

**Since version:** Unreleased.

Use a final `opts ...any` parameter to receive named typed flags and positional
strings in the order the user supplied them. Keep fixed flags, fixed `@N`
positions and provider dependencies in the action's named Go parameters.

## Copyable example

In a fresh directory run `go mod init example.com/tool` and
`go mod edit -go=1.22`. Save this file as
`actions.go`. The first generation creates the leaf `example.com/tool/cmd`
package that defines `Unmatched`.

```go
package tool

import (
	"fmt"

	"example.com/tool/cmd"
)

type Tag string

// Run is a subcommand `tool run` -- Print arguments in order.
//
// Flags:
//
//	input: @1 Input file.
//	tag: (as: Tag; default: "plain") -t --tag Label.
//	opts: ... (unmatched) Remaining arguments.
func Run(input string, opts ...any) {
	fmt.Println("input", input)
	for _, value := range opts {
		switch item := value.(type) {
		case Tag:
			fmt.Println("tag", item)
		case cmd.Unmatched:
			fmt.Println("foreign", item)
		case string:
			fmt.Println("word", item)
		}
	}
}

// Collect is a subcommand `tool collect` -- Collect unclaimed tokens.
//
// Flags:
//
//	input: @1 Input file.
func Collect(input string, foreign []cmd.Unmatched) {
	fmt.Printf("input %s, foreign %q\n", input, foreign)
}
```

Use the unreleased `gosubc` binary built from the generator checkout.

```sh
gosubc generate --emit-go-generate=false
go run ./cmd/tool run input.txt a --tag=red --foreign=x b -- --literal
go run ./cmd/tool run input.txt a
go run ./cmd/tool collect input.txt --foreign=x extra
```

The first invocation prints these lines.

```text
input input.txt
word a
tag red
foreign --foreign=x
word b
word --literal
```

The second prints `input input.txt`, `tag plain` and `word a` on separate
lines. The third prints `input input.txt, foreign ["--foreign=x" "extra"]`.
Pass `--separate-dispatch` to generate reusable structural dispatch and the
same standalone executable.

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
