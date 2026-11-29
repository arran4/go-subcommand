# Release notes

## Unreleased

- **Breaking:** Annotated CLI actions must return no result or a single `error`
  (including named error results). Ordinary and separated generation now reject
  non-error and multiple results instead of accepting ignored values. Write
  output in the action body; explicit process statuses continue to use
  `cmd.ErrExitCode` returned through `error`.
- Providers, `Requires` functions, initializers, custom parsers and ordinary
  application functions retain their existing result contracts.
- Generated structural test receivers returning `error` now directly return
  `nil`; the structural example preserves named-type, import, parser and lifecycle
  coverage using valid action signatures.

See the [action result guide](https://arran4.github.io/go-subcommand/docs/usage/defining-commands/#action-results)
for complete source, generation commands and migration guidance. This change is
unreleased; v0.0.34 predates the complete action-result restriction.
