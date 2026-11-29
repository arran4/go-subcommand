# Structural dispatch example

Generate the command tree, then run the standalone and embedded versions of the
same commands from this directory:

```sh
go generate .
go test ./...
go run ./cmd/application session list --all
go run ./cmd/application session switch work
go run ./cmd/application session list --help
go run ./cmd/application shell
```

The last command prints:

```text
embedded:list session=initial all=true
embedded:list session=work all=false
external decision: application history screen (HistoryScreen)
```

[CLI actions](internal/cli/actions.go) define the command grammar.
[The interactive receiver](internal/interactive/interactive.go) implements only
the session operations and retains its own session state across fresh roots.
It reports a missing history method as an external execution decision without
launching another process. Generated main still implements every command.

The `cmd/` directory is generated locally; its root and subcommand tests are
generated too. The example uses the generator from the containing checkout
(Go 1.26 or newer). After generation the application runs with Go 1.22 or newer
and has no gosubc runtime dependency.

See the [structural dispatch guide](https://arran4.github.io/go-subcommand/docs/advanced/structural-dispatch/)
for configuration, package boundaries, help, and error handling.
