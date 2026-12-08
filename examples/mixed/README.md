# Mixed typed arguments

**Since version:** Unreleased.

[`actions.go`](actions.go) defines two GNU-style commands. `Run` binds a fixed
input positional and `--profile` alongside an ordered `...any` tail.
`Collect` uses `[]cmd.Unmatched` to receive unclaimed tokens after its fixed
input positional. `input.txt` is just an argument in these examples.

Run the mixed-tail invocation from this directory.

```sh
go run ./cmd/mixed run input.txt a --tag=red --limit=2 b --profile=ci -t blue --foreign=x -- --tag=literal
```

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

```sh
go run ./cmd/mixed run input.txt a
go run ./cmd/mixed collect input.txt --foreign=x extra
```

The first command prints the fixed and mixed defaults.

```text
input "input.txt"
profile "local"
tag "plain"
word "a"
```

The second command prints the unclaimed tokens in order.

```text
input "input.txt", foreign ["--foreign=x" "extra"]
```

The [`cmd/`](cmd/) tree is checked in. The flag conversions and variadic call
are in [`cmd/mixed/run.go`](cmd/mixed/run.go). The subprocess tests in
[`actions_test.go`](actions_test.go) build the CLI with the same Go compiler that
runs the tests and check exit status, stdout and stderr.

```sh
go test -count=1 ./...
go vet ./...
```

The generated application and tests require Go 1.22 or newer. The application
has no gosubc runtime dependency. To regenerate the GNU CLI and its generated
tests from this checkout, use Go 1.26 or newer.

```sh
go generate .
git diff --exit-code -- cmd/
```

See the [mixed typed arguments guide](https://arran4.github.io/go-subcommand/docs/usage/mixed-arguments/)
for the binding and ordering rules.
