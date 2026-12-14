---
title: "Template discovery and overlays"
weight: 14
---

**Since version:** unreleased for `template list`, `template extract`,
`--template-dir`, inspection, strict validation, and origin diagnostics.
The `template layout`, `template export`, and `--replace-template` commands
are supported by v0.0.36.

Use a module with annotated commands and a [registered gosubc tool](../../introduction/installation/).
List the logical paths, then extract a copy of the built-in templates.

```sh
go tool gosubc template list
go tool gosubc template extract --out-dir exported
```

The list prints one sorted logical path per line, such as
`templates/cmd/templates/usage.txt.gotmpl`. Extract writes the same
file under `exported/cmd/templates/usage.txt.gotmpl`. The existing
`template layout` shows the human-readable tree. The existing
`template export --output exported` extracts the same files.
Export also supports `--as-txtar`. Both commands copy the template catalogue,
which keeps the archive reusable as an overlay. Both extraction commands refuse to
replace existing files unless you explicitly pass `--force`.

## Override one template

Copy the usage template into a sparse directory and add a line to it.

```sh
mkdir -p my-templates/cmd/templates
cp exported/cmd/templates/usage.txt.gotmpl my-templates/cmd/templates/
printf '\nLocal help footer.\n' >> my-templates/cmd/templates/usage.txt.gotmpl
go tool gosubc generate --template-dir my-templates
```

For the [basic example](../../usage/getting-started/) run
`go run ./cmd/basic1 --help`. Its help now includes `Local help footer.`.
The generator reports the import on standard error.

```text
Overwritten: templates/cmd/templates/usage.txt.gotmpl (layer 1, my-templates/cmd/templates/usage.txt.gotmpl (--template-dir))
```

The older forms still work. Each flag supplies one layer.

```sh
go tool gosubc generate --replace-template usage=my-templates/cmd/templates/usage.txt.gotmpl
go tool gosubc generate --replace-template my-templates
go tool gosubc template export --as-txtar --output templates.txtar
go tool gosubc generate --replace-template templates.txtar --template-dir my-templates
```

Generate again without the overlay settings to restore the built-ins:
`go tool gosubc generate`.

## Layer order and validation

The embedded templates are the lowest priority. The `replace-templates`
entries from project configuration are applied next, in file order.
`--replace-template` and `--template-dir` layers then follow in their
exact command-line order. Later layers take precedence for the same
logical path. Relative overlay paths resolve from the source root
selected by `--dir`.

Directory files are discovered recursively. A directory typically has
folders such as `cmd`, `common` and `man`, just as an extracted template
directory does. An archive or one-file override can also use paths starting
with `templates/`. Paths must be relative and use forward slashes.
An overlay may add any valid `.gotmpl` helper. Use a distinct name in
`{{ define "myProject/helpFooter" }}` and call it from another template with
`{{ template "myProject/helpFooter" . }}`.

Standard error reports added templates, built-in replacements and explicit
layers shadowing each other. A duplicate logical path in one layer, an
invalid path, an unreadable file, or a malformed template fails validation.
Generation parses and renders the templates before replacing owned output.

```sh
go tool gosubc generate --inspect-templates --template-dir my-templates
go tool gosubc generate --inspect-templates --strict-templates --template-dir my-templates
```

Inspection parses the templates and writes no generated files. It prints
tab-separated logical path, layer number, and quoted origin on standard
output, sorted by logical path. Layer zero is embedded. Normal import
diagnostics still go to standard error. Use `--strict-templates` when
explicit layers should be disjoint. Replacing a built-in is allowed in
that mode.
