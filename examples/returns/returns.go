package returns

import (
	"errors"
	"fmt"
)

//go:generate go -C ../.. run ./cmd/gosubc generate --dir examples/returns --clean --project-provenance=false --timestamp=false --prov-version "(devel)"

// SimpleError is a subcommand `returns simple`
// Returns a simple error if the flag is set.
// Flags:
//
//	fail: --fail -f (default: false) Make the command fail
func SimpleError(fail bool) error {
	if fail {
		return errors.New("simple error occurred")
	}
	fmt.Println("SimpleError success")
	return nil
}
