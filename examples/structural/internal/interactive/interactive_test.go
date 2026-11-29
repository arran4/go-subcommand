package interactive

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"example.com/structural/cmd"
	"example.com/structural/cmd/application/dispatch"
	"example.com/structural/internal/management"
	other "example.com/structural/internal/other"
)

type fullReceiver struct {
	*Receiver
	Writes  int
	LastOut io.Writer
}

func (r *fullReceiver) Write(resource *management.Resource, out io.WriteCloser) error {
	r.Writes++
	r.LastOut = out
	management.Events = append(management.Events, "action")
	_, err := io.WriteString(out, "embedded:write\n")
	return err
}
func (r *fullReceiver) Save(out io.Writer) error {
	r.LastOut = out
	_, err := io.WriteString(out, "embedded:save\n")
	return err
}
func (*fullReceiver) Echo(words ...string) {
	management.Events = append(management.Events, strings.Join(words, "/"))
}
func (*fullReceiver) Count(count management.Count) (management.Count, error) {
	management.Events = append(management.Events, "count")
	return count, nil
}
func (*fullReceiver) Root(context management.Context) {
	if context.Label != "embedded" {
		panic("constructor context lost")
	}
	management.Events = append(management.Events, "root")
}

func (*fullReceiver) ContextShow(context management.Context) {
	management.Events = append(management.Events, "context:"+context.Label)
}

func (*fullReceiver) Inspect() (struct{ Name management.Name }, interface{ Name() management.Name }, error) {
	management.Events = append(management.Events, "inspect")
	return struct{ Name management.Name }{Name: "embedded"}, management.Named{}, nil
}
func (*fullReceiver) Read(in io.ReadCloser) (string, error) {
	data, err := io.ReadAll(in)
	return string(data), err
}
func (*fullReceiver) Fail(kind string) error { return fmt.Errorf("receiver action failed") }

func (*fullReceiver) Pair() (management.Name, other.Name, error) { return "one", "two", nil }

type borrowed struct {
	bytes.Buffer
	Closed bool
}

func (b *borrowed) Close() error { b.Closed = true; return nil }

func TestEmbedded(t *testing.T) {
	var output bytes.Buffer
	r := &Receiver{Session: &Session{Name: "initial"}, Out: &output}
	management.Events = nil
	streams := dispatch.CommandIO{Stdout: &output, Stderr: &output}
	for _, args := range [][]string{{"session", "list", "--all"}, {"session", "switch", "work"}, {"session", "ls"}} {
		if err := Execute(r, streams, args); err != nil {
			t.Fatal(err)
		}
	}
	if got := output.String(); got != "embedded:list session=initial all=true calls=1\nembedded:list session=work all=false calls=2\n" {
		t.Fatal(got)
	}
	if r.Session.Name != "work" || r.Session.Lists != 2 {
		t.Fatal(r.Session)
	}
	if want := []string{"init:session", "init:session", "init:session"}; !reflect.DeepEqual(management.Events, want) {
		t.Fatal(management.Events)
	}
	management.FailInitializer = true
	initializationErr := Execute(r, streams, []string{"session", "list"})
	management.FailInitializer = false
	var initializationMissing *dispatch.ErrDispatcherMethodNotImplemented
	if initializationErr == nil || errors.As(initializationErr, &initializationMissing) || r.Session.Lists != 2 {
		t.Fatalf("initializer failure: %v", initializationErr)
	}

	for _, args := range [][]string{{"session", "switch"}, {"session", "list", "--bogus"}, {"session", "bogus"}} {
		err := Execute(r, streams, args)
		var missing *dispatch.ErrDispatcherMethodNotImplemented
		if err == nil || errors.As(err, &missing) || !errors.Is(err, cmd.ErrUsage) {
			t.Fatalf("%v: %v", args, err)
		}
	}
	err := Execute(r, streams, []string{"history", "screen"})
	var missing *dispatch.ErrDispatcherMethodNotImplemented
	if !errors.As(err, &missing) || missing.Command != "application history screen" || missing.Method != "HistoryScreen" {
		t.Fatalf("%#v", err)
	}
}

