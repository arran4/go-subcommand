package go_subcommand

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"golang.org/x/tools/txtar"
)

//go:embed templates/testdata/runtime/entrypoint_policy.txtar
var entryPointFixture []byte

func TestGenerateEntryPointPolicy(t *testing.T) {
	input, expected := splitInputExpected(txtar.Parse(entryPointFixture))
	var invocations []struct {
		Args           []string
		Stdout, Stderr string
		Status         int
	}
	if err := json.Unmarshal(expected["invocations.json"].Data, &invocations); err != nil {
		t.Fatal(err)
	}
	for _, backend := range []string{"go-flag", "gnu", "plus-minus"} {
		for _, separate := range []bool{false, true} {
			t.Run(backend+map[bool]string{false: "/ordinary", true: "/separated"}[separate], func(t *testing.T) {
				options := GenerateOptions{CLIParser: backend, SeparateDispatch: separate, SuppressGoGenerate: true}
				generate := func(scenario fstest.MapFS, opts GenerateOptions) map[string][]byte {
					writer := NewCollectingFileWriter()
					if err := GenerateWithFS(scenario, writer, ".", "", "commentv1", nil, false, false, nil, false, false, "", "", "", opts); err != nil {
						t.Fatal(err)
					}
					return writer.Files
				}
				// The equivalent native metadata produces the same generated files.
				scenario := fstest.MapFS{}
				for name, file := range input {
					if name != "gosubc.mdc" {
						scenario[name] = file
					}
				}
				files := generate(scenario, options)
				if !reflect.DeepEqual(files, generate(scenario, options)) {
					t.Fatal("nondeterministic output")
				}
				config, err := LoadGenerateConfigFS(input, "gosubc.mdc")
				if err != nil {
					t.Fatal(err)
				}
				native := fstest.MapFS{}
				for name, file := range scenario {
					native[name] = file
				}
				policy := string(native["policy/policy.go"].Data)
				native["policy/policy.go"] = &fstest.MapFile{Data: []byte(policy[strings.Index(policy, "package policy"):])}
				nativeOptions := options
				nativeOptions.CommandDeclarations = config.CommandDeclarations
				other := generate(native, nativeOptions)
				// Provenance filename and line can differ, but generated code must agree.
				if !reflect.DeepEqual(files, other) {
					for name, data := range files {
						if !bytes.Equal(data, other[name]) {
							t.Logf("differing %s: %q vs %q", name, data, other[name])
						}
					}
					t.Fatal("Go and native metadata differ")
				}
				dir := t.TempDir()
				for name, file := range scenario {
					writeRuntimeFixture(t, filepath.Join(dir, name), string(file.Data))
				}
				for name, data := range files {
					if bytes.Contains(data, []byte(`"github.com/arran4/go-subcommand"`)) {
						t.Fatalf("runtime generator dependency in %s", name)
					}
					writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
				}
				binary := filepath.Join(dir, "app")
				build := exec.Command("go", "build", "-ldflags=-X main.version=vproof -X main.commit=proofcommit -X main.date=proofdate", "-o", binary, "./cmd/app")
				build.Dir = dir
				if out, err := build.CombinedOutput(); err != nil {
					t.Fatalf("build %v: %s", err, out)
				}
				binaries := []string{binary}
				if backend == "go-flag" {
					var env []string
					for _, v := range os.Environ() {
						if !strings.HasPrefix(v, "GOTOOLCHAIN=") && !strings.HasPrefix(v, "GOROOT=") && !strings.HasPrefix(v, "GOTOOLDIR=") {
							env = append(env, v)
						}
					}
					env = append(env, "GOTOOLCHAIN=go1.22.12")
					ver := exec.Command("go", "version")
					ver.Env = env
					v, err := ver.CombinedOutput()
					if err != nil || !strings.Contains(string(v), "go1.22.12") {
						t.Fatalf("old compiler: %s %v", v, err)
					}
					oldBinary := filepath.Join(dir, "app122")
					b := exec.Command("go", "build", "-ldflags=-X main.version=vproof -X main.commit=proofcommit -X main.date=proofdate", "-o", oldBinary, "./cmd/app")
					b.Dir = dir
					b.Env = env
					if out, err := b.CombinedOutput(); err != nil {
						t.Fatalf("Go 1.22.12 build: %s %v", out, err)
					}
					binaries = append(binaries, oldBinary)
				}
				for _, binary := range binaries {
					for _, v := range invocations {
						cmd := exec.Command(binary, v.Args...)
						cmd.Dir = dir
						var stdout, stderr bytes.Buffer
						cmd.Stdout = &stdout
						cmd.Stderr = &stderr
						err := cmd.Run()
						status := 0
						if err != nil {
							if exit, ok := err.(*exec.ExitError); ok {
								status = exit.ExitCode()
							} else {
								t.Fatal(err)
							}
						}
						if status != v.Status || stdout.String() != v.Stdout || stderr.String() != v.Stderr {
							t.Errorf("%v: exit=%d stdout=%q stderr=%q; want exit=%d stdout=%q stderr=%q", v.Args, status, stdout.String(), stderr.String(), v.Status, v.Stdout, v.Stderr)
						}
					}
				}
			})
		}
	}
}

