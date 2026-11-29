package go_subcommand

import (
	"bytes"
	_ "embed"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/arran4/go-subcommand/parsers"
	"golang.org/x/tools/txtar"
)

//go:embed templates/testdata/runtime/issue490_structural.txtar
var structuralFixture []byte

func TestStructuralDispatch(t *testing.T) {
	archive := txtar.Parse(structuralFixture)
	input, expected := splitInputExpected(archive)
	for _, backend := range []string{"gnu", "go-flag", "plus-minus"} {
		t.Run(backend, func(t *testing.T) {
			generate := func() map[string][]byte {
				w := NewCollectingFileWriter()
				if err := GenerateWithFS(input, w, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{SeparateDispatch: true, CLIParser: backend}); err != nil {
					t.Fatal(err)
				}
				return w.Files
			}
			files := generate()
			if !reflect.DeepEqual(files, generate()) {
				t.Fatal("nondeterministic generation")
			}
			if *updateGolden && backend == "gnu" {
				out := &txtar.Archive{Comment: archive.Comment}
				for _, f := range archive.Files {
					if strings.HasPrefix(f.Name, "input/") {
						out.Files = append(out.Files, f)
					}
				}
				var names []string
				for name := range files {
					names = append(names, name)
				}
				sort.Strings(names)
				for _, name := range names {
					out.Files = append(out.Files, txtar.File{Name: "expected/" + name, Data: files[name]})
				}
				if err := os.WriteFile("templates/testdata/runtime/issue490_structural.txtar", txtar.Format(out), 0644); err != nil {
					t.Fatal(err)
				}
			} else if backend == "gnu" {
				for name, data := range files {
					golden, ok := expected[name]
					if !ok || !bytes.Equal(golden.Data, data) {
						t.Fatalf("golden differs: %s", name)
					}
				}
				if len(expected) != len(files) {
					t.Fatalf("golden file count %d, generated %d", len(expected), len(files))
				}
			}
			dir := t.TempDir()
			for name, f := range input {
				writeRuntimeFixture(t, filepath.Join(dir, name), string(f.Data))
			}
			for name, data := range files {
				writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
			}
			test := exec.Command("go", "test", "./...")
			test.Dir = dir
			if out, err := test.CombinedOutput(); err != nil {
				t.Fatalf("generated consumer: %v\n%s", err, out)
			}
			bin := filepath.Join(dir, "application")
			build := exec.Command("go", "build", "-ldflags", "-X main.version=fixture-version -X main.commit=fixture-commit -X main.date=fixture-date", "-o", bin, "./cmd/application")
			build.Dir = dir
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("standalone build: %v\n%s", err, out)
			}
			go122 := buildGeneratedGo122Binary(t, dir, filepath.Join(dir, "application122"), "./cmd/application")
			invocations := []struct {
				args []string
				want string
			}{
				{[]string{"session", "list", "--all"}, "standalone:list all=true\n"},
				{[]string{"session", "switch", "work"}, "standalone:switch work\n"},
				{[]string{"echo", "a", "b"}, "a/b\n"},
				{[]string{"count", "--count", "3"}, "count:3\n"},
				{[]string{}, "standalone:root\n"},
				{[]string{"shell"}, "embedded:list session=initial all=true calls=1\nembedded:list session=work all=false calls=2\nexternal decision: application history screen (HistoryScreen)\n"},
			}
			for _, binary := range []string{bin, go122} {
				for _, inv := range invocations {
					cmd := exec.Command(binary, inv.args...)
					cmd.Dir = dir
					out, err := cmd.CombinedOutput()
					if err != nil || string(out) != inv.want {
						t.Fatalf("%v: %v\n%s", inv.args, err, out)
					}
				}
			}
			cmd := exec.Command(bin, "version")
			out, err := cmd.CombinedOutput()
			if err != nil || string(out) != "Version: fixture-version\nCommit: fixture-commit\nDate: fixture-date\n" {
				t.Fatalf("linker metadata: %v %s", err, out)
			}

			for _, binary := range []string{bin, go122} {
				for _, tc := range []struct {
					args     []string
					status   int
					contains string
				}{
					{[]string{"fail", "exit"}, 7, ""},
					{[]string{"fail", "action"}, 1, "Error: fail failed: action failed"},
					{[]string{"fail", "usage-error"}, 1, "Error: invalid command usage"},
					{[]string{"session", "list", "--bogus"}, 1, "Error:"},
					{[]string{"session", "switch"}, 1, "Error:"},
					{[]string{"session", "list", "--help"}, 0, "Usage:"},
					{[]string{"help"}, 0, "Usage:"},
					{[]string{"fail", "print-help"}, 0, "Usage:"},
				} {
					cmd := exec.Command(binary, tc.args...)
					output, err := cmd.CombinedOutput()
					status := 0
					if err != nil {
						exit, ok := err.(*exec.ExitError)
						if !ok {
							t.Fatal(err)
						}
						status = exit.ExitCode()
					}
					if status != tc.status || !strings.Contains(string(output), tc.contains) {
						t.Fatalf("%v status=%d output=%s", tc.args, status, output)
					}
					if tc.status == 7 && len(output) != 0 {
						t.Fatalf("quiet explicit exit printed %s", output)
					}
				}
			}
			install := exec.Command("go", "install", "./cmd/application")
			install.Dir = dir
			install.Env = append(os.Environ(), "GOBIN="+filepath.Join(dir, "installed"))
			if output, err := install.CombinedOutput(); err != nil {
				t.Fatalf("install: %v %s", err, output)
			}
			deps := exec.Command("go", "list", "-deps", "./cmd/application/dispatch")
			deps.Dir = dir
			out, err = deps.CombinedOutput()
			if err != nil {
				t.Fatal(err, string(out))
			}
			for _, bad := range []string{"github.com/arran4/go-subcommand", "example.com/structural/internal/cli", "example.com/structural/internal/interactive"} {
				if strings.Contains(string(out), bad) {
					t.Fatalf("dispatch imports %s", bad)
				}
			}
		})
	}
}

