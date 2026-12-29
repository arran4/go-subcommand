package go_subcommand

import (
	"bytes"
	_ "embed"
	"fmt"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"golang.org/x/tools/txtar"
)

//go:embed templates/testdata/runtime/flag_validation.txtar
var flagValidationFixture []byte

func flagValidationInput() fstest.MapFS {
	input, _ := splitInputExpected(txtar.Parse(flagValidationFixture))
	delete(input, "gosubc.mdc")
	return input
}

func TestGenerateRootFlagValidation(t *testing.T) {
	for _, separate := range []bool{false, true} {
		t.Run(fmt.Sprint(separate), func(t *testing.T) {
			input := flagValidationInput()
			opts := GenerateOptions{CLIParser: "go-flag", SeparateDispatch: separate, SuppressGoGenerate: true}
			generate := func(input fstest.MapFS) map[string][]byte {
				t.Helper()
				writer := NewCollectingFileWriter()
				if err := GenerateWithFS(input, writer, ".", "", "commentv1", nil, false, false, nil, false, false, "", "", "", opts); err != nil {
					t.Fatal(err)
				}
				return writer.Files
			}
			files := generate(input)
			if !reflect.DeepEqual(files, generate(input)) {
				t.Fatal("nondeterministic validator generation")
			}
			// Native metadata is equivalent to the source-comment directive.
			native, _ := splitInputExpected(txtar.Parse(flagValidationFixture))
			alt := flagValidationInput()
			policy := string(alt["policy/policy.go"].Data)
			alt["policy/policy.go"] = &fstest.MapFile{Data: []byte(policy[strings.Index(policy, "package policy"):])}
			config, err := LoadGenerateConfigFS(native, "gosubc.mdc")
			if err != nil {
				t.Fatal(err)
			}
			opts.CommandDeclarations = config.CommandDeclarations
			if other := generate(alt); !reflect.DeepEqual(files, other) {
				for k, v := range files {
					if !bytes.Equal(v, other[k]) {
						t.Errorf("different %s: source %s native %s", k, v, other[k])
					}
				}
				t.Fatal("source and native metadata diverged")
			}
			opts.CommandDeclarations = nil
			dir := t.TempDir()
			for p, f := range input {
				writeRuntimeFixture(t, filepath.Join(dir, p), string(f.Data))
			}
			binary := filepath.Join(dir, "app")
			for p, data := range files {
				if bytes.Contains(data, []byte(`"github.com/arran4/go-subcommand"`)) {
					t.Fatalf("runtime dependency: %s", p)
				}
				writeRuntimeFixture(t, filepath.Join(dir, p), string(data))
			}
			build := exec.Command("go", "build", "-ldflags=-X main.version=vproof -X main.commit=abc -X main.date=today", "-o", binary, "./cmd/app")
			build.Dir = dir
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("build: %v: %s", err, out)
			}
			cases := []struct {
				args   []string
				status int
				output string
			}{
				{[]string{"version"}, 0, "app vproof abc today"},
				{[]string{"--name=version", "version"}, 0, "app vproof abc today"},
				{[]string{"--name", "version", "version"}, 1, "missing value for --name\n"},
				{[]string{"--name=", "version"}, 1, "missing value for --name\n"},
				{[]string{"--name=", "--help"}, 1, "missing value for --name\n"},
				{[]string{"--name=help-error", "--help"}, 1, "flag: help requested\n"},
				{[]string{"--name=", "help"}, 1, "missing value for --name\n"},
				{[]string{"--enabled=true", "--active=false", "version"}, 1, "conflict: --enabled=true and --active=false\n"},
				{[]string{"--enabled=on", "--enabled=off", "run"}, 1, "conflict: --enabled=true and --enabled=false\n"},
				{[]string{"-enabled", "--active", "yes", "--name=a=b", "--trace", "version"}, 0, "app vproof abc today"},
				{[]string{"--name", "valid", "run", "--enabled=false"}, 0, "root=[] name=[valid] leaf=false"},
				{[]string{"--enabled=true", "run", "--enabled=false"}, 0, "root=[true] name=[] leaf=false"},
				{[]string{"--name=", "--", "version"}, 1, "missing value for --name\n"},
			}
			for _, c := range cases {
				run := exec.Command(binary, c.args...)
				var stdout, stderr bytes.Buffer
				run.Stdout = &stdout
				run.Stderr = &stderr
				err := run.Run()
				status := 0
				if err != nil {
					if e, ok := err.(*exec.ExitError); ok {
						status = e.ExitCode()
					} else {
						t.Fatal(err)
					}
				}
				wantOut, wantErr := c.output, ""
				if c.status != 0 {
					wantOut, wantErr = "", c.output
				}
				if status != c.status || stdout.String() != wantOut || stderr.String() != wantErr {
					t.Errorf("%v: status %d stdout %q stderr %q, expected %d %q %q", c.args, status, stdout.String(), stderr.String(), c.status, wantOut, wantErr)
				}
			}
			for _, args := range [][]string{{"--help"}, {"help"}, {"usage"}} {
				out, err := exec.Command(binary, args...).CombinedOutput()
				if err != nil || !bytes.Contains(out, []byte("Usage:")) {
					t.Errorf("valid help %v: %v %q", args, err, out)
				}
			}
		})
	}
}

func TestRootFlagValidationUnsupported(t *testing.T) {
	for _, backend := range []string{"gnu", "plus-minus"} {
		writer := NewCollectingFileWriter()
		err := GenerateWithFS(flagValidationInput(), writer, ".", "", "commentv1", nil, false, false, nil, false, false, "", "", "", GenerateOptions{CLIParser: backend})
		if err == nil || !strings.Contains(err.Error(), "Validate flags requires") || len(writer.Files) != 0 {
			t.Fatalf("%s: %v files=%d", backend, err, len(writer.Files))
		}
	}
	input := flagValidationInput()
	src := strings.Replace(string(input["policy/policy.go"].Data), "[]cmd.FlagOccurrence", "[]string", 1)
	input["policy/policy.go"] = &fstest.MapFile{Data: []byte(src)}
	writer := NewCollectingFileWriter()
	err := GenerateWithFS(input, writer, ".", "", "commentv1", nil, false, false, nil, false, false, "", "", "", GenerateOptions{CLIParser: "go-flag"})
	if err == nil || !strings.Contains(err.Error(), "must have signature") || len(writer.Files) != 0 {
		t.Fatalf("wrong signature: %v files=%d", err, len(writer.Files))
	}
}
