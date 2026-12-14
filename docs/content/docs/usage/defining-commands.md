---
title: "Defining Commands"
weight: 2
---

# Defining commands

Declare a command by putting its path in a comment above an ordinary Go function. Root and child actions live in importable application packages, separate from generated executable code.

Save this complete file as `commands.go` in a fresh Go module:

```go
package commands

import "fmt"

// Root is a subcommand `app` -- Application entry point.
func Root() { fmt.Println("root") }

// Users is a command `app users` -- User commands.

// UserCreate is a subcommand `app users create` -- Create a user.
//
// Flags:
//
//	name: @1 User name.
func UserCreate(name string) { fmt.Println("create", name) }

// UserDelete is a subcommand `app users delete` -- Delete a user.
//
// Flags:
//
//	name: @1 User name.
func UserDelete(name string) { fmt.Println("delete", name) }
```

```sh
go run github.com/arran4/go-subcommand/cmd/gosubc@v0.0.34 generate --emit-go-generate=false
go run ./cmd/app users create alice
go run ./cmd/app help users delete
```

The first invocation prints `create alice`. The blank line after the metadata-only Users comment is intentional. Intermediate commands can also be inferred from child paths.

**Since version:** v0.0.32 supports explicit functionless [command metadata](../../advanced/command-metadata/) and [no-command policy](../../advanced/no-command-policy/). Leaf help after positionals was corrected in v0.0.33.

Short descriptions follow the command path; later prose provides extended help. Built-in help, usage and version should not execute business actions. See the [examples catalogue](../examples/).

## Aliases and a default help route

**Since version:** supported by v0.0.36.

Save this as `commands.go` in a separate module. The metadata-only root sends
a bare invocation to the leaf's help. The leaf also has the alias `ls`.

```go
package commands

import "fmt"

// App is a command `inventory` -- Browse the inventory.
// Default route: help list

// List is a subcommand `inventory list` -- List inventory.
// Aliases: ls
func List() {
	fmt.Println("apples")
}
```

```sh
go mod init example.com/inventory
go get -tool github.com/arran4/go-subcommand/cmd/gosubc@v0.0.36
go tool gosubc generate --emit-go-generate=false
go run ./cmd/inventory ls
go run ./cmd/inventory
```

The alias prints `apples`. A bare invocation starts its help with
`Usage: inventory list` and leaves the list action uncalled. See
[command metadata](../../advanced/command-metadata/) for native configuration
and root-policy restrictions.

## Action results

**Since version:** v0.0.35.

An annotated CLI action must return no result or a single `error`. A named error
result, such as `(err error)`, is accepted. String, integer, named non-error,
interface, pointer, slice, anonymous and multiple results are rejected during
generation in both ordinary and separated modes.

For example, use this complete `commands.go` in a fresh module:

```go
package commands

import "fmt"

// Greet is a subcommand `app greet` -- Greet a person.
// Flags:
//
//	name: --name Person to greet.
func Greet(name string) (err error) {
    if name == "" {
        return fmt.Errorf("name must not be blank")
    }
    fmt.Println("Hello,", name)
    return nil
}

// Status is a subcommand `app status` -- Show readiness.
func Status() { fmt.Println("ready") }
```

Generate with the checkout's built binary, then invoke the application:

```sh
# From the implementation checkout:
go build -o /tmp/gosubc ./cmd/gosubc
# From a fresh directory containing commands.go:
go mod init example.com/action-results
go mod edit -go=1.22
/tmp/gosubc generate --emit-go-generate=false
go run ./cmd/app greet --name Ada
go run ./cmd/app status
```

```text
Hello, Ada
ready
```

To migrate a value-returning action, write output in the action body and return
an error when execution fails. Integer results are not exit statuses. Return a
[typed exit-code error](../../advanced/generated-errors/) through `error` when an
explicit process status is needed. `cmd.ErrExitCode` behavior is preserved.

This validation applies to annotated actions. Providers, `Requires` functions,
initializers, custom parsers, and ordinary application functions retain their
existing result contracts, including value/error tuples where supported. See the
[runnable structural example](../examples/) for named argument
types, parsers and providers in the same application.