//go:embed testdata/dispatch_diagnostics.txtar
var dispatchDiagnostics []byte

func TestDispatchDiagnostics(t *testing.T) {
	archive := txtar.Parse(dispatchDiagnostics)
	input, _ := splitInputExpected(archive)
	for _, tc := range []struct{ file, want string }{
		{"path-collision.go", "SessionList collides"},
		{"root-collision.go", "Root collides"},
		{"private-type.go", "inaccessible dispatcher signature type"},
		{"private-interface.go", "inaccessible dispatcher signature type"},
		{"private-struct.go", "inaccessible dispatcher signature type"},
		{"error-position.go", "error must be a single final return value"},
		{"multiple-errors.go", "error must be a single final return value"},
		{"main-action.go", "action in package main"},
		{"error-type-collision.go", "generated command type conflicts"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			source := fstest.MapFS{"go.mod": input["go.mod"]}
			for _, f := range archive.Files {
				if f.Name == "cases/"+tc.file {
					source["app.go"] = &fstest.MapFile{Data: f.Data}
				}
			}
			writer := NewCollectingFileWriter()
			err := GenerateWithFS(source, writer, ".", "", "commentv1", nil, false, false, nil, false, false, "", "", "", GenerateOptions{SeparateDispatch: true})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
			if len(writer.Files) != 0 {
				t.Fatal("invalid request wrote output")
			}
		})
	}
}

func TestDispatchLayoutSwitching(t *testing.T) {
	input := fstest.MapFS{
		"go.mod": {Data: []byte("module example.com/outputinventory\n\ngo 1.22\n")},
		"app.go": {Data: []byte(outputInventorySource)},
	}
	writer := NewCollectingFileWriter()
	run := func(options GenerateOptions, force bool) error {
		return GenerateWithFS(input, writer, ".", "", "commentv1", nil, force, false, nil, false, false, "", "", "", options)
	}
	if err := run(GenerateOptions{}, false); err != nil {
		t.Fatal(err)
	}
	ordinary := maps.Clone(writer.Files)
	for _, pkg := range []string{"dispatch", "reusable", ""} {
		if err := run(GenerateOptions{SeparateDispatch: pkg != "", DispatcherPackage: pkg}, false); err != nil {
			t.Fatal(err)
		}
		if pkg != "" {
			if _, ok := writer.Files["cmd/app/"+pkg+"/root.go"]; !ok {
				t.Fatal("missing reusable root")
			}
			if _, ok := writer.Files["cmd/app/root.go"]; ok {
				t.Fatal("ordinary root left behind")
			}
		}
	}
	if !reflect.DeepEqual(ordinary, writer.Files) {
		t.Fatal("round trip changed ordinary generated output")
	}
	writer.Files["cmd/app/notes.go"] = []byte("package main\n// Handwritten extension quoting a generator marker in source.\nconst marker = `Code generated by github.com/arran4/go-subcommand/cmd/gosubc`\n")
	if err := run(GenerateOptions{SeparateDispatch: true}, true); err != nil {
		t.Fatal(err)
	}
	writer.Files["cmd/app/dispatch/notes.go"] = []byte("package dispatch\n// Handwritten extension.\n")
	if err := run(GenerateOptions{}, true); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"cmd/app/notes.go", "cmd/app/dispatch/notes.go"} {
		if _, ok := writer.Files[name]; !ok {
			t.Fatalf("removed handwritten %s", name)
		}
	}
	if _, ok := writer.Files["cmd/app/dispatcher.go"]; ok {
		t.Fatal("stale adapter")
	}
}

