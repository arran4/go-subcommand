package interactive

import (
	"fmt"
	"io"

	"example.com/structural/cmd/application/dispatch"
	"example.com/structural/internal/management"
)

type Session struct {
	Name  management.Name
	Lists int
}
type Receiver struct {
	Session *Session
	Out     io.Writer
}

func (r *Receiver) SessionList(all bool) error {
	r.Session.Lists++
	_, err := fmt.Fprintf(r.Out, "embedded:list session=%s all=%t calls=%d\n", r.Session.Name, all, r.Session.Lists)
	return err
}
func (r *Receiver) SessionSwitch(name management.Name) error { r.Session.Name = name; return nil }

// Execute creates independent flag/provider/cleanup state for each invocation.
// The application owns and may share the receiver and its session.
func Execute(receiver interface{}, streams dispatch.CommandIO, args []string) error {
	root, err := dispatch.NewRootWithOptions("application", "embedded", "none", "unknown", dispatch.RootOptions{
		Dispatcher: receiver,
		Context:    management.Context{Label: "embedded"},
		IO:         streams,
	})
	if err != nil {
		return err
	}
	return root.Execute(args)
}

func Demo() error {
	r := &Receiver{Session: &Session{Name: "initial"}, Out: io.Discard}
	var output stringWriter
	r.Out = &output
	streams := dispatch.CommandIO{Stdout: &output, Stderr: &output}
	for _, args := range [][]string{{"session", "list", "--all"}, {"session", "switch", "work"}, {"session", "ls"}} {
		if err := Execute(r, streams, args); err != nil {
			return err
		}
	}
	fmt.Print(string(output))
	err := Execute(r, streams, []string{"history", "screen"})
	if missing, ok := err.(*dispatch.ErrDispatcherMethodNotImplemented); ok {
		// The shell could execute the original argv externally here. This fixture
		// reports that decision; the generator never starts another process.
		fmt.Printf("external decision: %s (%s)\n", missing.Command, missing.Method)
		return nil
	}
	return err
}

type stringWriter string

func (s *stringWriter) Write(p []byte) (int, error) { *s += stringWriter(p); return len(p), nil }
