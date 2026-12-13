package defaultexpr

import (
	"fmt"
	"math"
	"runtime"
)

//go:generate go -C ../.. run ./cmd/gosubc generate --dir examples/defaultexpr --clean --project-provenance=false --timestamp=false --prov-version "(devel)"

var (
	_ = math.MaxInt32
	_ = runtime.NumCPU
)


// Root is a subcommand `app`
//
// Flags:
//
//	cores: (default: runtime.NumCPU()) Number of cores
//	limit: (default: math.MaxInt32) Max limit
func Root(cores int, limit int) {
	fmt.Printf("cores: %d, limit: %d\n", cores, limit)
}