func TestHelpAndRejectionsHaveNoBusinessEffects(t *testing.T) {
	var output bytes.Buffer
	streams := dispatch.CommandIO{Stdout: &output, Stderr: &output}
	management.Events = nil
	for _, args := range [][]string{{"help"}, {"help", "-deep"}, {"help", "session", "list"}, {"session", "list", "--help"}, {"session", "ls", "--help"}, {"session", "help", "-deep"}, {"write", "--out", filepath.Join(t.TempDir(), "help"), "--help"}, {"version"}} {
		output.Reset()
		if err := Execute(nil, streams, args); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if output.Len() == 0 {
			t.Fatalf("%v: no help/version output", args)
		}
	}
	if len(management.Events) != 0 {
		t.Fatal(management.Events)
	}
	for _, args := range [][]string{{"write", "--out"}, {"count", "--count", "bad"}, {"session", "switch"}} {
		var missing *dispatch.ErrDispatcherMethodNotImplemented
		err := Execute(nil, streams, args)
		if err == nil || errors.As(err, &missing) {
			t.Fatalf("malformed argv became fallback: %v: %v", args, err)
		}
	}
	target := filepath.Join(t.TempDir(), "untouched")
	if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"write", "--out", target}, {"save", target}, {"session", "list", "--all"}} {
		var missing *dispatch.ErrDispatcherMethodNotImplemented
		if err := Execute(nil, streams, args); !errors.As(err, &missing) {
			t.Fatalf("%v: %v", args, err)
		}
		data, err := os.ReadFile(target)
		if err != nil || string(data) != "keep" {
			t.Fatalf("resource opened on decline: %s %v", data, err)
		}
	}
	if len(management.Events) != 0 {
		t.Fatal(management.Events)
	}
}

func TestLifecycleAndSignatures(t *testing.T) {
	out := &borrowed{}
	r := &fullReceiver{}
	streams := dispatch.CommandIO{Stdout: out, Stderr: out}
	for i := 0; i < 2; i++ {
		management.Events = nil
		if err := Execute(r, streams, []string{"write"}); err != nil {
			t.Fatal(err)
		}
		if want := []string{"open", "guard", "action", "close"}; !reflect.DeepEqual(management.Events, want) {
			t.Fatalf("got %v want %v", management.Events, want)
		}
	}
	input := &borrowed{}
	input.WriteString("borrowed input")
	streams.Stdin = input
	if err := Execute(r, streams, []string{"read"}); err != nil {
		t.Fatal(err)
	}
	if input.Closed {
		t.Fatal("closed borrowed input")
	}
	var actionMissing *dispatch.ErrDispatcherMethodNotImplemented
	if err := Execute(r, streams, []string{"fail", "action"}); err == nil || errors.As(err, &actionMissing) || !strings.Contains(err.Error(), "receiver action failed") {
		t.Fatalf("action failure: %v", err)
	}
	if out.Closed || r.Writes != 2 {
		t.Fatalf("borrowed closed=%t writes=%d", out.Closed, r.Writes)
	}
	management.FailProvider = true
	management.Events = nil
	err := Execute(r, streams, []string{"write"})
	management.FailProvider = false
	var missing *dispatch.ErrDispatcherMethodNotImplemented
	if err == nil || errors.As(err, &missing) || !reflect.DeepEqual(management.Events, []string{"open"}) {
		t.Fatalf("provider error: %v %v", err, management.Events)
	}
	management.FailGuard = true
	management.Events = nil
	err = Execute(r, streams, []string{"write"})
	management.FailGuard = false
	if err == nil || errors.As(err, &missing) || !reflect.DeepEqual(management.Events, []string{"open", "guard", "close"}) {
		t.Fatalf("guard error: %v %v", err, management.Events)
	}
	management.Events = nil
	for _, args := range [][]string{{"echo", "one", "two"}, {"count", "--count", "3"}, {}, {"run"}, {"context", "show"}, {"inspect"}} {
		if err := Execute(r, streams, args); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	if want := []string{"one/two", "count", "root", "root", "context:embedded", "inspect"}; !reflect.DeepEqual(management.Events, want) {
		t.Fatal(management.Events)
	}
	if err := Execute(r, streams, []string{"pair"}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"write", "--out", filepath.Join(t.TempDir(), "owned")}, {"save", filepath.Join(t.TempDir(), "owned")}} {
		if err := Execute(r, streams, args); err != nil {
			t.Fatal(err)
		}
		if _, err := r.LastOut.Write([]byte("after cleanup")); !errors.Is(err, os.ErrClosed) {
			t.Fatalf("owned file remains open: %v", err)
		}
	}

}
