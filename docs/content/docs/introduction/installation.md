---
title: "Installation"
weight: 2
---

# Installation

Register gosubc as a tool in a module that can use the generator's Go version.

```sh
go get -tool github.com/arran4/go-subcommand/cmd/gosubc@latest
go tool gosubc version
```

`@latest` is an explicit upgrade choice. Go records the selected version in
`go.mod`. Commit the tool registration and its checksums to share the pin.
To select a specific release, use its tag.

```sh
go get -tool github.com/arran4/go-subcommand/cmd/gosubc@v0.0.36
```

Go introduced tool directives in 1.24. The current generator requires Go 1.26
or newer. Tool and application dependencies share version selection when they
use the same module. Use an [isolated tooling module](../../reference/compatibility/#keep-an-older-application-compiler)
when adding the tool would raise your application's Go requirement or change
its dependencies.

## Other ways to run the generator

With a modern compiler, run a published version directly from the application
module. This keeps the tool out of the application's `go.mod`.

```sh
go run github.com/arran4/go-subcommand/cmd/gosubc@v0.0.36 generate --emit-go-generate=false
```

You can also install a pinned executable or use an executable from the [release assets](https://github.com/arran4/go-subcommand/releases/tag/v0.0.36).

```sh
go install github.com/arran4/go-subcommand/cmd/gosubc@v0.0.36
gosubc version
gosubc generate --emit-go-generate=false
```

Put your Go binary directory on `PATH`. Go installs into `GOBIN` when set,
otherwise into the `bin` directory under the first `GOPATH` entry.

Contributors regenerating gosubc itself can run the generator directly from the
go-subcommand checkout.

```sh
go run ./cmd/gosubc generate --clean --project-provenance=false --timestamp=false --prov-version '(devel)'
```

Continue with [Getting started](../../usage/getting-started/).
