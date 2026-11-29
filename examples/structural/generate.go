// Package structural demonstrates standalone and embedded structural dispatch.
package structural

// This example uses the generator from its containing checkout. The generated
// application module deliberately has no dependency on go-subcommand.
//go:generate sh -c "cd ../.. && go run ./cmd/gosubc generate --clean --dir examples/structural --config examples/structural/gosubc.mdc --regenerate-command 'go generate ./...'"