func TestEntryPointPolicyInvalidSignature(t *testing.T) {
	input, _ := splitInputExpected(txtar.Parse(entryPointFixture))
	for _, tc := range []struct{ name, replacement, want string }{
		{"wrong result", "Version formatter: Status", "must have signature"},
		{"wrong parameter", "Exit status: VersionText", "must have signature"},
		{"unknown target", "Error formatter: Missing", "not found"},
		{"duplicate", "Version formatter: VersionText\n// Version formatter: VersionText", "duplicate metadata directive"},
		{"malformed", "Version formatter: VersionText()", "expected a function reference"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fstest.MapFS{}
			for name, f := range input {
				if name != "gosubc.mdc" {
					files[name] = f
				}
			}
			orig := string(files["policy/policy.go"].Data)
			key := strings.Split(tc.replacement, ":")[0] + ": "
			start := strings.Index(orig, key)
			end := start + strings.Index(orig[start:], "\n")
			files["policy/policy.go"] = &fstest.MapFile{Data: []byte(orig[:start] + tc.replacement + orig[end:])}
			writer := NewCollectingFileWriter()
			err := GenerateWithFS(files, writer, ".", "", "commentv1", nil, false, false, nil, false, false, "", "", "")
			if err == nil || !strings.Contains(err.Error(), tc.want) || len(writer.Files) != 0 {
				t.Fatalf("err=%v outputs=%d", err, len(writer.Files))
			}
		})
	}
}

func TestEntryPointPolicyScopes(t *testing.T) {
	input, _ := splitInputExpected(txtar.Parse(entryPointFixture))
	for _, tc := range []struct{ name, path, old, replacement, want string }{
		{"nested metadata", "policy/policy.go", "is a command `app`", "is a command `app run`", "only supported on an application root"},
		{"action directive", "actions/actions.go", "// Run is a subcommand `app run`.", "// Run is a subcommand `app run`.\n// Version formatter: Run", "belongs in functionless root metadata"},
		{"nonimportable package", "policy/policy.go", "package policy", "package main", "must be in an importable package"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fstest.MapFS{}
			for name, file := range input {
				if name != "gosubc.mdc" {
					files[name] = file
				}
			}
			source := string(files[tc.path].Data)
			// Remove No command first to exercise the entrypoint-specific nested check.
			if tc.name == "nested metadata" {
				source = strings.ReplaceAll(source, "// No command: error\n", "")
			}
			files[tc.path] = &fstest.MapFile{Data: []byte(strings.Replace(source, tc.old, tc.replacement, 1))}
			writer := NewCollectingFileWriter()
			err := GenerateWithFS(files, writer, ".", "", "commentv1", nil, false, false, nil, false, false, "", "", "")
			if err == nil || !strings.Contains(err.Error(), tc.want) || len(writer.Files) != 0 {
				t.Fatalf("err=%v outputs=%d", err, len(writer.Files))
			}
		})
	}
}

func TestIndependentVersionFormatterDoesNotChangeProcess(t *testing.T) {
	input, _ := splitInputExpected(txtar.Parse(entryPointFixture))
	files := fstest.MapFS{}
	for name, file := range input {
		if name != "gosubc.mdc" {
			files[name] = file
		}
	}
	source := string(files["policy/policy.go"].Data)
	source = strings.ReplaceAll(source, "// Exit status: Status\n", "")
	source = strings.ReplaceAll(source, "// Error formatter: ErrorText\n", "")
	files["policy/policy.go"] = &fstest.MapFile{Data: []byte(source)}
	generate := func() map[string][]byte {
		writer := NewCollectingFileWriter()
		if err := GenerateWithFS(files, writer, ".", "", "commentv1", nil, false, false, nil, false, false, "", "", ""); err != nil {
			t.Fatal(err)
		}
		return writer.Files
	}
	custom := generate()
	files["policy/policy.go"] = &fstest.MapFile{Data: []byte(strings.ReplaceAll(source, "// Version formatter: VersionText\n", ""))}
	standard := generate()
	if !bytes.Equal(custom["cmd/app/process.go"], standard["cmd/app/process.go"]) {
		t.Fatal("version-only choice changed process policy")
	}
}
