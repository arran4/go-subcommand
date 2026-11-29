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
borrowed input/output, variadics and exact named argument types. Annotated actions
return no result or one `error`; non-error and multiple results are rejected. Generated root and subcommand
tests use private structural receivers to verify parsed arguments and invocation;
execution cases requiring custom inputs or business dependencies explicitly skip. Use the [integration guide](https://arran4.github.io/go-subcommand/docs/advanced/structural-dispatch/)
for receiver nil semantics, safe fallback and package organization.


The same module also supplies `cmd/support`: its action package owns custom
parsers, providers, initializers, default expressions and named types without
importing the generated dispatcher. It deliberately uses colliding package names
(`errors` and `testing`) and a source alias (`alt`). Run:

```sh
GOTOOLCHAIN=go1.22.12 go run ./cmd/support --name Ada
GOTOOLCHAIN=go1.22.12 go run ./cmd/support nested work
GOTOOLCHAIN=go1.22.12 go run ./cmd/support named work
GOTOOLCHAIN=go1.22.12 go run ./cmd/support remote work
```

The first invocation prints:

```text
parse:Ada
initialize:local
provide:local
root:parsed:Ada:local-resource:local-default
```

The complete sources are [operations](internal/operations/operations.go) and
[supportvalues](internal/supportvalues/values.go). The integration guide includes
the remote invocation's output and generated-test limitations. `TestDispatchSupportingImports`
compiles and runs this source in ordinary and separated modes with all three
parser backends and Go 1.22.12. `TestStructuralDispatch` tests the full embedded
application, including generated tests and a custom dispatcher package name.

`Count` keeps its named `management.Count` argument. `Pair` keeps two distinct
named argument types from packages whose qualifiers must remain correct:

```sh
GOTOOLCHAIN=go1.22.12 go run ./cmd/application pair --value first --name second
```

```text
pair:first:second
```

The action writes this output itself and returns `nil`. Generated test receivers
returning `error` also simply return `nil`. Providers and custom parsers still
return their values and errors normally.