func TestDispatchConfigurationAndOverlay(t *testing.T) {
	input := fstest.MapFS{
		"go.mod":       {Data: []byte("module example.com/outputinventory\n\ngo 1.22\n")},
		"app.go":       {Data: []byte(outputInventorySource)},
		"gosubc.mdc":   {Data: []byte("format-version: 1\nseparate-dispatch: true\ndispatcher-package: reusable\n")},
		"config.json":  {Data: []byte(`{"version":1,"separateDispatch":true,"dispatcherPackage":"reusable"}`)},
		"usage.gotmpl": {Data: []byte("CUSTOM {{.ProgName}} HELP\n")},
	}
	for _, name := range []string{"gosubc.mdc", "config.json"} {
		config, err := LoadGenerateConfigFS(input, name)
		if err != nil {
			t.Fatal(err)
		}
		values := generateCLIValues{}
		values.applyConfig(config, nil)
		if !values.separateDispatch || values.dispatcherPackage != "reusable" {
			t.Fatal(values)
		}
		writer := NewCollectingFileWriter()
		err = GenerateWithFS(input, writer, ".", "", "commentv1", nil, false, false, []string{"usage=usage.gotmpl"}, false, false, "", "", "", GenerateOptions{SeparateDispatch: values.separateDispatch, DispatcherPackage: values.dispatcherPackage})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := writer.Files["cmd/app/reusable/root.go"]; !ok {
			t.Fatal("configured layout missing")
		}
		if got := string(writer.Files["cmd/app/templates/app_usage.txt"]); got != "CUSTOM app  HELP\n" {
			t.Fatal(got)
		}
		values.separateDispatch = false
		values.dispatcherPackage = ""
		values.applyConfig(config, map[string]bool{"separateDispatch": true, "dispatcherPackage": true})
		if values.separateDispatch || values.dispatcherPackage != "" {
			t.Fatal("explicit flags did not override config")
		}
	}
	for _, name := range []string{"main", "_", "type", "templates", "../bad", "bad-name"} {
		writer := NewCollectingFileWriter()
		err := GenerateWithFS(input, writer, ".", "", "commentv1", nil, false, false, nil, false, false, "", "", "", GenerateOptions{SeparateDispatch: true, DispatcherPackage: name})
		if err == nil || len(writer.Files) > 0 {
			t.Fatalf("accepted invalid package %q", name)
		}
	}
}

func TestStructuralDispatchCustomPackage(t *testing.T) {
	input, _ := splitInputExpected(txtar.Parse(structuralFixture))
	for name, f := range input {
		if strings.HasSuffix(name, ".go") {
			data := strings.ReplaceAll(string(f.Data), `"example.com/structural/cmd/application/dispatch"`, `dispatch "example.com/structural/cmd/application/commands"`)
			if name == "internal/cli/actions.go" {
				data = strings.Replace(data, "// Aliases: ls", "// Aliases: ls\n// CLI-Parser: go-flag", 1)
				data = strings.Replace(data, "// Echo is a subcommand `application echo` -- Echo words.", "// Echo is a subcommand `application echo` -- Echo words.\n// CLI-Parser: plus-minus", 1)
			}
			input[name] = &fstest.MapFile{Data: []byte(data)}
		}
	}
	writer := NewCollectingFileWriter()
	if err := GenerateWithFS(input, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{SeparateDispatch: true, DispatcherPackage: "commands"}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, f := range input {
		writeRuntimeFixture(t, filepath.Join(dir, name), string(f.Data))
	}
	for name, data := range writer.Files {
		writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
	}
	command := exec.Command("go", "test", "./...")
	command.Dir = dir
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("custom package consumer: %v %s", err, out)
	}
}

func TestOwnedGeneratedGoMarkers(t *testing.T) {
	for _, tc := range []struct {
		source string
		owned  bool
	}{
		{"// Code generated by github.com/arran4/go-subcommand/cmd/gosubc. DO NOT EDIT.\npackage main\n", true},
		{"// Generated by github.com/arran4/go-subcommand/cmd/gosubc v0.0.1\npackage main\n", true},
		{"package main\nconst example = `Code generated by github.com/arran4/go-subcommand/cmd/gosubc`\n", false},
		{"// Code generated by github.com/arran4/go-subcommand/cmd/gosubc-other.\npackage main\n", false},
	} {
		if got := isOwnedGeneratedGo([]byte(tc.source)); got != tc.owned {
			t.Fatalf("ownership=%t want %t: %s", got, tc.owned, tc.source)
		}
	}
}
