---
title: "Compatibility"
weight: 2
---

# Go and release compatibility

| gosubc release | Minimum Go for the generator's module | Supported generated Go floor |
| --- | --- | --- |
| [v0.0.32](https://github.com/arran4/go-subcommand/releases/tag/v0.0.32) | 1.26.0 | 1.22 |
| [v0.0.33](https://github.com/arran4/go-subcommand/releases/tag/v0.0.33) | 1.26.0 | 1.22 |
| [v0.0.34](https://github.com/arran4/go-subcommand/releases/tag/v0.0.34) | 1.26.0 | 1.22 |
| [v0.0.35](https://github.com/arran4/go-subcommand/releases/tag/v0.0.35) | 1.26.0 | 1.22 (includes structural dispatch) |
| [v0.0.36](https://github.com/arran4/go-subcommand/releases/tag/v0.0.36) | 1.26.0 | 1.22 (includes mixed typed arguments) |

The generator column is the Go directive of each tagged module. Go 1.22 is the supported generated-code floor. Repository CI uses current stable Go to build the generator and regenerate all the standalone examples. It runs the examples' tests with stable Go and separately tests the mixed and structural applications with Go 1.22.12. An isolated module-tool fixture also generates and runs a go-flag application with Go 1.22.12.

## Keep an older application compiler

Use two Go installations. Run the generator with Go 1.26 or newer. Compile
and test its output separately with the Go version required by your
application. In a module with `go 1.22`, run this from the application root
using the modern installation.

```sh
go run github.com/arran4/go-subcommand/cmd/gosubc@v0.0.36 generate --emit-go-generate=false
```

For a recorded tool pin, create and commit a nested tooling module. The next
commands also start at the application root and use the modern Go installation.

```sh
mkdir tools
go -C tools mod init example.com/my-app/tools
GOWORK=off go -C tools get -tool github.com/arran4/go-subcommand/cmd/gosubc@v0.0.36
GOWORK=off go -C tools tool gosubc generate --dir .. --emit-go-generate=false
```

Any generation paths in the tooling command are interpreted from the tooling
directory, except source discovery paths, which are relative to `--dir`.
Go registers the tool and resolves its dependencies inside `tools/go.mod` and
`tools/go.sum`. Your application's module files keep their original Go version
and dependencies.

To verify the output floor, put a Go 1.22 installation first on `PATH` and
run these commands at the application root.

```sh
export GOWORK=off GOTOOLCHAIN=local
go version
go test ./...
```

For the oldest tested patch, `go version` starts with `go version go1.22.12`.
`GOTOOLCHAIN=local` disables automatic compiler upgrades and `GOWORK=off`
keeps the modules independent even if a parent directory has a workspace.
The generated CLI imports no gosubc packages. A tool entry in the same
`go.mod` can still raise the module's minimum Go version and alter dependency
selection during builds.

See [Feature versions](../../usage/feature-versions/) for the release that introduced particular features.
