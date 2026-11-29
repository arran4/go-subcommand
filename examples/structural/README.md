# Structural dispatch example

**Since version:** unreleased. Generate with this checkout; published v0.0.34 does not implement this mode.

From this directory in the go-subcommand checkout:

```sh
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

Selected output:

```text
standalone:list all=true
standalone:switch work
embedded:list session=initial all=true calls=1
embedded:list session=work all=false calls=2
external decision: application history screen (HistoryScreen)
```

`internal/cli` holds annotated standalone actions and invokes `internal/interactive`.
The interactive package imports the generated `cmd/application/dispatch`,
creates a fresh root per invocation and supplies a partial receiver containing
its session. `SessionList` and `SessionSwitch` reuse generated argv parsing;
`HistoryScreen` is intentionally absent. The example reports an external
execution decision without launching another process.

The reusable package imports `internal/management` for exact shared types,
custom parsers and providers. It does not import `internal/cli`. Generated main
imports both CLI actions and dispatch, and owns the default forwarding adapter.
The generated module has no dependency on go-subcommand. Its Go 1.22 directive
is the application's compiler requirement; running the generator requires Go
1.26.0 or newer.

The interactive tests cover help, aliases, typed missing methods, invalid argv,
provider/guard failure and order, cleanup, fresh roots, constructor context,
borrowed input/output, variadics, multiple results and exact anonymous return
types. Use the [integration guide](https://arran4.github.io/go-subcommand/docs/advanced/structural-dispatch/)
for receiver nil semantics, safe fallback and package organization.
