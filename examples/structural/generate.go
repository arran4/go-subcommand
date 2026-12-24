// Package structural demonstrates standalone and embedded structural dispatch.
package structural

// This example uses the generator from its containing checkout. The generated
// application module deliberately has no dependency on go-subcommand.
//go:generate go -C ../.. run ./cmd/gosubc generate --dir examples/structural --config examples/structural/gosubc.mdc --clean --regenerate-command "go generate ."
