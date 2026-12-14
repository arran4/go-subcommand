# Agent Instructions

## Documentation contract

* Keep README and relevant Hugo user-facing pages under `docs/content/docs/` updated for every user-visible feature. Include **Since version:** for introduced or changed capabilities, verified against release tags; mark unreleased until a tag actually exists. Do not guess historical first versions (use `supported by vX` when only availability is known).
* Provide full copyable annotated Go/config examples, generation and invocation commands and expected output. If code is omitted, use an unmistakable standalone `...` and link the complete tested source. Avoid empty stubs that imply behavior they do not implement. Document standalone `examples/` modules on the Hugo site and prefer examples derived from real tests/fixtures.
* Distinguish released functionality from proposals and generator toolchain requirements from the generated application's Go requirements. Verify documentation builds and examples where practical.

Public user guides should link to user-facing articles, release tags and ordinary examples rather than raw test archives or routine merged issues/PRs. Keep engineering history in the tracker. Ask the maintainer for design rationale before attributing motivations. Maintain the compatibility matrix and update released version labels.

## Code Generation & Testing
* **Keep README.md and txtar tests up to date:** When adding new features, ensure that the `README.md` documentation and `txtar` tests (in `templates/testdata`) are updated to reflect the changes. This helps maintain a comprehensive regression suite and up-to-date documentation.
* **Embed Large Test Data:** When writing unit tests (e.g., in `issues_test.go` or new test files) that require significant source code strings, put the source code in a file within the `testdata/` directory and use `//go:embed` to load it. This avoids large, messy string literals in test files and potential file system issues.
* **Avoid Disk I/O in Tests:** Use `testing/fstest.MapFS` and in-memory writers (like `CollectingFileWriter`) for tests instead of reading/writing actual files to the disk. This ensures tests are hermetic and faster. If you need to test file system interactions, mock the file system interface.
* **Test Filename Matching:** Test files must match the source filename without adding any suffixes (e.g., tests for `foo.go` should be in `foo_test.go`, not `foo_extra_test.go` or `foo_tree_test.go`). This ensures clear organization and predictability.

## Tooling Generation (Bootstrapping)

The `gosubc` command line tool (`cmd/gosubc`) is self-hosting: it uses the library features to generate its own command structure.

*   **Regenerating `gosubc`:**
    The code in `cmd/gosubc` is generated. To update it and clear existing generated files safely (version-safe), run:
    ```bash
    go run ./cmd/gosubc generate --clean
    ```
    This command runs the *current* CLI code to parse the *current* project sources, clean version-marked generated files, and regenerate the `cmd/gosubc/*.go` files.

*   **Generating Examples:**
    Examples include a `//go:generate` directive. Run generation directly inside each isolated example directory:
    ```bash
    (cd examples/complex && go generate ./...)
    (cd examples/returns && go generate ./...)
    (cd examples/defaultexpr && go generate ./...)
    ```
    *Note: `examples/basic1` may not include this directive and might be maintained manually.*

## Verification

To ensure the integrity of the codebase and generated artifacts, follow these verification steps:

1.  **Run Tests:** Execute the standard Go test suite to verify all packages, including templates and generated code.
    ```bash
    go test ./...
    ```

2.  **Run Linting:** Use `golangci-lint` to check for code style and potential issues. Ensure configuration in `.golangci.yml` excludes `examples` and `testdata` if necessary.
    ```bash
    golangci-lint run
    ```

3.  **Verify Examples:**
    The examples are standalone modules. Verify them by running tests directly inside each isolated directory:
    ```bash
    (cd examples/basic1 && go test ./...)
    (cd examples/complex && go test ./...)
    (cd examples/returns && go test ./...)
    (cd examples/defaultexpr && go test ./...)
    ```

4.  **Regenerate Tooling (Optional):**
    If explicit regeneration verification is needed, refer to the **Tooling Generation** section above.
* `go-subcommand` should never be a dependency of generated code.

## Troubleshooting

*   **golangci-lint Issues:**
    *   If you encounter issues with `golangci-lint` in CI or locally, focus first on the configuration file (`.golangci.yml`) and then on the Go version.
    *   **DO NOT** change the `golangci-lint` version or the `golangci-lint-action` version in workflows, even if they appear to be failing. Downgrading or pinning versions is generally discouraged unless directed otherwise.
    *   Ensure the `.golangci.yml` configuration (if present) is compatible with the version of the linter being used.

* **Parameter Configuration Structures:** Parameter parsing now uses structured fields: `model.ParserConfig` and `model.GeneratorConfig`, which include `Type` constants and a nested pointer `Func` to a `FuncRef` representing `ImportPath`, `PackagePath`, `CommandPackageName`, and `FunctionName`. This replaces the previous string-only implementation. Templates must use `{{if .Parser.Func}}{{if .Parser.Func.FunctionName}}` instead of string lookups.
* **Testing Extensibility:** Txtar (.txtar) integration tests should be updated to strictly adhere to the expected input layout (`input/`) and expected output layout (`expected/`) to fit within the `e2e_test.go` framework. Ensure new features are tested thoroughly via this integration.
* **Template Updates:** When modifying templates (such as `cmd.go.gotmpl`, `root.go.gotmpl`, or `common.gotmpl`), use proper nested struct field dereferencing as noted above. Ensure `gotmpl` spaces don't emit trailing whitespace where `usage.txt.gotmpl` verifies it.
* **Raw Go Formatting:** Run `go test . -run '^TestGeneratedGo(Raw|TXTAR)Formatting$'` after changing Go templates. Review each changed scenario and artifact before updating the raw formatting baseline with `GOSUBC_UPDATE_FORMAT_BASELINE=1 go test . -run '^TestGeneratedGoRawFormatting$'`. Keep final Go formatting enabled during normal generation.
* **Keep Documentation Complete:** Always ensure that documentation is complete and up to date, including the `README.md`, man pages, and any other relevant documentation.
