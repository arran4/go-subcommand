---
title: "Getting Started"
weight: 1
---

# Getting started

Use ordinary importable Go packages for application logic. The generator creates a separate executable package under `cmd/<app>`; do not put actions in `package main` if the generated executable must import them.

## Create a module

The following example uses the action from [examples/basic1](https://github.com/arran4/go-subcommand/tree/main/examples/basic1). Run it with Go 1.26 or newer.

```sh
mkdir basic1
cd basic1
go mod init example.com/basic1
go get -tool github.com/arran4/go-subcommand/cmd/gosubc@v0.0.36
cat > examplecmd1.go <<'GO'
package basic1

import "fmt"

// ExampleCmd1 is a subcommand `basic1 example1` -- Does nothing practical.
func ExampleCmd1() {
	fmt.Println("Caught me")
}
GO
```

## Generate and run

```sh
go tool gosubc generate --emit-go-generate=false
go run ./cmd/basic1 example1
```

Expected stdout:

```text
Caught me
```

```sh
go run ./cmd/basic1 --help
go run ./cmd/basic1 help example1
go build -o basic1 ./cmd/basic1
./basic1 example1
```

## Repeat generation

Save this as `generate.go` in the package with your action.

```go
package basic1

//go:generate go tool gosubc generate --emit-go-generate=false
```

Run `go generate .` from that package after editing the actions.

**Since version:** unreleased. The default leaves the generated executable
without a nested directive. With the new default the project-owned file can use
`//go:generate go tool gosubc generate`. Explicit `--emit-go-generate=false` is
supported by v0.0.32 and remains usable. Explicit `true` keeps the legacy
nested directive. Prefer the project-owned command to preserve your exact
options and tool pin.

### Keep generation options and paths

For this example, save the following as `gosubc.mdc` beside `go.mod`.

```text
format-version: 1
cli-parser: gnu
paths:
- .
emit-go-generate: false
```

To keep the directive in a separate package, create `generatecli/generate.go`.

```go
package generatecli

//go:generate go tool gosubc generate --dir .. --config ../gosubc.mdc --man-dir ../man --regenerate-command "go generate ./generatecli"
```

Keep one directive for each generation target. If you use `generatecli`,
remove the earlier directive from your project-owned `generate.go`. Run
`go generate ./generatecli` from the module root. Go runs the directive from
the directory containing the file, so `--config` and `--man-dir` reach sibling
locations with `..`. Source discovery paths in `--path` or `paths` are
relative to the source root selected by `--dir`. The command writes the
executable under `cmd/basic1` and its man pages under `man`. The CLI still
prints `Caught me` for `go run ./cmd/basic1 example1`.

`--regenerate-command` records the command in generated contributor guidance.
It can also describe a pinned executable, a versioned `go run`, or a directive
in a separate tooling module. See [project configuration](../../advanced/project-configuration/)
and [compiler compatibility](../../reference/compatibility/).

Next: [Defining commands](../defining-commands/), [Flags and parameters](../flags-parameters/), [Examples](../examples/).
