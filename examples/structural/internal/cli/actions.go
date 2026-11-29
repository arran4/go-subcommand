package cli

import (
	"fmt"
	"os"

	"example.com/structural/internal/interactive"
)

// List is a subcommand `application session list` -- List sessions.
// Aliases: ls
// Flags:
//
//	all: --all List all sessions.
func List(all bool) error {
	_, err := fmt.Printf("standalone:list all=%t\n", all)
	return err
}

// Switch is a subcommand `application session switch` -- Switch session.
// Flags:
//
//	name: @1 Session name.
func Switch(name string) error {
	_, err := fmt.Printf("standalone:switch %s\n", name)
	return err
}

// History is a subcommand `application history screen` -- Show screen history.
func History() {
	fmt.Println("standalone:history")
}

// Shell is a subcommand `application shell` -- Demonstrate embedded execution.
func Shell() error {
	return interactive.Demo(os.Stdout)
}
