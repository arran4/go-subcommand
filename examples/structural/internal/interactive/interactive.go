package interactive

import (
	"fmt"
	"io"

	"example.com/structural/cmd/application/dispatch"
)

// Receiver implements only the commands that can run inside the shell.
type Receiver struct {
	Session string
	Out     io.Writer
}

func (r *Receiver) SessionList(all bool) error {
	_, err := fmt.Fprintf(r.Out, "embedded:list session=%s all=%t\n", r.Session, all)
	return err
}

func (r *Receiver) SessionSwitch(name string) error {
	r.Session = name
	return nil
}

func Execute(receiver any, streams dispatch.CommandIO, args []string) error {
	// Keep application state in the receiver, but create a fresh root per invocation.
	root, err := dispatch.NewRootWithOptions("application", "dev", "none", "unknown", dispatch.RootOptions{
		Dispatcher: receiver,
		IO:         streams,
	})
	if err != nil {
		return err
	}
	return root.Execute(args)
}

func Demo(out io.Writer) error {
	receiver := &Receiver{Session: "initial", Out: out}
	streams := dispatch.CommandIO{Stdout: out, Stderr: out}
	for _, args := range [][]string{
		{"session", "list", "--all"},
		{"session", "switch", "work"},
		{"session", "ls"},
	} {
		if err := Execute(receiver, streams, args); err != nil {
			return err
		}
	}

	// HistoryScreen is deliberately not implemented by Receiver.
	err := Execute(receiver, streams, []string{"history", "screen"})
	if missing, ok := err.(*dispatch.ErrDispatcherMethodNotImplemented); ok {
		// A real shell could launch the original argv externally here.
		_, err := fmt.Fprintf(out, "external decision: %s (%s)\n", missing.Command, missing.Method)
		return err
	}
	return err
}
