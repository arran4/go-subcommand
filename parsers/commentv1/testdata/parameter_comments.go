package app

// Root is a subcommand `app` -- Root.
// Flags:
//
//	primary: --primary (default: "block") From the Flags block.
//	groupA: --first
//	groupB: --second
func Root(
	// --preceding (default: "leading") Standalone.
	preceding string,
	// (default: "preceding") Lower precedence.
	primary string, // --inline (default: "inline") From the signature.
	untagged string,
	/* (default: "group")
	   Shared default for this declaration. */
	groupA,
	groupB string,
	multiline,
	multilineB string, // (default: "multi") Group with a trailing annotation.
	after string,
) {
}

// Child is a subcommand `app child` -- Child.
func Child(
	first string /* --first (default: "one") */, second string,
	// --set-empty (default: "") Explicit empty.
	setEmpty string,
	clear bool, // --clear (default: false)
	count int, // --count (default: 0)
	last int,
) {
}
