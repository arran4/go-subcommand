# Agent instructions

## Documentation

Update README, relevant Hugo pages under `docs/content/docs/`, man pages and compatibility matrix for user-visible changes. Give **Since version:** verified against actual tags (unreleased until tagged; use "supported by vX" if first version unknown). Distinguish proposals, released functionality, and generator vs generated-program Go requirements. Link user-facing articles, tags and normal examples, not engineering history or raw test archives. Ask the maintainer before attributing design motives.

Provide copyable annotated Go/config, generation/invocation commands and expected output. Any omission must be standalone `...` with a link to complete tested source. Document standalone examples on Hugo; prefer examples grounded in real tests. Verify builds and examples.

## Generator contracts

- Generated code must not depend on go-subcommand. Regenerate the self-hosted CLI from current sources, not an unpinned release: `go run ./cmd/gosubc generate --clean --project-provenance=false --timestamp=false --prov-version '(devel)'`. Do not edit generated files under `cmd/` directly.
- Regenerate the standalone examples with `bash .github/scripts/examples.sh generate`; project-owned directives also work via `go generate .` in their own package. Run `bash .github/scripts/examples.sh test` on stable Go and `bash .github/scripts/examples.sh test examples/mixed examples/structural` with independent Go 1.22.12 on PATH.
- Update regression fixtures in `templates/testdata` for template/features; TXTAR integration layout is `input/` and `expected/`. Preserve typed `model.ParserConfig` and `model.GeneratorConfig` with nested `FuncRef` (ImportPath, PackagePath, CommandPackageName, FunctionName). Template dereferencing guards nullable fields (e.g. `{{if .Parser.Func}}{{if .Parser.Func.FunctionName}}`). Avoid trailing whitespace in generated usage output.

## Testing and tooling

Use `testing/fstest.MapFS` and `CollectingFileWriter` rather than disk I/O; use `//go:embed` for large test fixtures in `testdata/`. Match source filename exactly (`foo_test.go` for `foo.go`).

Run the Go suite and applicable lint checks. Diagnose lint failures through configuration and Go compatibility; do not change or downgrade golangci-lint or its action version without direction.
