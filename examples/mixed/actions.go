// Package mixed demonstrates typed flags interleaved with positional arguments.
package mixed

import (
	"fmt"

	"example.com/mixed/cmd"
)

// Regenerate with gosubc from the containing checkout.
//go:generate sh -c "cd ../.. && go run ./cmd/gosubc generate --clean --dir examples/mixed --cli-parser gnu --project-provenance=false --timestamp=false --emit-go-generate=false --regenerate-command 'go generate .'"

// Tag distinguishes a label from a positional string in the mixed tail.
type Tag string

// Run is a subcommand `mixed run` -- Print arguments in order.
//
// Flags:
//
//	input: @1 Input file name.
//	profile: --profile (default: "local") Profile name.
//	tag: (as: Tag; default: "plain") -t --tag Label.
//	limit: (as: int) --limit Numeric limit.
//	opts: ... (unmatched) Remaining arguments.
func Run(input, profile string, opts ...any) {
	fmt.Printf("input %q\nprofile %q\n", input, profile)
	for _, value := range opts {
		switch item := value.(type) {
		case Tag:
			fmt.Printf("tag %q\n", item)
		case int:
			fmt.Printf("limit %d\n", item)
		case cmd.Unmatched:
			fmt.Printf("foreign %q\n", item)
		case string:
			fmt.Printf("word %q\n", item)
		}
	}
}

// Collect is a subcommand `mixed collect` -- Collect unclaimed tokens.
//
// Flags:
//
//	input: @1 Input file name.
//	foreign: Unclaimed tokens.
func Collect(input string, foreign []cmd.Unmatched) {
	fmt.Printf("input %q, foreign %q\n", input, foreign)
}
