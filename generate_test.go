package go_subcommand

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"

	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/arran4/go-subcommand/model"
	"github.com/arran4/go-subcommand/parsers"
	"golang.org/x/tools/txtar"
)

//go:embed templates/testdata/flag_presence.go.txtar
var flagPresenceFixture []byte

func TestGenerateFlagPresence(t *testing.T) {
	archive := txtar.Parse(flagPresenceFixture)
	input := fstest.MapFS{}
	var templateGolden []byte
	var invocations []struct {
		Args          []string
		Stdout        string
		Status        int
		ErrorContains string
		Help          bool
		GNUOnly       bool
	}
	for _, f := range archive.Files {
		if f.Name == "output.go" {
			templateGolden = f.Data
		}
		if name, ok := strings.CutPrefix(f.Name, "input/"); ok {
			input[name] = &fstest.MapFile{Data: f.Data}
		}
		if f.Name == "expected/invocations.json" {
			if err := json.Unmarshal(f.Data, &invocations); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(input) == 0 || len(invocations) == 0 {
		t.Fatal("incomplete runtime fixture")
	}
	config, err := loadGenerateConfigMarkdown("gosubc.mdc", input["gosubc.mdc"].Data)
	if err != nil {
		t.Fatal(err)
	}
	for _, backend := range []string{"gnu", "go-flag", "gnu-template-golden"} {
		t.Run(backend, func(t *testing.T) {
			parserBackend := strings.TrimSuffix(backend, "-template-golden")
			values := generateCLIValues{cliParser: parserBackend, emitGoGenerate: true}
			values.applyConfig(config, map[string]bool{"cliParser": true})
			generate := func() map[string][]byte {
				writer := NewCollectingFileWriter()
				if err := GenerateWithFS(input, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: values.recursive}, false, false, nil, values.projectProvenance, values.timestamp, "", "", "", input, GenerateOptions{CLIParser: values.cliParser, SuppressGoGenerate: !values.emitGoGenerate}); err != nil {
					t.Fatal(err)
				}
				return writer.Files
			}
			files := generate()
			if bytes.Contains(files["cmd/app/main.go"], []byte("//go:generate")) {
				t.Fatal("configuration did not suppress nested generation")
			}
			if !reflect.DeepEqual(files, generate()) {
				t.Fatal("generation is nondeterministic")
			}
			if backend == "gnu-template-golden" {
				files["cmd/app/child.go"] = templateGolden
			}
			for _, name := range []string{"cmd/app/root.go", "cmd/app/child.go"} {
				code := string(files[name])
				if !strings.Contains(code, "c.seen = seenFlags") || strings.Contains(code, `set.Func("seen"`) {
					t.Fatalf("presence was not supplied by parser in %s", name)
				}
			}
			// Materialize only for the actual Go compiler and executable boundary.
			dir := t.TempDir()
			for name, f := range input {
				writeRuntimeFixture(t, filepath.Join(dir, name), string(f.Data))
			}
			for name, data := range files {
				writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
			}
			binary := filepath.Join(dir, "app")
			build := exec.Command("go", "build", "-o", binary, "./cmd/app")
			build.Dir = dir
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("build: %v\n%s", err, out)
			}
			for _, invocation := range invocations {
				if invocation.GNUOnly && parserBackend != "gnu" {
					continue
				}
				command := exec.Command(binary, invocation.Args...)
				command.Dir = dir
				var stdout, stderr bytes.Buffer
				command.Stdout, command.Stderr = &stdout, &stderr
				err := command.Run()
				status := 0
				if err != nil {
					if exit, ok := err.(*exec.ExitError); ok {
						status = exit.ExitCode()
					} else {
						t.Fatal(err)
					}
				}
				if status != invocation.Status || stdout.String() != invocation.Stdout {
					t.Errorf("%v: status=%d stdout=%q stderr=%q", invocation.Args, status, stdout.String(), stderr.String())
				}
				if invocation.Help {
					if !strings.Contains(stderr.String(), "Usage:") || strings.Contains(stderr.String(), "--seen") {
						t.Errorf("help: %q", stderr.String())
					}
				} else if invocation.ErrorContains != "" {
					if !strings.Contains(stderr.String(), invocation.ErrorContains) {
						t.Errorf("%v: stderr=%q", invocation.Args, stderr.String())
					}
				} else if stderr.Len() != 0 {
					t.Errorf("%v: unexpected stderr=%q", invocation.Args, stderr.String())
				}
			}
		})
	}
	for _, tc := range []struct{ name, from, to string }{
		{"wrong type", "seen map[string]bool", "seen string"},
		{"alias", "(flag presence)", "--seen (flag presence)"},
		{"required", "(flag presence)", "(flag presence; required)"},
		{"default", "(flag presence)", "(flag presence; default: nil)"},
		{"inherited", "(flag presence)", "(flag presence; inherited)"},
		{"provider first", "(flag presence)", "(generator: Build; flag presence)"},
		{"provider last", "(flag presence)", "(flag presence; generator: Build)"},
		{"parser", "(flag presence)", "(flag presence; parser: Parse)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			invalid := fstest.MapFS{
				"go.mod": input["go.mod"],
				"app.go": &fstest.MapFile{Data: []byte(strings.ReplaceAll(string(input["app.go"].Data), tc.from, tc.to))},
			}
			err := GenerateWithFS(invalid, NewCollectingFileWriter(), ".", "", "commentv1", nil, false, false, nil, false, false, "", "", "", invalid)
			if err == nil {
				t.Fatal("accepted invalid flag presence annotation")
			}
		})
	}
}

//go:embed testdata/issue_runtime.go
var issueRuntimeSource string

//go:embed testdata/issue_runtime_parser.go
var issueRuntimeParserSource string

//go:embed testdata/issue_runtime_test.go
var issueRuntimeTestSource string

//go:embed testdata/alias_io.go
var aliasIOSource string

//go:embed testdata/alias_root_io.go
var aliasRootIOSource string

//go:embed testdata/issue483_root_context.go
var issue483RootContextSource string

//go:embed testdata/provider_di.go
var providerDISource string

//go:embed testdata/provider_di_closable.go
var providerDIClosableSource string

//go:embed testdata/provider_di_imported.go
var providerDIImportedSource string

//go:embed testdata/optional_value.go
var optionalValueSource string

//go:embed templates/testdata/runtime/issue401_optional_value.txtar
var optionalValueRuntimeFixture []byte

//go:embed templates/testdata/runtime/issue522_lifecycle.txtar
var issue522LifecycleFixture []byte

var updateGolden = flag.Bool("update", false, "update golden files")

// oldStyleFileWriter models an external implementation compiled against the
// FileWriter interface before generated-file migration needed deletion.
type oldStyleFileWriter struct {
	delegate *CollectingFileWriter
}

func (w oldStyleFileWriter) WriteFile(path string, content []byte, perm os.FileMode) error {
	return w.delegate.WriteFile(path, content, perm)
}

func (w oldStyleFileWriter) MkdirAll(path string, perm os.FileMode) error {
	return w.delegate.MkdirAll(path, perm)
}

func (w oldStyleFileWriter) ReadFile(path string) ([]byte, error) {
	return w.delegate.ReadFile(path)
}

func (w oldStyleFileWriter) ReadDir(path string, ops ...any) ([]fs.DirEntry, error) {
	return w.delegate.ReadDir(path, ops...)
}

var _ FileWriter = oldStyleFileWriter{}

// caseAliasWriter simulates the identity behaviour of a case-insensitive
// filesystem while retaining the operation log supplied by CollectingFileWriter.
type caseAliasWriter struct {
	*CollectingFileWriter
	renamed bool
}

func (w *caseAliasWriter) SameFile(path1, path2 string) (bool, error) {
	return strings.EqualFold(path1, path2), nil
}

func (w *caseAliasWriter) Rename(oldPath, newPath string) error {
	w.renamed = true
	return w.CollectingFileWriter.Rename(oldPath, newPath)
}

//go:embed testdata/issue478_nested_commands.go
var issue478NestedCommandsSource string

//go:embed testdata/issue475_root.go
var issue475RootSource string

//go:embed testdata/issue475_linux.go
var issue475LinuxSource string

//go:embed testdata/issue475_windows.go
var issue475WindowsSource string

//go:embed testdata/issue456_imports.go
var issue456ImportsSource string

//go:embed testdata/issue513_root_collision.go
var issue513RootCollisionSource string

//go:embed testdata/issue513_aliases.go
var issue513AliasesSource string

//go:embed testdata/issue513_config1.go
var issue513Config1Source string

//go:embed testdata/issue513_config2.go
var issue513Config2Source string

//go:embed testdata/issue513_config4.go
var issue513Config4Source string

//go:embed testdata/issue513_config5.go
var issue513Config5Source string

//go:embed testdata/issue513_alias_root.go
var issue513AliasRootSource string

//go:embed testdata/output_inventory.go
var outputInventorySource string

//go:embed testdata/issue513_default_help_route.go
var issue513DefaultHelpRouteSource string

//go:embed testdata/issue513_nested_action_alias.go
var issue513NestedActionAliasSource string

//go:embed testdata/issue513_subcommand_default.go
var issue513SubcommandDefaultSource string

func TestGenerate_Recursive(t *testing.T) {
	fsys := fstest.MapFS{
		"go.mod":     &fstest.MapFile{Data: []byte("module example.com/test\n\ngo 1.22\n")},
		"main.go":    &fstest.MapFile{Data: []byte("package main\n// Root is a subcommand `app`\nfunc Root() {}\n")},
		"sub/sub.go": &fstest.MapFile{Data: []byte("package sub\n// Sub is a subcommand `app sub`\nfunc Sub() {}\n")},
	}

	// Test recursive=true (default)
	writer := NewCollectingFileWriter()
	err := GenerateWithFS(fsys, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "")
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	if _, ok := writer.Files["cmd/app/sub.go"]; !ok {
		t.Errorf("Expected sub.go to be generated with recursive=true")
	}

	// Test recursive=false
	writer = NewCollectingFileWriter()
	err = GenerateWithFS(fsys, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: false}, false, false, nil, false, false, "", "", "")
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	if _, ok := writer.Files["cmd/app/sub.go"]; ok {
		t.Errorf("Expected sub.go NOT to be generated with recursive=false")
	}
}

func TestGenerateAgentGuidanceMigration(t *testing.T) {
	input := fstest.MapFS{
		"go.mod": &fstest.MapFile{Data: []byte("module example.com/guidance\n\ngo 1.22\n")},
		"app.go": &fstest.MapFile{Data: []byte("package app\n\n// Root is a subcommand `app`\nfunc Root() {}\n")},
	}
	writer := NewCollectingFileWriter()
	writer.Files["cmd/agents.md"] = []byte(generatedAgentGuidanceHeader + "\nlegacy generated guidance\n")
	if err := GenerateWithFS(input, writer, ".", "", "commentv1", nil, false, false, nil, false, false, "", "", "", GenerateOptions{RegenerationCommand: "./scripts/generate-cli.sh"}); err != nil {
		t.Fatalf("GenerateWithFS: %v", err)
	}
	guidance, ok := writer.Files["cmd/AGENTS.md"]
	if !ok {
		t.Fatal("AGENTS.md was not generated")
	}
	if strings.Contains(string(guidance), "@latest") || !strings.Contains(string(guidance), "./scripts/generate-cli.sh") {
		t.Fatalf("generated guidance did not contain safe pinned advice:\n%s", guidance)
	}
	if _, ok := writer.Files["cmd/agents.md"]; ok {
		t.Fatal("generated legacy agents.md was not removed")
	}

	customWriter := NewCollectingFileWriter()
	customWriter.Files["cmd/agents.md"] = []byte("custom agent guidance")
	err := GenerateWithFS(input, customWriter, ".", "", "commentv1", nil, false, false, nil, false, false, "", "", "")
	if err == nil || !strings.Contains(err.Error(), "not generated by gosubc") {
		t.Fatalf("custom legacy guidance error = %v, want ownership diagnostic", err)
	}

	mentionedMarkerWriter := NewCollectingFileWriter()
	mentionedMarkerWriter.Files["cmd/agents.md"] = []byte("This hand-written guide mentions " + generatedAgentGuidanceHeader + ".")
	err = GenerateWithFS(input, mentionedMarkerWriter, ".", "", "commentv1", nil, false, false, nil, false, false, "", "", "")
	if err == nil || !strings.Contains(err.Error(), "not generated by gosubc") {
		t.Fatalf("marker mentioned in custom guidance error = %v, want ownership diagnostic", err)
	}

	oldWriterData := NewCollectingFileWriter()
	oldWriterData.Files["cmd/agents.md"] = []byte(generatedAgentGuidanceHeader + "\nlegacy generated guidance\n")
	err = GenerateWithFS(input, oldStyleFileWriter{delegate: oldWriterData}, ".", "", "commentv1", nil, false, false, nil, false, false, "", "", "")
	if err == nil || !strings.Contains(err.Error(), "does not implement FileRemover") {
		t.Fatalf("old FileWriter migration error = %v, want FileRemover diagnostic", err)
	}
	if _, ok := oldWriterData.Files["cmd/AGENTS.md"]; ok {
		t.Fatal("old FileWriter migration wrote output before rejecting unsupported cleanup")
	}

	caseAliasData := NewCollectingFileWriter()
	caseAliasData.Files["cmd/agents.md"] = []byte(generatedAgentGuidanceHeader + "\nlegacy generated guidance\n")
	caseAlias := &caseAliasWriter{CollectingFileWriter: caseAliasData}
	if err := GenerateWithFS(input, caseAlias, ".", "", "commentv1", nil, false, false, nil, false, false, "", "", ""); err != nil {
		t.Fatalf("case-only migration: %v", err)
	}
	if !caseAlias.renamed {
		t.Fatal("case-only migration did not rename the legacy file")
	}
	if _, ok := caseAlias.Files["cmd/agents.md"]; ok {
		t.Fatal("case-only migration left the legacy spelling behind")
	}
	if _, ok := caseAlias.Files["cmd/AGENTS.md"]; !ok {
		t.Fatal("case-only migration removed canonical AGENTS.md")
	}
}

func TestGenerateWithFSGoGenerateDirective(t *testing.T) {
	input := fstest.MapFS{
		"go.mod": &fstest.MapFile{Data: []byte("module example.com/test\n\ngo 1.22\n")},
		"app.go": &fstest.MapFile{Data: []byte("package app\n\n// Root is a subcommand `app`\nfunc Root() {}\n")},
	}

	generate := func(options ...any) string {
		t.Helper()
		writer := NewCollectingFileWriter()
		if err := GenerateWithFS(input, writer, ".", "", "commentv1", nil, false, false, nil, false, false, "", "", "", options...); err != nil {
			t.Fatalf("GenerateWithFS: %v", err)
		}
		return string(writer.Files["cmd/app/main.go"])
	}

	defaultOutput := generate()
	if strings.Contains(defaultOutput, "//go:generate") {
		t.Fatalf("default generated main.go contained a regeneration directive:\n%s", defaultOutput)
	}
	if optedIn := generate(GenerateOptions{EmitGoGenerate: true}); !strings.Contains(optedIn, "//go:generate") {
		t.Fatalf("explicitly opting in did not emit a regeneration directive:\n%s", optedIn)
	}
	if suppressed := generate(GenerateOptions{EmitGoGenerate: true}, GenerateOptions{SuppressGoGenerate: true}); defaultOutput != suppressed {
		t.Fatal("explicitly opting out did not reproduce default generation")
	}
}

func TestGenerate_Paths(t *testing.T) {
	fsys := fstest.MapFS{
		"go.mod":      &fstest.MapFile{Data: []byte("module example.com/test\n\ngo 1.22\n")},
		"main.go":     &fstest.MapFile{Data: []byte("package main\n// Root is a subcommand `app`\nfunc Root() {}\n")},
		"pkg1/cmd.go": &fstest.MapFile{Data: []byte("package pkg1\n// Cmd1 is a subcommand `app cmd1`\nfunc Cmd1() {}\n")},
		"pkg2/cmd.go": &fstest.MapFile{Data: []byte("package pkg2\n// Cmd2 is a subcommand `app cmd2`\nfunc Cmd2() {}\n")},
	}

	// Test with specific path
	writer := NewCollectingFileWriter()
	err := GenerateWithFS(fsys, writer, ".", "", "commentv1", &parsers.ParseOptions{
		SearchPaths: []string{"pkg1"},
		Recursive:   true,
	}, false, false, nil, false, false, "", "", "")
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	if _, ok := writer.Files["cmd/app/cmd1.go"]; !ok {
		t.Errorf("Expected cmd1.go to be generated")
	}
	if _, ok := writer.Files["cmd/app/cmd2.go"]; ok {
		t.Errorf("Expected cmd2.go NOT to be generated")
	}
}

func TestGenerate_TargetBuildConstraints(t *testing.T) {
	for _, target := range []struct {
		name      string
		goos      string
		wantCall  string
		avoidCall string
	}{
		{name: "linux", goos: "linux", wantCall: "PlatformLinux()", avoidCall: "PlatformWindows()"},
		{name: "windows", goos: "windows", wantCall: "PlatformWindows()", avoidCall: "PlatformLinux()"},
	} {
		t.Run(target.name, func(t *testing.T) {
			dir := t.TempDir()
			writeRuntimeFixture(t, filepath.Join(dir, "go.mod"), "module example.com/platform\n\ngo 1.22\n")
			writeRuntimeFixture(t, filepath.Join(dir, "application.go"), issue475RootSource)
			writeRuntimeFixture(t, filepath.Join(dir, "platform_linux.go"), issue475LinuxSource)
			writeRuntimeFixture(t, filepath.Join(dir, "platform_windows.go"), issue475WindowsSource)

			parseOptions := &parsers.ParseOptions{Recursive: true, GOOS: target.goos, GOARCH: "amd64"}
			if err := GenerateWithFS(os.DirFS(dir), &OSFileWriter{}, dir, "", "commentv1", parseOptions, false, false, nil, false, false, "", "", ""); err != nil {
				t.Fatalf("GenerateWithFS: %v", err)
			}
			generatedPath := filepath.Join(dir, "cmd", "platform", "platform.go")
			generated, err := os.ReadFile(generatedPath)
			if err != nil {
				t.Fatalf("read generated command: %v", err)
			}
			if !strings.Contains(string(generated), target.wantCall) || strings.Contains(string(generated), target.avoidCall) {
				t.Fatalf("target %s generated the wrong action:\n%s", target.name, generated)
			}

			before := append([]byte(nil), generated...)
			if err := GenerateWithFS(os.DirFS(dir), &OSFileWriter{}, dir, "", "commentv1", parseOptions, false, false, nil, false, false, "", "", ""); err != nil {
				t.Fatalf("repeat GenerateWithFS: %v", err)
			}
			after, err := os.ReadFile(generatedPath)
			if err != nil {
				t.Fatalf("read repeated generated command: %v", err)
			}
			if string(before) != string(after) {
				t.Fatalf("target %s generation was not deterministic", target.name)
			}

			build := exec.Command("go", "build", "./...")
			build.Dir = dir
			build.Env = append(os.Environ(), "GOOS="+target.goos, "GOARCH=amd64")
			if output, err := build.CombinedOutput(); err != nil {
				t.Fatalf("cross-build target %s: %v\n%s", target.name, err, output)
			}
		})
	}
}

func TestGenerate_GoVersionCompatibility(t *testing.T) {
	for _, tt := range []struct {
		name       string
		goVersion  string
		wantAny    bool
		wantSlices bool
		wantErr    string
	}{
		{name: "minimum supported", goVersion: "1.16", wantAny: false, wantSlices: false},
		{name: "pre any", goVersion: "1.17", wantAny: false, wantSlices: false},
		{name: "any", goVersion: "1.18", wantAny: true, wantSlices: false},
		{name: "slices", goVersion: "1.21", wantAny: true, wantSlices: true},
		{name: "unsupported", goVersion: "1.15", wantErr: "generated applications require Go 1.16"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			input := fstest.MapFS{
				"go.mod": &fstest.MapFile{Data: []byte("module example.com/app\n\ngo " + tt.goVersion + "\n")},
				"app.go": &fstest.MapFile{Data: []byte("package app\n// Root is a subcommand `app`\nfunc Root() {}\n")},
			}
			writer := NewCollectingFileWriter()
			err := GenerateWithFS(input, writer, ".", "", "commentv1", nil, false, false, nil, false, false, "", "", "")
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("GenerateWithFS error = %v, want %q", err, tt.wantErr)
				}
				if len(writer.Files) != 0 {
					t.Fatalf("unsupported target wrote files: %v", writer.Files)
				}
				return
			}
			if err != nil {
				t.Fatalf("GenerateWithFS: %v", err)
			}
			root := string(mustGeneratedFile(t, writer, "cmd/app/root.go"))
			if strings.Contains(root, "data any") != tt.wantAny {
				t.Fatalf("Go %s any output mismatch:\n%s", tt.goVersion, root)
			}
			if strings.Contains(root, "slices.Contains") != tt.wantSlices {
				t.Fatalf("Go %s slices output mismatch:\n%s", tt.goVersion, root)
			}
			if !tt.wantSlices && strings.Contains(root, "\"slices\"") {
				t.Fatalf("Go %s unexpectedly imports slices:\n%s", tt.goVersion, root)
			}
		})
	}
}

func TestGenerate_RuntimeRequirements(t *testing.T) {
	dir := t.TempDir()
	writeRuntimeFixture(t, filepath.Join(dir, "go.mod"), "module example.com/e2e\n\ngo 1.22\n")
	writeRuntimeFixture(t, filepath.Join(dir, "app.go"), issueRuntimeSource)
	writeRuntimeFixture(t, filepath.Join(dir, "parserpkg", "parser.go"), issueRuntimeParserSource)

	if err := Generate(dir, "", "commentv1", nil, true, true, false, nil, false, false, "", "", ""); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	generatedChild, err := os.ReadFile(filepath.Join(dir, "cmd", "app", "parent_child.go"))
	if err != nil {
		t.Fatalf("read generated child command: %v", err)
	}
	assertIssue268GeneratedChild(t, string(generatedChild))
	writeRuntimeFixture(t, filepath.Join(dir, "cmd", "app", "runtime_test.go"), issueRuntimeTestSource)

	cmd := exec.Command("go", "test", "./...")

	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if err != nil {
		generatedTest, readErr := os.ReadFile(filepath.Join(dir, "cmd", "app", "runtime_test.go"))
		if readErr != nil {
			t.Fatalf("generated module tests failed: %v\n%s", err, output)
		}
		t.Fatalf("generated module tests failed: %v\n%s\nGenerated test:\n%s", err, output, generatedTest)
	}
}

func assertIssue268GeneratedChild(t *testing.T, source string) {
	t.Helper()
	start := strings.Index(source, "type ParentChild struct {")
	if start == -1 {
		t.Fatalf("generated child struct missing:\n%s", source)
	}
	end := strings.Index(source[start:], "\n}\n")
	if end == -1 {
		t.Fatalf("generated child struct is not terminated:\n%s", source[start:])
	}
	structSource := source[start : start+end+3]
	for _, expected := range []string{"*Parent", "Child(c.dir, c.sameDir,"} {
		if !strings.Contains(source, expected) {
			t.Errorf("generated child missing %q:\n%s", expected, source)
		}
	}
	for _, unexpected := range []string{"\n\td string", "\n\tsameDir string"} {
		if strings.Contains(structSource, unexpected) {
			t.Errorf("generated child has inherited local field %q:\n%s", unexpected, structSource)
		}
	}
	for _, unexpected := range []string{"case \"dir\":", "case \"same-dir\":", "&v.d, \"dir\"", "&v.sameDir, \"same-dir\""} {
		if strings.Contains(source, unexpected) {
			t.Errorf("generated child registers inherited flag %q:\n%s", unexpected, source)
		}
	}
}

func TestGenerate_AliasedIOCompiles(t *testing.T) {
	dir := t.TempDir()
	writeRuntimeFixture(t, filepath.Join(dir, "go.mod"), "module example.com/aliasio\n\ngo 1.22\n")
	writeRuntimeFixture(t, filepath.Join(dir, "app", "app.go"), aliasIOSource)

	if err := Generate(dir, "", "commentv1", nil, true, true, false, nil, false, false, "", "", ""); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	generatedPath := filepath.Join(dir, "cmd", "aliasio", "run.go")
	generated, err := os.ReadFile(generatedPath)
	if err != nil {
		t.Fatalf("read generated command: %v", err)
	}
	generatedSource := string(generated)
	if got := strings.Count(generatedSource, `"io"`); got != 1 {
		t.Fatalf("io import count = %d, want 1\n%s", got, generatedSource)
	}
	for _, typeName := range []string{"io.Reader", "io.Writer", "io.ReadCloser", "io.WriteCloser"} {
		if !strings.Contains(generatedSource, typeName) {
			t.Errorf("generated source missing %s\n%s", typeName, generatedSource)
		}
	}

	cmd := exec.Command("go", "test", "./...")
	cmd.Dir = dir
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generated aliased module did not compile: %v\n%s", err, output)
	}
}

func TestGenerate_AliasedRootIOCompiles(t *testing.T) {
	dir := t.TempDir()
	writeRuntimeFixture(t, filepath.Join(dir, "go.mod"), "module example.com/aliasroot\n\ngo 1.22\n")
	writeRuntimeFixture(t, filepath.Join(dir, "app", "app.go"), aliasRootIOSource)

	if err := Generate(dir, "", "commentv1", nil, true, true, false, nil, false, false, "", "", ""); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	generatedPath := filepath.Join(dir, "cmd", "aliasroot", "root.go")
	generated, err := os.ReadFile(generatedPath)
	if err != nil {
		t.Fatalf("read generated root command: %v", err)
	}
	generatedSource := string(generated)
	if got := strings.Count(generatedSource, `"io"`); got != 1 {
		t.Fatalf("root io import count = %d, want 1\n%s", got, generatedSource)
	}
	if strings.Contains(generatedSource, `stream "io"`) {
		t.Fatalf("root command retained conflicting io alias\n%s", generatedSource)
	}
	for _, typeName := range []string{"io.Reader", "io.Writer"} {
		if !strings.Contains(generatedSource, typeName) {
			t.Errorf("generated root source missing %s\n%s", typeName, generatedSource)
		}
	}

	cmd := exec.Command("go", "test", "./...")
	cmd.Dir = dir
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generated aliased root module did not compile: %v\n%s", err, output)
	}
}

func writeRuntimeFixture(t *testing.T, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatalf("create %q parent: %v", name, err)
	}
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		t.Fatalf("write %q: %v", name, err)
	}
}

func TestGenerate_ReplaceTemplates(t *testing.T) {
	fsys := fstest.MapFS{
		"go.mod":              &fstest.MapFile{Data: []byte("module example.com/test\n\ngo 1.22\n")},
		"main.go":             &fstest.MapFile{Data: []byte("package main\n// Root is a subcommand `app` -- Custom App\nfunc Root() {}\n")},
		"custom_usage.gotmpl": &fstest.MapFile{Data: []byte("OVERRIDDEN USAGE FOR {{.FullUsageString}}")},
	}

	writer := NewCollectingFileWriter()
	err := GenerateWithFS(fsys, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, []string{"usage=custom_usage.gotmpl"}, false, false, "", "", "", fsys)
	if err != nil {
		t.Fatalf("GenerateWithFS with replaceTemplates failed: %v", err)
	}

	usageContent, ok := writer.Files["cmd/app/templates/app_usage.txt"]
	if !ok {
		t.Fatalf("Expected cmd/app/templates/app_usage.txt to be generated")
	}

	if string(usageContent) != "OVERRIDDEN USAGE FOR app" {
		t.Errorf("Expected 'OVERRIDDEN USAGE FOR app', got %q", string(usageContent))
	}
}

func TestCollectingFileWriter_ReadDir(t *testing.T) {
	writer := NewCollectingFileWriter()

	_ = writer.WriteFile(filepath.Join("dir", "file1.txt"), []byte("content1"), 0o644)
	_ = writer.WriteFile(filepath.Join("dir", "file2.txt"), []byte("content2"), 0o644)
	_ = writer.WriteFile(filepath.Join("dir", "subdir", "file3.txt"), []byte("content3"), 0o644)
	_ = writer.MkdirAll(filepath.Join("dir", "emptydir"), 0o755)
	_ = writer.WriteFile("rootfile.txt", []byte("root"), 0o644)

	entries, err := writer.ReadDir("dir")
	if err != nil {
		t.Fatalf("ReadDir failed: %v", err)
	}

	if len(entries) != 4 {
		t.Fatalf("Expected 4 entries, got %d", len(entries))
	}

	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}

	expectedNames := []string{"file1.txt", "file2.txt", "subdir", "emptydir"}
	for _, expectedName := range expectedNames {
		found := false
		for _, name := range names {
			if name == expectedName {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Expected entry %q not found in %v", expectedName, names)
		}
	}
}

func TestOSFileWriter_ReadDir(t *testing.T) {
	mockFS := fstest.MapFS{
		"testdir/file1.txt": &fstest.MapFile{Data: []byte("content1")},
		"testdir/file2.txt": &fstest.MapFile{Data: []byte("content2")},
		"testdir/subdir":    &fstest.MapFile{Mode: 0o755 | os.ModeDir},
	}

	writer := &OSFileWriter{}

	entries, err := writer.ReadDir("testdir", mockFS)
	if err != nil {
		t.Fatalf("ReadDir failed: %v", err)
	}

	if len(entries) != 3 {
		t.Fatalf("Expected 3 entries, got %d", len(entries))
	}

	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}

	expectedNames := []string{"file1.txt", "file2.txt", "subdir"}
	for _, expectedName := range expectedNames {
		found := false
		for _, name := range names {
			if name == expectedName {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Expected entry %q not found in %v", expectedName, names)
		}
	}
}

func TestGenerate_DefaultExpressions(t *testing.T) {
	fsys := fstest.MapFS{
		"go.mod":  &fstest.MapFile{Data: []byte("module example.com/test\n\ngo 1.22\n")},
		"main.go": &fstest.MapFile{Data: []byte("package main\n// Root is a subcommand `app`\n// Flags:\n//   cores: (default: runtime.NumCPU())\n//   limit: (default: math.MaxInt32)\nfunc Root(cores int, limit int) {}\n")},
	}

	writer := NewCollectingFileWriter()
	err := GenerateWithFS(fsys, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "")
	if err != nil {
		t.Fatalf("GenerateWithFS failed: %v", err)
	}

	content, ok := writer.Files["cmd/app/root.go"]
	if !ok {
		t.Fatalf("root.go not generated")
	}

	s := string(content)
	if !strings.Contains(s, "\"runtime\"") {
		t.Errorf("Missing import for runtime")
	}
	if !strings.Contains(s, "\"math\"") {
		t.Errorf("Missing import for math")
	}
	if !strings.Contains(s, "runtime.NumCPU()") {
		t.Errorf("Missing assignment for cores expression: %s", s)
	}
	if !strings.Contains(s, "math.MaxInt32") {
		t.Errorf("Missing assignment for limit expression: %s", s)
	}
}

//go:embed templates/testdata/runtime/issue483_presence.txtar
var constructorPresenceFixture []byte

func TestGenerateConstructorFlagPresence(t *testing.T) {
	input, expected := splitInputExpected(txtar.Parse(constructorPresenceFixture))
	var invocations []struct {
		Args       []string
		Stdout     string
		Stderr     json.RawMessage
		StderrFile string
		Status     int
	}
	if err := json.Unmarshal(expected["invocations.json"].Data, &invocations); err != nil {
		t.Fatal(err)
	}
	for _, backend := range []string{"gnu", "go-flag"} {
		t.Run(backend, func(t *testing.T) {
			generate := func() map[string][]byte {
				writer := NewCollectingFileWriter()
				if err := GenerateWithFS(input, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{CLIParser: backend}); err != nil {
					t.Fatal(err)
				}
				return writer.Files
			}
			files := generate()
			if !reflect.DeepEqual(files, generate()) {
				t.Fatal("nondeterministic generation")
			}
			if backend == "gnu" {
				if *updateGolden || os.Getenv("UPDATE_SNAPSHOTS") == "1" || os.Getenv("UPDATE_GOLDENS") == "1" {
					ar := txtar.Parse(constructorPresenceFixture)
					for i, f := range ar.Files {
						for _, name := range []string{"root.go", "child_grandchild.go"} {
							if f.Name == "expected/"+name && files["cmd/app/"+name] != nil {
								ar.Files[i].Data = files["cmd/app/"+name]
							}
						}
					}
					if err := os.WriteFile("templates/testdata/runtime/issue483_presence.txtar", txtar.Format(ar), 0644); err != nil {
						t.Fatal(err)
					}
					constructorPresenceFixture = txtar.Format(ar)
					_, expected = splitInputExpected(ar)
				}
				for _, name := range []string{"root.go", "child_grandchild.go"} {
					if !bytes.Equal(files["cmd/app/"+name], expected[name].Data) {
						t.Fatalf("generated %s differs from source-comment golden:\n%s", name, files["cmd/app/"+name])
					}
				}
			}
			// Files are materialized only for the Go compiler and process boundary.
			dir := t.TempDir()
			for name, file := range input {
				writeRuntimeFixture(t, filepath.Join(dir, name), string(file.Data))
			}
			for name, data := range files {
				writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
			}
			writeRuntimeFixture(t, filepath.Join(dir, "cmd/app/contract_test.go"), string(expected["contract_test.go"].Data))
			command := exec.Command("go", "test", "./cmd/app", "-run", "TestConstructorAndPresence")
			command.Dir = dir
			if out, err := command.CombinedOutput(); err != nil {
				t.Fatalf("typed constructor contract: %v\n%s", err, out)
			}
			binary := filepath.Join(dir, "app")
			build := exec.Command("go", "build", "-o", binary, "./cmd/app")
			build.Dir = dir
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("build: %v\n%s", err, out)
			}
			for _, invocation := range invocations {
				command := exec.Command(binary, invocation.Args...)
				command.Dir = dir
				command.Env = append(os.Environ(), "COLUMNS=80")
				var stdout, stderr bytes.Buffer
				command.Stdout, command.Stderr = &stdout, &stderr
				err := command.Run()
				status := 0
				if err != nil {
					if exit, ok := err.(*exec.ExitError); ok {
						status = exit.ExitCode()
					} else {
						t.Fatal(err)
					}
				}
				want := ""
				if invocation.StderrFile != "" {
					want = string(expected[invocation.StderrFile].Data)
				}
				if len(invocation.Stderr) > 0 {
					if err := json.Unmarshal(invocation.Stderr, &want); err != nil {
						var alternatives map[string]string
						if err := json.Unmarshal(invocation.Stderr, &alternatives); err != nil {
							t.Fatal(err)
						}
						want = alternatives[backend]
					}
				}
				got := strings.ReplaceAll(stderr.String(), binary, "app")
				if status != invocation.Status || stdout.String() != invocation.Stdout || got != want {
					t.Errorf("%v: status=%d stdout=%q stderr=%q; want status=%d stdout=%q stderr=%q", invocation.Args, status, stdout.String(), got, invocation.Status, invocation.Stdout, want)
				}
			}
		})
	}
}

func TestGenerate_ConstructorInjectedRootContext(t *testing.T) {
	dir := t.TempDir()
	writeRuntimeFixture(t, filepath.Join(dir, "go.mod"), "module example.com/contextapp\n\ngo 1.22\n")
	writeRuntimeFixture(t, filepath.Join(dir, "application.go"), issue483RootContextSource)
	writeRuntimeFixture(t, filepath.Join(dir, "buildinfo", "buildinfo.go"), `package buildinfo

type BuildInfo struct { Version string }
`)

	if err := Generate(dir, "", "commentv1", nil, true, true, false, nil, false, false, "", "", ""); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	rootSource, err := os.ReadFile(filepath.Join(dir, "cmd", "contextapp", "root.go"))
	if err != nil {
		t.Fatalf("read generated root: %v", err)
	}
	for _, want := range []string{
		`"example.com/contextapp/buildinfo"`,
		"buildInfo buildinfo.BuildInfo",
		"func NewRootWithContext(name, version, commit, date string, buildInfo buildinfo.BuildInfo)",
		"buildInfo: buildInfo,",
	} {
		if !strings.Contains(string(rootSource), want) {
			t.Errorf("generated root missing %q:\n%s", want, rootSource)
		}
	}
	childSource, err := os.ReadFile(filepath.Join(dir, "cmd", "contextapp", "child.go"))
	if err != nil {
		t.Fatalf("read generated child: %v", err)
	}
	if strings.Contains(string(childSource), "\n\tbuildInfo buildinfo.BuildInfo\n") {
		t.Fatalf("child redeclared root context:\n%s", childSource)
	}

	writeRuntimeFixture(t, filepath.Join(dir, "cmd", "contextapp", "context_test.go"), `package main

import (
    "testing"
    "example.com/contextapp/buildinfo"
)

func TestConstructorContextIsInherited(t *testing.T) {
    context := buildinfo.BuildInfo{Version: "v1"}
    root, err := NewRootWithContext("contextapp", "", "", "", context)
    if err != nil { t.Fatal(err) }
    if root.buildInfo != context { t.Fatalf("root context = %#v", root.buildInfo) }
    if err := root.Execute([]string{"child"}); err != nil { t.Fatalf("child: %v", err) }
    if err := root.Execute([]string{"child", "grandchild"}); err != nil { t.Fatalf("grandchild: %v", err) }
}
`)

	compile := exec.Command("go", "test", "./...")
	compile.Dir = dir
	if output, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("generated root-context module failed: %v\n%s", err, output)
	}

	mainSource := `package main

import (
	"fmt"
	"os"

	"example.com/contextapp/buildinfo"
)

func main() {
	root, err := NewRootWithContext("contextapp", "1.0.0", "abc", "2026-10-29", buildinfo.BuildInfo{Version: "v1"})
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to initialize: %v\n", err)
		os.Exit(1)
	}
	if err := root.Execute(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "failed: %v\n", err)
		os.Exit(1)
	}
}
`
	if err := os.WriteFile(filepath.Join(dir, "cmd", "contextapp", "main.go"), []byte(mainSource), 0644); err != nil {
		t.Fatalf("write main: %v", err)
	}
	binPath := filepath.Join(dir, "contextapp")
	buildCmd := exec.Command("go", "build", "-o", binPath, "./cmd/contextapp")
	buildCmd.Dir = dir
	if output, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build executable failed: %v\n%s", err, output)
	}
	for _, args := range [][]string{
		{"child"},
		{"child", "grandchild"},
	} {
		cmd := exec.Command(binPath, args...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("run %v failed: %v\n%s", args, err, output)
		}
	}
}

func TestGenerate_ImportableDispatcherRejectsUnimportablePackage(t *testing.T) {
	writer := NewCollectingFileWriter()
	err := GenerateWithFS(fstest.MapFS{
		"go.mod": &fstest.MapFile{Data: []byte("module example.com/app\n\ngo 1.22\n")},
		"app.go": &fstest.MapFile{Data: []byte("package app\n// Root is a subcommand `app`\nfunc Root() {}\n")},
	}, writer, ".", "", "commentv1", nil, false, false, nil, false, false, "", "", "", GenerateOptions{DispatcherPackage: "main"})
	if err == nil || !strings.Contains(err.Error(), "dispatcher package") {
		t.Fatalf("invalid dispatcher package error = %v", err)
	}
}

func TestGenerate_ImportIdentifierPlanCompilesCollidingRootAndSubcommand(t *testing.T) {
	dir := t.TempDir()
	writeRuntimeFixture(t, filepath.Join(dir, "go.mod"), "module example.com/importplan\n\ngo 1.22\n")
	writeRuntimeFixture(t, filepath.Join(dir, "app.go"), issue456ImportsSource)
	writeRuntimeFixture(t, filepath.Join(dir, "deps", "flag", "flag.go"), `package flag

type Value string

const Count = 1

func Parse(value string) (Value, error) { return Value(value), nil }
`)
	writeRuntimeFixture(t, filepath.Join(dir, "deps", "first", "shared", "shared.go"), "package shared\n\nfunc Parse(value string) (string, error) { return value, nil }\n")
	writeRuntimeFixture(t, filepath.Join(dir, "deps", "second", "shared", "shared.go"), "package shared\n\nfunc Parse(value string) (string, error) { return value, nil }\nfunc Generate() (string, error) { return \"generated\", nil }\n")

	if err := Generate(dir, "", "commentv1", nil, true, true, false, nil, false, false, "", "", ""); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	rootSource, err := os.ReadFile(filepath.Join(dir, "cmd", "plan", "root.go"))
	if err != nil {
		t.Fatalf("read generated root: %v", err)
	}
	for _, want := range []string{`pkg_os "example.com/importplan"`, "pkg_os.Root", `pkg_flag "example.com/importplan/deps/flag"`, "pkg_flag.Count"} {
		if !strings.Contains(string(rootSource), want) {
			t.Errorf("generated root missing %q:\n%s", want, rootSource)
		}
	}
	if strings.Contains(string(rootSource), "flag.Count") && !strings.Contains(string(rootSource), "pkg_flag.Count") {
		t.Fatalf("root action did not use the planned alias:\n%s", rootSource)
	}

	serveSource, err := os.ReadFile(filepath.Join(dir, "cmd", "plan", "serve.go"))
	if err != nil {
		t.Fatalf("read generated subcommand: %v", err)
	}
	for _, want := range []string{
		`pkg_flag "example.com/importplan/deps/flag"`, "pkg_flag.Value", "pkg_flag.Parse(value)",
		`"example.com/importplan/deps/first/shared"`, "shared.Parse(value)",
		`shared_2 "example.com/importplan/deps/second/shared"`, "shared_2.Parse(value)", "shared_2.Generate()", "pkg_os.Serve",
	} {
		if !strings.Contains(string(serveSource), want) {
			t.Errorf("generated subcommand missing %q:\n%s", want, serveSource)
		}
	}

	command := exec.Command("go", "test", "-run=^$", "./...")
	command.Dir = dir
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("generated module with colliding imports did not compile: %v\n%s", err, output)
	}
}

func TestDeduplicateAndSortImportsPlansDeterministicUniqueIdentifiers(t *testing.T) {
	plan := deduplicateAndSortImports([]templateImport{
		{Path: "example.com/a/shared"},
		{Path: "example.com/b/shared"},
		{Path: "example.com/external/flag", Alias: "flag"},
		{Path: "flag"},
		{Path: "os"},
	})
	identifiers := importIdentifiers(plan)
	for importPath, want := range map[string]string{
		"flag":                      "flag",
		"os":                        "os",
		"example.com/a/shared":      "shared",
		"example.com/b/shared":      "shared_2",
		"example.com/external/flag": "pkg_flag",
	} {
		if got := identifiers[importPath]; got != want {
			t.Errorf("identifier for %s = %q, want %q", importPath, got, want)
		}
	}
	if repeated := importIdentifiers(deduplicateAndSortImports([]templateImport{
		{Path: "os"}, {Path: "example.com/b/shared"}, {Path: "flag"}, {Path: "example.com/external/flag", Alias: "flag"}, {Path: "example.com/a/shared"},
	})); !reflect.DeepEqual(identifiers, repeated) {
		t.Fatalf("plan changed with input order:\nfirst: %#v\nsecond: %#v", identifiers, repeated)
	}
}

func TestGenerate_ImplicitNestedCommandPathsProduceOneExecutable(t *testing.T) {
	dir := t.TempDir()
	writeRuntimeFixture(t, filepath.Join(dir, "go.mod"), "module example.com/gogenmux\n\ngo 1.22\n")
	writeRuntimeFixture(t, filepath.Join(dir, "commands.go"), issue478NestedCommandsSource)

	generate := func() {
		t.Helper()
		if err := Generate(dir, "", "commentv1", nil, true, true, false, nil, false, false, "", "", ""); err != nil {
			t.Fatalf("Generate failed: %v", err)
		}
	}
	generate()
	if _, err := os.Stat(filepath.Join(dir, "cmd", "gogenmux")); err != nil {
		t.Fatalf("single generated executable tree is missing: %v", err)
	}
	for _, unexpected := range []string{"generate", "inspect", "validate", "show"} {
		if _, err := os.Stat(filepath.Join(dir, "cmd", unexpected)); !os.IsNotExist(err) {
			t.Fatalf("generated a separate %q executable tree", unexpected)
		}
	}

	compile := exec.Command("go", "test", "-run=^$", "./...")
	compile.Dir = dir
	if output, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("generated nested module did not compile: %v\n%s", err, output)
	}
	run := func(args ...string) string {
		t.Helper()
		command := exec.Command("go", append([]string{"run", "./cmd/gogenmux"}, args...)...)
		command.Dir = dir
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("run %v: %v\n%s", args, err, output)
		}
		return string(output)
	}
	for _, scenario := range []struct {
		args []string
		want string
	}{
		{args: []string{"generate", "--name", "Ada"}, want: "generate:Ada"},
		{args: []string{"inspect", "README.md"}, want: "inspect:README.md"},
		{args: []string{"validate", "--strict"}, want: "validate:true"},
		{args: []string{"config", "show", "--format", "json"}, want: "show:json"},
		{args: []string{"help"}, want: "gogenmux <subcommand>"},
	} {
		if output := run(scenario.args...); !strings.Contains(output, scenario.want) {
			t.Errorf("run %v output = %q, want %q", scenario.args, output, scenario.want)
		}
	}

	first, err := os.ReadFile(filepath.Join(dir, "cmd", "gogenmux", "root.go"))
	if err != nil {
		t.Fatalf("read first generated root: %v", err)
	}
	generate()
	second, err := os.ReadFile(filepath.Join(dir, "cmd", "gogenmux", "root.go"))
	if err != nil {
		t.Fatalf("read repeated generated root: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("repeat implicit nested generation changed root.go")
	}
}

func TestGenerate_Clean(t *testing.T) {
	dir := t.TempDir()
	writeRuntimeFixture(t, filepath.Join(dir, "go.mod"), "module example.com/cleantest\n\ngo 1.22\n")
	writeRuntimeFixture(t, filepath.Join(dir, "app.go"), issueRuntimeSource)
	writeRuntimeFixture(t, filepath.Join(dir, "parserpkg", "parser.go"), issueRuntimeParserSource)

	if err := Generate(dir, "", "commentv1", nil, true, true, false, nil, false, false, "", "", ""); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	customFile := filepath.Join(dir, "cmd", "app", "custom.go")
	writeRuntimeFixture(t, customFile, "package app\n// Custom user file\n")

	if err := Generate(dir, "", "commentv1", nil, true, true, true, nil, false, false, "", "", ""); err != nil {
		t.Fatalf("Generate with clean failed: %v", err)
	}

	if _, err := os.Stat(customFile); os.IsNotExist(err) {
		t.Errorf("Custom user file custom.go was deleted by --clean!")
	}

	generatedFile := filepath.Join(dir, "cmd", "app", "main.go")
	if _, err := os.Stat(generatedFile); os.IsNotExist(err) {
		t.Errorf("Generated main.go was not created after clean")
	}
}

func TestGetProvenance(t *testing.T) {
	t.Setenv("SOURCE_DATE_EPOCH", "1234567890")

	prov := GetProvenance([]string{"usage=foo.txt"}, true, true, "", "", "")
	if prov.Timestamp != "1234567890" {
		t.Errorf("Expected Timestamp 1234567890, got %s", prov.Timestamp)
	}
	if prov.TemplateID != "usage=foo.txt" {
		t.Errorf("Expected TemplateID usage=foo.txt, got %s", prov.TemplateID)
	}
}

func TestGetProvenanceExtensive(t *testing.T) {
	t.Setenv("SOURCE_DATE_EPOCH", "")
	prov := GetProvenance(nil, false, false, "", "", "")
	if prov.ProjectCommit != "" || prov.Timestamp != "" || prov.ReplacedTemplates {
		t.Errorf("Unexpected default provenance values: %+v", prov)
	}

	prov = GetProvenance(nil, false, true, "", "", "")
	if prov.Timestamp == "" {
		t.Error("Expected timestamp to be generated")
	}

	t.Setenv("SOURCE_DATE_EPOCH", "987654321")
	prov = GetProvenance(nil, false, false, "", "", "")
	if prov.Timestamp != "987654321" {
		t.Errorf("Expected 987654321, got %v", prov.Timestamp)
	}

	prov = GetProvenance([]string{"a=b", "c=d"}, false, false, "", "", "")
	if !prov.ReplacedTemplates {
		t.Error("Expected replaced templates to be true")
	}
	if prov.TemplateID != "a=b,c=d" {
		t.Errorf("Expected template ID to be a=b,c=d, got %v", prov.TemplateID)
	}
}

func TestResolveCLIParser(t *testing.T) {
	tests := []struct {
		name     string
		local    string
		fallback string
		want     string
		wantErr  bool
	}{
		{name: "implicit default", want: "gnu"},
		{name: "generator default go flag", fallback: "go-flag", want: "go-flag"},
		{name: "explicit gnu overrides unsupported generator default", local: "gnu", fallback: "go-flag", want: "gnu"},
		{name: "explicit go flag", local: "go-flag", fallback: "gnu", want: "go-flag"},
		{name: "plus minus", local: "plus-minus", want: "plus-minus"},
		{name: "unknown", local: "unknown", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveCLIParser(tt.local, tt.fallback)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("resolveCLIParser(%q, %q) unexpectedly succeeded with %q", tt.local, tt.fallback, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveCLIParser(%q, %q): %v", tt.local, tt.fallback, err)
			}
			if got != tt.want {
				t.Fatalf("resolveCLIParser(%q, %q) = %q, want %q", tt.local, tt.fallback, got, tt.want)
			}
		})
	}
}

func TestResolveCLIParsers(t *testing.T) {
	root := &model.Command{MainCmdName: "app"}
	legacy := &model.SubCommand{Command: root, SubCommandName: "legacy", CLIParser: "go-flag"}
	legacyImport := &model.SubCommand{Command: root, Parent: legacy, SubCommandName: "import"}
	modern := &model.SubCommand{Command: root, SubCommandName: "modern"}
	gnuOverride := &model.SubCommand{Command: root, Parent: legacy, SubCommandName: "gnu-again", CLIParser: "gnu"}
	plusMinus := &model.SubCommand{Command: root, SubCommandName: "toggle", CLIParser: "plus-minus"}
	plusMinusChild := &model.SubCommand{Command: root, Parent: plusMinus, SubCommandName: "inherited"}
	legacy.SubCommands = []*model.SubCommand{legacyImport, gnuOverride}
	plusMinus.SubCommands = []*model.SubCommand{plusMinusChild}
	root.SubCommands = []*model.SubCommand{modern, legacy, plusMinus}

	if err := resolveCLIParsers([]*model.Command{root}, "gnu"); err != nil {
		t.Fatalf("resolveCLIParsers: %v", err)
	}

	checks := []struct {
		name string
		got  string
		want string
	}{
		{name: "root", got: root.ResolvedCLIParser, want: "gnu"},
		{name: "modern inherits root", got: modern.ResolvedCLIParser, want: "gnu"},
		{name: "legacy override", got: legacy.ResolvedCLIParser, want: "go-flag"},
		{name: "legacy child inherits nearest", got: legacyImport.ResolvedCLIParser, want: "go-flag"},
		{name: "descendant overrides back", got: gnuOverride.ResolvedCLIParser, want: "gnu"},
		{name: "plus minus override", got: plusMinus.ResolvedCLIParser, want: "plus-minus"},
		{name: "plus minus descendant inherits nearest", got: plusMinusChild.ResolvedCLIParser, want: "plus-minus"},
	}

	for _, check := range checks {
		if check.got != check.want {
			t.Errorf("%s resolved parser = %q, want %q", check.name, check.got, check.want)
		}
	}
}

func TestGenerateWithFSSucceedsImplementedCLIParser(t *testing.T) {
	tests := []struct {
		name         string
		comment      string
		cliParser    string
		expectParser string
		ops          []any
	}{
		{
			name:         "generation default empty, implicit gnu",
			cliParser:    "",
			expectParser: "cli_parser_gnu",
		},
		{
			name:         "generation default explicit go-flag",
			cliParser:    "go-flag",
			expectParser: "cli_parser_go-flag",
		},
		{
			name:         "command metadata",
			cliParser:    "gnu",
			comment:      "// CLI-Parser: go-flag\n",
			expectParser: "cli_parser_go-flag",
		},
		{
			name:         "generation default plus minus",
			cliParser:    "plus-minus",
			expectParser: "cli_parser_plus-minus",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := fstest.MapFS{
				"go.mod":  &fstest.MapFile{Data: []byte("module example.com/test\n\ngo 1.22\n")},
				"main.go": &fstest.MapFile{Data: []byte("package main\n\n// Root is a subcommand `app`\n" + tt.comment + "func Root() {}\n")},
			}
			writer := NewCollectingFileWriter()
			err := GenerateWithFS(input, writer, ".", "", "commentv1", nil, false, false, nil, false, false, "", "", "", append(tt.ops, GenerateOptions{CLIParser: tt.cliParser})...)
			if err != nil {
				t.Fatalf("GenerateWithFS unexpectedly failed with implemented go-flag: %v", err)
			}
			if len(writer.Files) == 0 {
				t.Fatalf("GenerateWithFS wrote %d files after accepting go-flag", len(writer.Files))
			}

			generatedContent := string(writer.Files["cmd/app/root.go"])

			if tt.expectParser == "cli_parser_go-flag" && !strings.Contains(generatedContent, "parseGoFlags(fs, args,") {
				t.Fatalf("Expected output to contain Go flag parser logic, got: \n%s", generatedContent)
			}
		})
	}
}

func TestGenerate_RootPointerParametersCompilesAndRuns(t *testing.T) {
	dir := t.TempDir()
	writeRuntimeFixture(t, filepath.Join(dir, "go.mod"), "module example.com/pointerroot\n\ngo 1.22\n")
	writeRuntimeFixture(t, filepath.Join(dir, "app", "app.go"), `package app

import "time"

// App is a subcommand `+"`pointerroot`"+`.
func App(
	strVal *string, // flag: --str
	intVal *int, // flag: --int
	int64Val *int64, // flag: --int64
	floatVal *float64, // flag: --float
	boolVal *bool, // flag: --bool
	durVal *time.Duration, // flag: --dur
) error {
	return nil
}
`)

	if err := Generate(dir, "", "commentv1", nil, true, true, false, nil, false, false, "", "", ""); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	generatedTestPath := filepath.Join(dir, "cmd", "pointerroot", "root_test.go")
	generatedTest, err := os.ReadFile(generatedTestPath)
	if err != nil {
		t.Fatalf("read generated root test: %v", err)
	}
	testSource := string(generatedTest)

	for _, expectedAssertion := range []string{
		"cmd.strVal == nil",
		"*cmd.strVal != \"test\"",
		"cmd.intVal == nil",
		"*cmd.intVal != 1",
		"cmd.int64Val == nil",
		"*cmd.int64Val != 1",
		"cmd.floatVal == nil",
		"*cmd.floatVal != 1.5",
		"cmd.boolVal == nil",
		"*cmd.boolVal != true",
		"cmd.durVal == nil",
		"*cmd.durVal != 1*time.Second",
	} {
		if !strings.Contains(testSource, expectedAssertion) {
			t.Errorf("generated test missing assertion %q\n%s", expectedAssertion, testSource)
		}
	}

	cmd := exec.Command("go", "test", "-v", "./...")
	cmd.Dir = dir
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generated pointer root module tests failed: %v\n%s\nGenerated test:\n%s", err, output, testSource)
	}
}

func TestRuntimeParserImports(t *testing.T) {
	params1 := []*model.FunctionParameter{
		{Type: "string", Name: "name"},
		{Type: "int", Name: "age"},
		{Type: "bool", Name: "verbose"},
	}
	cmd1 := &model.Command{Parameters: params1, ResolvedCLIParser: "go-flag"}

	imports1 := commandImports(cmd1, "")
	for _, imp := range append(imports1.Standard, imports1.Other...) {
		if imp.Path == "strings" || imp.Path == "strconv" {
			t.Errorf("Test 1: unexpected import %s", imp.Path)
		}
	}

	params2 := []*model.FunctionParameter{
		{Type: "*int", Name: "age"},
	}
	cmd2 := &model.Command{Parameters: params2, ResolvedCLIParser: "go-flag"}

	imports2 := commandImports(cmd2, "")
	hasStrconv2 := false
	for _, imp := range append(imports2.Standard, imports2.Other...) {
		if imp.Path == "strconv" {
			hasStrconv2 = true
		}
	}
	if !hasStrconv2 {
		t.Errorf("Test 2: expected strconv import for *int in go-flag")
	}

	params3 := []*model.FunctionParameter{
		{Type: "int", Name: "age"},
	}
	cmd3 := &model.Command{Parameters: params3, ResolvedCLIParser: "gnu"}

	imports3 := commandImports(cmd3, "")
	hasStrconv3 := false
	for _, imp := range append(imports3.Standard, imports3.Other...) {
		if imp.Path == "strconv" {
			hasStrconv3 = true
		}
	}

	if !hasStrconv3 {
		t.Errorf("Test 3: expected strconv import for int in gnu")
	}

	params4 := []*model.FunctionParameter{
		{Type: "bool", Name: "verbose"},
	}
	cmd4 := &model.Command{Parameters: params4, ResolvedCLIParser: "gnu"}

	imports4 := commandImports(cmd4, "")
	hasStrconv4 := false
	for _, imp := range append(imports4.Standard, imports4.Other...) {
		if imp.Path == "strconv" {
			hasStrconv4 = true
		}
	}
	if !hasStrconv4 {
		t.Errorf("Test 4: expected strconv import for bool in gnu")
	}
}

func generateWithOverlay(
	t *testing.T,
	source string,
	cliParser string,
	replacements []string,
	extra fstest.MapFS,
) map[string][]byte {
	t.Helper()
	fsys := fstest.MapFS{
		"go.mod":  &fstest.MapFile{Data: []byte("module example.com/test\n\ngo 1.22\n")},
		"main.go": &fstest.MapFile{Data: []byte(source)},
	}
	for k, v := range extra {
		fsys[k] = v
	}
	writer := NewCollectingFileWriter()
	err := GenerateWithFS(fsys, writer, ".", "", "commentv1", nil, false, false, replacements, false, false, "", "", "", fsys, GenerateOptions{CLIParser: cliParser})
	if err != nil {
		t.Fatalf("GenerateWithFS failed: %v", err)
	}
	return writer.Files
}

func TestReplaceCLIParserTemplate(t *testing.T) {
	t.Run("Replacing GNU does not remove Go-flag", func(t *testing.T) {
		source := "package main\n\n// Root is a subcommand `app`\nfunc Root() {}\n"
		extra := fstest.MapFS{
			"custom-gnu.gotmpl": &fstest.MapFile{Data: []byte("{{- define \"cli_parser_gnu\" }}\n// CUSTOM GNU INJECTED\n{{- end }}")},
		}

		files := generateWithOverlay(t, source, "go-flag", []string{"cli-parsers/gnu.gotmpl=custom-gnu.gotmpl"}, extra)

		content := string(files["cmd/app/root.go"])
		if !strings.Contains(content, "parseGoFlags(fs, args,") {
			t.Errorf("Expected go-flag parser logic, got:\n%s", content)
		}
	})

	t.Run("Replacing an unrelated template preserves both parser backends", func(t *testing.T) {
		source := "package main\n\n// Root is a subcommand `app`\n// CLI-Parser: gnu\nfunc Root() {}\n\n// Child is a subcommand `app child`\n// CLI-Parser: go-flag\nfunc Child() {}\n"
		extra := fstest.MapFS{
			"custom-usage.gotmpl": &fstest.MapFile{Data: []byte("{{- define \"usage\" }}\nCUSTOM USAGE\n{{- end }}")},
		}

		files := generateWithOverlay(t, source, "gnu", []string{"usage=custom-usage.gotmpl"}, extra)

		rootContent := string(files["cmd/app/root.go"])
		if !strings.Contains(rootContent, "var remainingArgs []string") {
			t.Errorf("Expected gnu parser logic in root, got:\n%s", rootContent)
		}

		childContent := string(files["cmd/app/child.go"])
		if !strings.Contains(childContent, "parseGoFlags(fs, args,") {
			t.Errorf("Expected go-flag parser logic in child, got:\n%s", childContent)
		}
	})

	t.Run("Go-flag remains selectable after unrelated overlay", func(t *testing.T) {
		source := "package main\n\n// Root is a subcommand `app`\nfunc Root() {}\n"
		extra := fstest.MapFS{
			"custom-usage.gotmpl": &fstest.MapFile{Data: []byte("{{- define \"usage\" }}\nCUSTOM USAGE\n{{- end }}")},
		}

		files := generateWithOverlay(t, source, "go-flag", []string{"usage=custom-usage.gotmpl"}, extra)

		content := string(files["cmd/app/root.go"])
		if !strings.Contains(content, "parseGoFlags(fs, args,") {
			t.Errorf("Expected go-flag parser logic, got:\n%s", content)
		}
	})
}

func TestGenerate_GoFlagRuntimeFeatures(t *testing.T) {
	dir := t.TempDir()

	writeRuntimeFixture(t, filepath.Join(dir, "go.mod"), "module example.com/gff\n\ngo 1.22\n")

	const tick = "\x60"
	appCode := "package app\n\nimport (\n\t\"errors\"\n\t\"fmt\"\n\t\"io\"\n\t\"strings\"\n\t\"time\"\n)\n\n// Root is a subcommand " + tick + "app" + tick + "\n// CLI-Parser: go-flag\n// Flags:\n//\treq: (required)\n//\tdefVal: (default: \"default_str\")\n//\tnum: \n//\tdur: \n//\tptr: \n//\tslc: \n//\tmyParserVal: (parser: MyParser)\n//\tfailAction: \n//\tinputFile: \n//\toutputFile: \nfunc Root(req string, defVal string, num int, dur time.Duration, ptr *string, slc []string, myParserVal string, failAction bool, inputFile io.Reader, outputFile io.Writer) error {\n\tif failAction {\n\t\treturn GenerateActionError\n\t}\n\n\tfmt.Printf(\"req=%s\\n\", req)\n\tfmt.Printf(\"defVal=%s\\n\", defVal)\n\tfmt.Printf(\"num=%d\\n\", num)\n\tfmt.Printf(\"dur=%v\\n\", dur)\n\n\tif ptr != nil {\n\t\tfmt.Printf(\"ptr=%s\\n\", *ptr)\n\t} else {\n\t\tfmt.Printf(\"ptr=<nil>\\n\")\n\t}\n\n\tfmt.Printf(\"slc=%v\\n\", slc)\n\n\tif myParserVal != \"\" {\n\t\tcontent := myParserVal\n\t\tfmt.Printf(\"myParserVal=%s\\n\", content)\n\t} else {\n\t\tfmt.Printf(\"myParserVal=<empty>\\n\")\n\t}\n\n\tif inputFile != nil {\n\t\tcontent, _ := io.ReadAll(inputFile)\n\t\tfmt.Printf(\"inputFile=%s\\n\", strings.TrimSpace(string(content)))\n\t}\n\n\tif outputFile != nil {\n\t\toutputFile.Write([]byte(\"written_data\"))\n\t}\n\n\treturn nil\n}\n\n// Child is a subcommand " + tick + "app child" + tick + "\n// CLI-Parser: gnu\n// Flags:\n//\treq: (from parent)\nfunc Child(parentReq string, slc []string) error {\n\tfmt.Printf(\"child_req=%s\\n\", parentReq)\n\tfmt.Printf(\"child_slc=%v\\n\", slc)\n\treturn nil\n}\n\nfunc MyParser(val string) (string, error) {\n\tif val == \"fail_reader\" {\n\t\treturn \"\", errors.New(\"parser error\")\n\t}\n\tif val == \"\" {\n\t\treturn \"\", nil\n\t}\n\treturn \"PREFIX_\" + val, nil\n}\n\nvar GenerateActionError = errors.New(\"action sentinel error\")\n"

	writeRuntimeFixture(t, filepath.Join(dir, "app.go"), appCode)

	if err := GenerateCLI(dir, "", "commentv1", "go-flag", nil, true, true, false, nil, false, false, "", "", ""); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	binPath := filepath.Join(dir, "testbin")
	cmdBuild := exec.Command("go", "build", "-o", binPath, "./cmd/app")
	cmdBuild.Dir = dir
	if out, err := cmdBuild.CombinedOutput(); err != nil {
		t.Fatalf("Build failed: %v\nOutput: %s", err, string(out))
	}

	runTest := func(name string, args []string, expectFail bool, expectStdout, expectStderr string) {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command(binPath, args...)
			cmd.Dir = dir
			var outBuf, errBuf strings.Builder
			cmd.Stdout = &outBuf
			cmd.Stderr = &errBuf

			err := cmd.Run()

			if expectFail && err == nil {
				t.Fatalf("Expected failure but succeeded. Stdout: %s\nStderr: %s", outBuf.String(), errBuf.String())
			}
			if !expectFail && err != nil {
				t.Fatalf("Expected success but failed: %v\nStdout: %s\nStderr: %s", err, outBuf.String(), errBuf.String())
			}

			if expectStdout != "" && !strings.Contains(outBuf.String(), expectStdout) {
				t.Errorf("Expected stdout to contain %q, got %q", expectStdout, outBuf.String())
			}
			if expectStderr != "" && !strings.Contains(errBuf.String(), expectStderr) {
				t.Errorf("Expected stderr to contain %q, got %q", expectStderr, errBuf.String())
			}
		})
	}

	inputFile := filepath.Join(dir, "in.txt")
	_ = os.WriteFile(inputFile, []byte("hello file"), 0644)
	outputFile := filepath.Join(dir, "out.txt")

	runTest("required omitted", []string{}, true, "", "required flag --req not provided")
	runTest("required supplied", []string{"-req", "provided"}, false, "req=provided", "")
	runTest("non-zero default", []string{"-req", "provided"}, false, "defVal=default_str", "")
	runTest("numeric/duration scalar", []string{"-req", "provided", "-num", "10", "-dur", "1h"}, false, "num=10\ndur=1h0m0s", "")
	runTest("pointer", []string{"-req", "provided", "-ptr", "pointed"}, false, "ptr=pointed", "")
	runTest("pointer omitted", []string{"-req", "provided"}, false, "ptr=<nil>", "")
	runTest("slice/repeated flag", []string{"-req", "provided", "-slc", "a", "-slc", "b"}, false, "slc=[a b]", "")
	runTest("custom parser success", []string{"-req", "provided", "-my-parser-val", "mydata"}, false, "myParserVal=PREFIX_mydata", "")
	runTest("custom parser failure", []string{"-req", "provided", "-my-parser-val", "fail_reader"}, true, "", "parser error")
	runTest("explicit input file path", []string{"-req", "provided", "-input-file", inputFile}, false, "inputFile=hello file", "")
	runTest("input open failure", []string{"-req", "provided", "-input-file", "non_existent.txt"}, true, "", "non_existent.txt")
	runTest("explicit output file path", []string{"-req", "provided", "-output-file", outputFile}, false, "", "")

	// Verify output was written
	if data, err := os.ReadFile(outputFile); err != nil || string(data) != "written_data" {
		t.Errorf("Expected written_data to outputFile, got data=%s, err=%v", string(data), err)
	}

	runTest("action error propagation", []string{"-req", "provided", "-fail-action=true"}, true, "", "action sentinel error")
	runTest("mixed boundary", []string{"-req", "parent", "child", "--slc=c"}, false, "child_req=parent\nchild_slc=[c]", "")
}

func TestLegacyBooleanValues(t *testing.T) {
	const source = `package app
import "fmt"

// Root is a subcommand ` + "`app`" + `.
// Flags:
//
//	authors: (legacy bool values) --gentoo-authors --generated-ebuild-gentoo-authors Authors
func Root(authors []bool) { fmt.Printf("root=%v\n",authors) }

// Workflows is a subcommand ` + "`app generate workflows`" + `.
// Flags:
//
//	authors: (from parent)
//	localAuthors: (legacy bool values) --gentoo-authors --generated-ebuild-gentoo-authors Local authors
//	scalar: (legacy bool values) --scalar Scalar
//	pointer: (legacy bool values) --pointer Pointer
//	pointers: (legacy bool values) --pointers Pointers
//	ordinary: --ordinary Ordinary value
//	words: ... Words
func Workflows(authors,localAuthors []bool, scalar bool, pointer *bool, pointers []*bool, ordinary bool, words ...string) {
	p := "nil"
	if pointer != nil { p = fmt.Sprint(*pointer) }
	var ps []bool
	for _,v:=range pointers {ps=append(ps,*v)}
	fmt.Printf("global=%v local=%v scalar=%t pointer=%s pointers=%v ordinary=%t words=%v\n",authors,localAuthors,scalar,p,ps,ordinary,words)
}

// False is a subcommand ` + "`app false`" + `.
func False() { fmt.Println("false command") }

// Mixed is a subcommand ` + "`app mixed`" + `.
// Flags:
//
//	authors: (from parent)
//	local: (legacy bool values) --local Local value
//	words: ... Words
func Mixed(authors []bool, local []bool, words ...any) { fmt.Printf("mixed=%v,%v,%v\n",authors,local,words) }
`
	input := fstest.MapFS{
		"go.mod": {Data: []byte("module example.com/legacybool\n\ngo 1.22\n")},
		"app.go": {Data: []byte(source)},
	}
	invalidWriter := NewCollectingFileWriter()
	if err := GenerateWithFS(input, invalidWriter, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{CLIParser: "gnu"}); err == nil || !strings.Contains(err.Error(), "(legacy bool values)") {
		t.Fatalf("expected unsupported backend error, got %v", err)
	}
	writer := NewCollectingFileWriter()
	if err := GenerateWithFS(input, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{CLIParser: "go-flag"}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, file := range input {
		writeRuntimeFixture(t, filepath.Join(dir, name), string(file.Data))
	}
	for name, data := range writer.Files {
		writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
	}
	binary := filepath.Join(dir, "app")
	build := exec.Command("go", "build", "-o", binary, "./cmd/app")
	build.Dir = dir
	build.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--gentoo-authors", "off", "-generated-ebuild-gentoo-authors", "YES", "generate", "workflows", "--gentoo-authors", "NO", "-generated-ebuild-gentoo-authors=on", "--scalar", "Off", "--pointer", "t", "--pointers", "0", "--pointers=1"}, "global=[false true] local=[false true] scalar=false pointer=true pointers=[false true] ordinary=false words=[]\n"},
		{[]string{"--gentoo-authors", "false"}, "false command\n"},
		{[]string{"--gentoo-authors", " false ", "generate", "workflows", "--gentoo-authors", " YES ", "--pointer= off "}, "global=[false] local=[true] scalar=false pointer=false pointers=[] ordinary=false words=[]\n"},
		{[]string{"--gentoo-authors", " off ", "mixed", "--local", " YES "}, "mixed=[false],[true],[]\n"},
		{[]string{"--gentoo-authors", "generate", "workflows", "--gentoo-authors", "not-a-boolean"}, "global=[true] local=[true] scalar=false pointer=nil pointers=[] ordinary=false words=[not-a-boolean]\n"},
		{[]string{"generate", "workflows", "--gentoo-authors", "--", "false"}, "global=[] local=[true] scalar=false pointer=nil pointers=[] ordinary=false words=[false]\n"},
		{[]string{"generate", "workflows", "--ordinary", "false"}, "global=[] local=[] scalar=false pointer=nil pointers=[] ordinary=true words=[false]\n"},
		{[]string{"--gentoo-authors", "off", "mixed", "--local", "YES", "--local=false", "text"}, "mixed=[false],[true false],[text]\n"},
	} {
		command := exec.Command(binary, tc.args...)
		out, err := command.CombinedOutput()
		if err != nil || string(out) != tc.want {
			t.Errorf("%v: output=%q err=%v, want %q", tc.args, out, err, tc.want)
		}
	}
}

//go:embed templates/testdata/runtime/issue403_presence.txtar
var providerPresenceFixture []byte

func TestGenerateProviderFlagPresence(t *testing.T) {
	input, expected := splitInputExpected(txtar.Parse(providerPresenceFixture))
	var invocations []struct {
		Args                       []string
		Stdout, Stderr, StderrFile string
		Status                     int
	}
	if err := json.Unmarshal(expected["invocations.json"].Data, &invocations); err != nil {
		t.Fatal(err)
	}
	for _, backend := range []string{"gnu", "go-flag"} {
		t.Run(backend, func(t *testing.T) {
			generate := func() map[string][]byte {
				writer := NewCollectingFileWriter()
				if err := GenerateWithFS(input, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{CLIParser: backend}); err != nil {
					t.Fatal(err)
				}
				return writer.Files
			}
			files := generate()
			if !reflect.DeepEqual(files, generate()) {
				t.Fatal("nondeterministic generation")
			}
			if backend == "gnu" {
				if *updateGolden || os.Getenv("UPDATE_SNAPSHOTS") == "1" || os.Getenv("UPDATE_GOLDENS") == "1" {
					ar := txtar.Parse(providerPresenceFixture)
					for i, f := range ar.Files {
						for _, name := range []string{"root.go", "group_run.go"} {
							if f.Name == "expected/"+name && files["cmd/app/"+name] != nil {
								ar.Files[i].Data = files["cmd/app/"+name]
							}
						}
					}
					if err := os.WriteFile("templates/testdata/runtime/issue403_presence.txtar", txtar.Format(ar), 0644); err != nil {
						t.Fatal(err)
					}
					providerPresenceFixture = txtar.Format(ar)
					_, expected = splitInputExpected(ar)
				}
				for _, name := range []string{"root.go", "group_run.go"} {
					if !bytes.Equal(files["cmd/app/"+name], expected[name].Data) {
						t.Fatalf("generated %s differs from source-comment golden:\n%s", name, files["cmd/app/"+name])
					}
				}
			}
			// Materialize only at the actual compiler/executable boundary.
			dir := t.TempDir()
			for name, file := range input {
				writeRuntimeFixture(t, filepath.Join(dir, name), string(file.Data))
			}
			for name, data := range files {
				writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
			}
			binary := filepath.Join(dir, "app")
			build := exec.Command("go", "build", "-o", binary, "./cmd/app")
			build.Dir = dir
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("build: %v\n%s", err, out)
			}
			for _, invocation := range invocations {
				command := exec.Command(binary, invocation.Args...)
				command.Dir = dir
				command.Env = append(os.Environ(), "COLUMNS=80")
				var stdout, stderr bytes.Buffer
				command.Stdout, command.Stderr = &stdout, &stderr
				err := command.Run()
				status := 0
				if err != nil {
					if exit, ok := err.(*exec.ExitError); ok {
						status = exit.ExitCode()
					} else {
						t.Fatal(err)
					}
				}
				want := invocation.Stderr
				if invocation.StderrFile != "" {
					want = string(expected[invocation.StderrFile].Data)
				}
				got := strings.ReplaceAll(stderr.String(), binary, "app")
				if status != invocation.Status || stdout.String() != invocation.Stdout || got != want {
					t.Errorf("%v: status=%d stdout=%q stderr=%q; want status=%d stdout=%q stderr=%q", invocation.Args, status, stdout.String(), got, invocation.Status, invocation.Stdout, want)
				}
			}
		})
	}
	for _, tc := range []struct{ name, from, to, want string }{
		{"missing dependency", "OpenFirst(enabled, label, seen, mode)", "OpenFirst(missing, label, seen, mode)", "command app: generator first references unknown dependency missing"},
		{"cycle", "OpenFirst(enabled, label, seen, mode)", "OpenFirst(second, label, seen, mode)", "command app: generator dependency cycle includes second"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			invalid := fstest.MapFS{}
			for name, file := range input {
				invalid[name] = file
			}
			invalid["app.go"] = &fstest.MapFile{Data: bytes.ReplaceAll(input["app.go"].Data, []byte(tc.from), []byte(tc.to))}
			writer := NewCollectingFileWriter()
			err := GenerateWithFS(invalid, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "")
			if err == nil || err.Error() != tc.want {
				t.Fatalf("error=%v want %q", err, tc.want)
			}
			if len(writer.Files) != 0 || len(writer.Dirs) != 0 {
				t.Fatal("invalid dependencies wrote output")
			}
		})
	}
}

func TestGenerateProviderDependenciesRunAfterFlags(t *testing.T) {
	dir := t.TempDir()
	writeRuntimeFixture(t, filepath.Join(dir, "go.mod"), "module example.com/providers\n\ngo 1.22\n")
	writeRuntimeFixture(t, filepath.Join(dir, "app.go"), providerDISource)
	if err := Generate(dir, "", "commentv1", nil, false, false, false, nil, false, false, "", "", ""); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	bin := filepath.Join(dir, "app")
	build := exec.Command("go", "build", "-o", bin, "./cmd/app")
	build.Dir = dir
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, output)
	}
	run := exec.Command(bin, "--prefix", "value")
	if output, err := run.CombinedOutput(); err != nil || strings.TrimSpace(string(output)) != "value-generated" {
		t.Fatalf("run provider graph = %q, %v", output, err)
	}
}

func TestGenerateImportedProviderDependencies(t *testing.T) {
	dir := t.TempDir()
	writeRuntimeFixture(t, filepath.Join(dir, "go.mod"), "module example.com/providersimport\n\ngo 1.22\n")
	writeRuntimeFixture(t, filepath.Join(dir, "app.go"), providerDIImportedSource)
	writeRuntimeFixture(t, filepath.Join(dir, "deps", "provider.go"), "package deps\n\nfunc BuildLabel(prefix string) (string, error) { return prefix + \"-imported\", nil }\n")
	if err := Generate(dir, "", "commentv1", nil, false, false, false, nil, false, false, "", "", ""); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	bin := filepath.Join(dir, "app")
	build := exec.Command("go", "build", "-o", bin, "./cmd/app")
	build.Dir = dir
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, output)
	}
	run := exec.Command(bin, "--prefix", "value")
	if output, err := run.CombinedOutput(); err != nil || strings.TrimSpace(string(output)) != "value-imported" {
		t.Fatalf("run imported provider graph = %q, %v", output, err)
	}
}

func TestGenerate_ClosableProviderReverseCleanupAndErrorPrecedence(t *testing.T) {
	dir := t.TempDir()
	writeRuntimeFixture(t, filepath.Join(dir, "go.mod"), "module example.com/closable\n\ngo 1.22\n")
	writeRuntimeFixture(t, filepath.Join(dir, "app.go"), providerDIClosableSource)
	if err := Generate(dir, "", "commentv1", nil, false, false, false, nil, false, false, "", "", ""); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	bin := filepath.Join(dir, "app")
	build := exec.Command("go", "build", "-o", bin, "./cmd/app")
	build.Dir = dir
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, output)
	}

	runCase := func(t *testing.T, env map[string]string, args ...string) (string, []string, error) {
		t.Helper()
		marker := filepath.Join(t.TempDir(), "markers.txt")
		cmd := exec.Command(bin, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "CLEANUP_MARKER_FILE="+marker)
		for k, v := range env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		output, err := cmd.CombinedOutput()
		var markers []string
		if data, readErr := os.ReadFile(marker); readErr == nil {
			for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
				if line != "" {
					markers = append(markers, line)
				}
			}
		}
		return string(output), markers, err
	}

	t.Run("normal execution runs cleanups once in reverse order", func(t *testing.T) {
		output, markers, err := runCase(t, nil, "run")
		if err != nil {
			t.Fatalf("expected success, got err: %v\noutput: %s", err, output)
		}
		if !strings.Contains(output, "action executed") {
			t.Errorf("output missing 'action executed': %s", output)
		}
		wantMarkers := []string{"close:second", "close:first"}
		if !reflect.DeepEqual(markers, wantMarkers) {
			t.Fatalf("got markers %v, want reverse order %v", markers, wantMarkers)
		}
	})

	t.Run("partial acquisition failure only cleans up already acquired providers", func(t *testing.T) {
		output, markers, err := runCase(t, map[string]string{"FAIL_ACQUIRE_SECOND": "1"}, "run")
		if err == nil {
			t.Fatal("expected failure on second acquisition")
		}
		if !strings.Contains(output, "failed to generate r2: failed to acquire second") {
			t.Errorf("expected failure message for r2, got: %s", output)
		}
		wantMarkers := []string{"close:first"}
		if !reflect.DeepEqual(markers, wantMarkers) {
			t.Fatalf("got markers %v, want only first cleaned up: %v", markers, wantMarkers)
		}
	})

	t.Run("action error takes precedence over cleanup error", func(t *testing.T) {
		output, markers, err := runCase(t, map[string]string{
			"FAIL_ACTION":       "1",
			"FAIL_CLOSE_second": "1",
		}, "run")
		if err == nil {
			t.Fatal("expected error")
		}
		if !strings.Contains(output, "action error") {
			t.Errorf("expected action error to take precedence, got: %s", output)
		}
		wantMarkers := []string{"close:second", "close:first"}
		if !reflect.DeepEqual(markers, wantMarkers) {
			t.Fatalf("got markers %v, want all cleanups attempted: %v", markers, wantMarkers)
		}
	})

	t.Run("cleanup error returned when action succeeds", func(t *testing.T) {
		output, markers, err := runCase(t, map[string]string{
			"FAIL_CLOSE_second": "1",
		}, "run")
		if err == nil {
			t.Fatal("expected cleanup error")
		}
		if !strings.Contains(output, "cleanup failed for second") {
			t.Errorf("expected cleanup error in output, got: %s", output)
		}
		wantMarkers := []string{"close:second", "close:first"}
		if !reflect.DeepEqual(markers, wantMarkers) {
			t.Fatalf("got markers %v, want reverse order: %v", markers, wantMarkers)
		}
	})

	t.Run("help request has zero provider side effects", func(t *testing.T) {
		output, markers, err := runCase(t, nil, "run", "--help")
		if err != nil {
			t.Fatalf("help failed: %v\noutput: %s", err, output)
		}
		if len(markers) > 0 {
			t.Fatalf("expected 0 cleanup markers for help, got: %v", markers)
		}
	})
}

func TestGenerate_OutputInventoryIsParseableAndDeterministic(t *testing.T) {
	input := fstest.MapFS{
		"go.mod": &fstest.MapFile{Data: []byte("module example.com/outputinventory\n\ngo 1.22\n")},
		"app.go": &fstest.MapFile{Data: []byte(outputInventorySource)},
	}
	generate := func(writer *CollectingFileWriter) {
		t.Helper()
		err := GenerateWithFS(input, writer, ".", "man", "commentv1", nil,
			false, false, nil, false, false, "", "", "")
		if err != nil {
			t.Fatalf("GenerateWithFS failed: %v", err)
		}
	}

	first := NewCollectingFileWriter()
	generate(first)
	want := []string{
		"cmd/AGENTS.md",
		"cmd/app/child.go",
		"cmd/app/child_test.go",
		"cmd/app/flag_helpers.go",
		"cmd/app/main.go",
		"cmd/app/process.go",
		"cmd/app/root.go",
		"cmd/app/root_test.go",
		"cmd/app/templates/app_usage.txt",
		"cmd/app/templates/child_usage.txt",
		"cmd/app/templates/templates.go",
		"cmd/errors.go",
		"man/app-child.1",
		"man/app.1",
	}
	for _, name := range want {
		content, ok := first.Files[name]
		if !ok {
			t.Errorf("missing generated artifact %q; got %v", name, first.Files)
			continue
		}
		if strings.HasSuffix(name, ".go") {
			if _, err := parser.ParseFile(token.NewFileSet(), name, content, parser.AllErrors); err != nil {
				t.Errorf("generated Go source %q does not parse: %v", name, err)
			}
			if strings.Contains(string(content), `"github.com/arran4/go-subcommand"`) {
				t.Errorf("generated consumer source %q has a gosubc runtime import", name)
			}
		}
	}

	second := NewCollectingFileWriter()
	generate(second)
	if len(first.Files) != len(second.Files) {
		t.Fatalf("artifact count changed on repeat generation: %d then %d", len(first.Files), len(second.Files))
	}
	for name, firstContent := range first.Files {
		secondContent, ok := second.Files[name]
		if !ok || string(firstContent) != string(secondContent) {
			t.Errorf("generated artifact %q changed on repeat generation", name)
		}
	}
}

func TestGenerate_Issue513_AppRootAndExplicitRootSubcommand(t *testing.T) {
	dir := t.TempDir()
	writeRuntimeFixture(t, filepath.Join(dir, "go.mod"), "module example.com/downloadsd\n\ngo 1.22\n")
	writeRuntimeFixture(t, filepath.Join(dir, "app.go"), issue513RootCollisionSource)

	if err := Generate(dir, "", "commentv1", nil, true, true, false, nil, false, false, "", "", ""); err != nil {
		t.Fatalf("first Generate failed: %v", err)
	}

	snapshotTree := func() map[string]string {
		t.Helper()
		snap := make(map[string]string)
		err := filepath.WalkDir(filepath.Join(dir, "cmd"), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(dir, path)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			snap[rel] = string(data)
			return nil
		})
		if err != nil {
			t.Fatalf("failed to snapshot generated tree: %v", err)
		}
		return snap
	}

	firstSnapshot := snapshotTree()
	if err := Generate(dir, "", "commentv1", nil, true, true, true, nil, false, false, "", "", ""); err != nil {
		t.Fatalf("second Generate failed: %v", err)
	}
	secondSnapshot := snapshotTree()
	if !reflect.DeepEqual(firstSnapshot, secondSnapshot) {
		t.Fatalf("deterministic double generation changed output")
	}

	// Verify generated files and usage resources do not collide.
	for _, wantFile := range []string{
		filepath.Join("cmd", "downloadsd", "main.go"),
		filepath.Join("cmd", "downloadsd", "root.go"),
		filepath.Join("cmd", "downloadsd", "root_test.go"),
		filepath.Join("cmd", "downloadsd", "root2.go"),
		filepath.Join("cmd", "downloadsd", "root2_test.go"),
		filepath.Join("cmd", "downloadsd", "services.go"),
		filepath.Join("cmd", "downloadsd", "services_list.go"),
		filepath.Join("cmd", "downloadsd", "queue.go"),
		filepath.Join("cmd", "downloadsd", "queue_list.go"),
		filepath.Join("cmd", "downloadsd", "templates", "downloadsd_usage.txt"),
		filepath.Join("cmd", "downloadsd", "templates", "root_usage.txt"),
		filepath.Join("cmd", "downloadsd", "templates", "services_usage.txt"),
		filepath.Join("cmd", "downloadsd", "templates", "services_list_usage.txt"),
		filepath.Join("cmd", "downloadsd", "templates", "queue_usage.txt"),
		filepath.Join("cmd", "downloadsd", "templates", "queue_list_usage.txt"),
	} {
		if _, ok := firstSnapshot[wantFile]; !ok {
			t.Fatalf("expected generated file %s to exist; got files: %v", wantFile, firstSnapshot)
		}
	}

	mainGo := firstSnapshot[filepath.Join("cmd", "downloadsd", "main.go")]
	processGo := firstSnapshot[filepath.Join("cmd", "downloadsd", "process.go")]
	if !strings.Contains(mainGo, "generatedRun(os.Args[1:], os.Stderr)") || (!strings.Contains(processGo, `NewRoot("downloadsd", version, commit, date)`) && !strings.Contains(processGo, `NewRootWithOptions("downloadsd", version, commit, date, RootOptions{`)) {
		t.Fatalf("generated process must construct application root via NewRoot/NewRootWithOptions:\n%s\n%s", mainGo, processGo)
	}
	rootGo := firstSnapshot[filepath.Join("cmd", "downloadsd", "root.go")]
	if !strings.Contains(rootGo, "type RootCmd struct") || !strings.Contains(rootGo, `c.Commands["root"] = subCmd`) {
		t.Fatalf("root.go must define RootCmd and register the explicit root subcommand:\n%s", rootGo)
	}
	for rel, content := range firstSnapshot {
		if strings.HasSuffix(rel, ".go") && strings.Contains(content, `"github.com/arran4/go-subcommand`) {
			t.Fatalf("generated file %s must not have a runtime import of go-subcommand:\n%s", rel, content)
		}
	}

	// Verify all generated unit tests compile and pass.
	testCmd := exec.Command("go", "test", "./...")
	testCmd.Dir = dir
	if out, err := testCmd.CombinedOutput(); err != nil {
		t.Fatalf("generated go test ./... failed: %v\n%s", err, out)
	}

	// Build the standalone executable and exercise all invocation forms from issue #513.
	binPath := filepath.Join(dir, "downloadsd-bin")
	buildCmd := exec.Command("go", "build", "-o", binPath, "./cmd/downloadsd")
	buildCmd.Dir = dir
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build ./cmd/downloadsd failed: %v\n%s", err, out)
	}

	markerFile := filepath.Join(dir, "markers.txt")
	readMarkers := func() []string {
		t.Helper()
		data, err := os.ReadFile(markerFile)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			t.Fatalf("read markers: %v", err)
		}
		trimmed := strings.TrimSpace(string(data))
		if trimmed == "" {
			return nil
		}
		return strings.Split(trimmed, "\n")
	}
	resetMarkers := func() {
		t.Helper()
		_ = os.Remove(markerFile)
	}

	runExec := func(failOnAction bool, args ...string) (string, error) {
		t.Helper()
		resetMarkers()
		cmd := exec.Command(binPath, args...)
		cmd.Dir = dir
		failVal := "0"
		if failOnAction {
			failVal = "1"
		}
		cmd.Env = append(os.Environ(),
			"ISSUE513_MARKER_FILE="+markerFile,
			"ISSUE513_FAIL_ON_ACTION="+failVal,
		)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	// 1. Help requests must succeed, show the intended usage, and invoke ZERO actions or providers.
	helpCases := []struct {
		args        []string
		wantSubstrs []string
		notSubstrs  []string
	}{
		{
			args:        []string{"--help"},
			wantSubstrs: []string{"Usage: downloadsd [flags...] <subcommand>", "Manage downloads and services.", "Run the privileged system supervisor."},
			notSubstrs:  []string{"Usage: downloadsd [flags...] root"},
		},
		{
			args:        []string{"-h"},
			wantSubstrs: []string{"Usage: downloadsd [flags...] <subcommand>", "Manage downloads and services."},
			notSubstrs:  []string{"Usage: downloadsd [flags...] root"},
		},
		{
			args:        []string{"help"},
			wantSubstrs: []string{"Usage: downloadsd [flags...] <subcommand>", "Manage downloads and services."},
			notSubstrs:  []string{"Usage: downloadsd [flags...] root"},
		},
		{
			args:        []string{"usage"},
			wantSubstrs: []string{"Usage: downloadsd [flags...] <subcommand>", "Manage downloads and services."},
			notSubstrs:  []string{"Usage: downloadsd [flags...] root"},
		},
		{
			args:        []string{"help", "-deep"},
			wantSubstrs: []string{"Usage: downloadsd [flags...] <subcommand>", "services list", "queue list", "List configured services.", "List queued downloads."},
		},
		{
			args:        []string{"root", "--help"},
			wantSubstrs: []string{"Usage: downloadsd [flags...] root [flags...]", "Run the privileged system supervisor.", "--serve"},
			notSubstrs:  []string{"Manage downloads and services."},
		},
		{
			args:        []string{"help", "root"},
			wantSubstrs: []string{"Usage: downloadsd [flags...] root [flags...]", "Run the privileged system supervisor.", "--serve"},
		},
		{
			args:        []string{"help", "services", "list"},
			wantSubstrs: []string{"Usage: downloadsd [flags...] services list [flags...] [filter]", "List configured services.", "--all"},
			notSubstrs:  []string{"List queued downloads."},
		},
		{
			args:        []string{"services", "list", "--help"},
			wantSubstrs: []string{"Usage: downloadsd [flags...] services list [flags...] [filter]", "List configured services.", "--all"},
			notSubstrs:  []string{"List queued downloads."},
		},
		{
			args:        []string{"help", "queue", "list"},
			wantSubstrs: []string{"Usage: downloadsd [flags...] queue list [flags...] <target> [extra...]", "List queued downloads.", "--limit"},
			notSubstrs:  []string{"List configured services."},
		},
		{
			args:        []string{"queue", "list", "--help"},
			wantSubstrs: []string{"Usage: downloadsd [flags...] queue list [flags...] <target> [extra...]", "List queued downloads.", "--limit"},
			notSubstrs:  []string{"List configured services."},
		},
	}

	for _, tc := range helpCases {
		out, err := runExec(true, tc.args...)
		if err != nil {
			t.Fatalf("help invocation %v failed: %v\n%s", tc.args, err, out)
		}
		if markers := readMarkers(); len(markers) > 0 {
			t.Fatalf("help invocation %v unexpectedly executed actions/providers: %v", tc.args, markers)
		}
		for _, want := range tc.wantSubstrs {
			if !strings.Contains(out, want) {
				t.Errorf("help invocation %v missing %q:\n%s", tc.args, want, out)
			}
		}
		for _, notWant := range tc.notSubstrs {
			if strings.Contains(out, notWant) {
				t.Errorf("help invocation %v unexpectedly contained %q:\n%s", tc.args, notWant, out)
			}
		}
	}

	// 2. Bare invocation executes the application root action (not the explicit root child).
	out, err := runExec(false)
	if err != nil {
		t.Fatalf("bare downloadsd invocation failed: %v\n%s", err, out)
	}
	wantRootMarkers := []string{"provider:runtime-state", "app-root:config=/etc/downloadsd.conf,host=127.0.0.1,state=ready"}
	if got := readMarkers(); !reflect.DeepEqual(got, wantRootMarkers) {
		t.Fatalf("bare downloadsd markers = %v, want %v", got, wantRootMarkers)
	}

	// 3. Explicit `downloadsd root` invocation executes only the child root action.
	out, err = runExec(false, "--config", "/custom/root.conf", "root", "--serve")
	if err != nil {
		t.Fatalf("downloadsd root invocation failed: %v\n%s", err, out)
	}
	wantChildRootMarkers := []string{"provider:runtime-state", "child-root:config=/custom/root.conf,serve=true,state=ready"}
	if got := readMarkers(); !reflect.DeepEqual(got, wantChildRootMarkers) {
		t.Fatalf("downloadsd root markers = %v, want %v", got, wantChildRootMarkers)
	}

	// 4. Nested commands with root flags, child flags, positional arguments, and `--` termination.
	out, err = runExec(false, "--config", "/custom/svc.conf", "services", "list", "--all", "running")
	if err != nil {
		t.Fatalf("downloadsd services list failed: %v\n%s", err, out)
	}
	if got, want := readMarkers(), []string{"services-list:config=/custom/svc.conf,all=true,filter=running"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("services list markers = %v, want %v", got, want)
	}

	out, err = runExec(false, "--config", "/custom/queue.conf", "queue", "list", "--limit", "25", "--", "--dash-target", "--literal-extra")
	if err != nil {
		t.Fatalf("downloadsd queue list with -- failed: %v\n%s", err, out)
	}
	if got, want := readMarkers(), []string{"queue-list:config=/custom/queue.conf,limit=25,target=--dash-target,extra=[--literal-extra]"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("queue list markers = %v, want %v", got, want)
	}

	// 5. Unknown commands fail nonzero and do not invoke root or child business actions.
	for _, badArgs := range [][]string{
		{"unknown-cmd"},
		{"services", "unknown-sub"},
		{"help", "unknown-cmd"},
		{"help", "services", "unknown-sub"},
	} {
		out, err := runExec(true, badArgs...)
		if err == nil {
			t.Fatalf("expected nonzero error for unknown command %v, but succeeded with:\n%s", badArgs, out)
		}
		if !strings.Contains(out, "unknown command:") {
			t.Errorf("expected 'unknown command:' in output for %v, got:\n%s", badArgs, out)
		}
		if markers := readMarkers(); len(markers) > 0 {
			t.Fatalf("unknown command %v unexpectedly invoked actions/providers: %v", badArgs, markers)
		}
	}
}

func TestGenerate_Issue513_AllDefaultActionConfigurations(t *testing.T) {
	configs := []struct {
		name       string
		source     string
		testInvocs func(t *testing.T, run func(args ...string) (string, error))
	}{
		{
			name:   "config1_default_root_no_children",
			source: issue513Config1Source,
			testInvocs: func(t *testing.T, run func(args ...string) (string, error)) {
				// Bare invocation runs root action
				out, err := run()
				if err != nil {
					t.Fatalf("bare invocation failed: %v\n%s", err, out)
				}
				if !strings.Contains(out, "executed:config1:flag=default_val") {
					t.Errorf("unexpected output: %s", out)
				}
				// Flag override
				out, err = run("--flag", "custom_val")
				if err != nil {
					t.Fatalf("flag invocation failed: %v\n%s", err, out)
				}
				if !strings.Contains(out, "executed:config1:flag=custom_val") {
					t.Errorf("unexpected output: %s", out)
				}
				// Help invocation prints usage without executing action
				out, err = run("--help")
				if err != nil {
					t.Fatalf("help failed: %v\n%s", err, out)
				}
				if strings.Contains(out, "executed:") {
					t.Errorf("action executed during help: %s", out)
				}
				if !strings.Contains(out, "Usage: app [flags...]") {
					t.Errorf("usage missing in help output: %s", out)
				}
			},
		},
		{
			name:   "config2_default_root_with_ordinary_children",
			source: issue513Config2Source,
			testInvocs: func(t *testing.T, run func(args ...string) (string, error)) {
				// Bare invocation runs root action
				out, err := run()
				if err != nil {
					t.Fatalf("bare invocation failed: %v\n%s", err, out)
				}
				if !strings.Contains(out, "executed:config2-root:flag=root_val") {
					t.Errorf("unexpected output: %s", out)
				}
				// Child command runs child action
				out, err = run("child", "--val", "custom_child")
				if err != nil {
					t.Fatalf("child invocation failed: %v\n%s", err, out)
				}
				if !strings.Contains(out, "executed:config2-child:val=custom_child") {
					t.Errorf("unexpected output: %s", out)
				}
				// Unknown command fails
				out, err = run("unknown-cmd")
				if err == nil {
					t.Fatalf("expected error for unknown command, got success:\n%s", out)
				}
				if !strings.Contains(out, "unknown command: unknown-cmd") {
					t.Errorf("expected unknown command error, got: %s", out)
				}
			},
		},
		{
			name:   "config4_no_default_root_with_children",
			source: issue513Config4Source,
			testInvocs: func(t *testing.T, run func(args ...string) (string, error)) {
				// Bare invocation displays usage and exits 0 (no default action declared)
				out, err := run()
				if err != nil {
					t.Fatalf("bare invocation failed: %v\n%s", err, out)
				}
				if strings.Contains(out, "executed:") {
					t.Errorf("action executed on bare invocation: %s", out)
				}
				if !strings.Contains(out, "Usage: app <subcommand>") {
					t.Errorf("usage missing in bare output: %s", out)
				}
				// Child command runs
				out, err = run("child", "--val", "active")
				if err != nil {
					t.Fatalf("child invocation failed: %v\n%s", err, out)
				}
				if !strings.Contains(out, "executed:config4-child:val=active") {
					t.Errorf("unexpected output: %s", out)
				}
				// Unknown command fails
				out, err = run("unknown-cmd")
				if err == nil {
					t.Fatalf("expected error for unknown command, got success:\n%s", out)
				}
				if !strings.Contains(out, "unknown command: unknown-cmd") {
					t.Errorf("expected unknown command error, got: %s", out)
				}
			},
		},
		{
			name:   "config5_no_default_root_with_explicit_root_child",
			source: issue513Config5Source,
			testInvocs: func(t *testing.T, run func(args ...string) (string, error)) {
				// Bare invocation displays usage and exits 0 (no default action declared)
				out, err := run()
				if err != nil {
					t.Fatalf("bare invocation failed: %v\n%s", err, out)
				}
				if strings.Contains(out, "executed:") {
					t.Errorf("action executed on bare invocation: %s", out)
				}
				if !strings.Contains(out, "Usage: app <subcommand>") {
					t.Errorf("usage missing in bare output: %s", out)
				}
				// app root runs the explicit child root action!
				out, err = run("root", "--serve")
				if err != nil {
					t.Fatalf("app root failed: %v\n%s", err, out)
				}
				if !strings.Contains(out, "executed:config5-child-root:serve=true") {
					t.Errorf("unexpected output: %s", out)
				}
				// app other runs the other child
				out, err = run("other")
				if err != nil {
					t.Fatalf("app other failed: %v\n%s", err, out)
				}
				if !strings.Contains(out, "executed:config5-other") {
					t.Errorf("unexpected output: %s", out)
				}
				// Unknown command fails
				out, err = run("unknown-cmd")
				if err == nil {
					t.Fatalf("expected error for unknown command, got success:\n%s", out)
				}
				if !strings.Contains(out, "unknown command: unknown-cmd") {
					t.Errorf("expected unknown command error, got: %s", out)
				}
			},
		},
		{
			name:   "child_alias_named_root_without_canonical_root_child",
			source: issue513AliasRootSource,
			testInvocs: func(t *testing.T, run func(args ...string) (string, error)) {
				// Child has alias "root" when no canonical root child exists
				out, err := run("root")
				if err != nil {
					t.Fatalf("app root via alias failed: %v\n%s", err, out)
				}
				if !strings.Contains(out, "executed:status-via-root-alias") {
					t.Errorf("unexpected output: %s", out)
				}
				out, err = run("status")
				if err != nil {
					t.Fatalf("app status via canonical failed: %v\n%s", err, out)
				}
				if !strings.Contains(out, "executed:status-via-root-alias") {
					t.Errorf("unexpected output: %s", out)
				}
			},
		},
	}

	for _, cfg := range configs {
		t.Run(cfg.name, func(t *testing.T) {
			dir := t.TempDir()
			writeRuntimeFixture(t, filepath.Join(dir, "go.mod"), "module example.com/testapp\n\ngo 1.22\n")
			writeRuntimeFixture(t, filepath.Join(dir, "app.go"), cfg.source)

			if err := Generate(dir, "", "commentv1", nil, true, true, false, nil, false, false, "", "", ""); err != nil {
				t.Fatalf("Generate failed: %v", err)
			}

			binPath := filepath.Join(dir, "app-bin")
			buildCmd := exec.Command("go", "build", "-o", binPath, "./cmd/app")
			buildCmd.Dir = dir
			if out, err := buildCmd.CombinedOutput(); err != nil {
				t.Fatalf("go build failed: %v\n%s", err, out)
			}

			run := func(args ...string) (string, error) {
				cmd := exec.Command(binPath, args...)
				cmd.Dir = dir
				out, err := cmd.CombinedOutput()
				return string(out), err
			}

			cfg.testInvocs(t, run)
		})
	}
}

func TestGenerate_Issue513_AliasesAndHelpTraversal(t *testing.T) {
	dir := t.TempDir()
	writeRuntimeFixture(t, filepath.Join(dir, "go.mod"), "module example.com/aliasapp\n\ngo 1.22\n")
	writeRuntimeFixture(t, filepath.Join(dir, "app.go"), issue513AliasesSource)

	if err := Generate(dir, "", "commentv1", nil, true, true, false, nil, false, false, "", "", ""); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	binPath := filepath.Join(dir, "aliasapp-bin")
	buildCmd := exec.Command("go", "build", "-o", binPath, "./cmd/aliasapp")
	buildCmd.Dir = dir
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}

	markerFile := filepath.Join(dir, "markers.txt")
	resetMarkers := func() {
		t.Helper()
		_ = os.Remove(markerFile)
	}
	readMarkers := func() []string {
		t.Helper()
		data, err := os.ReadFile(markerFile)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			t.Fatalf("read markers: %v", err)
		}
		trimmed := strings.TrimSpace(string(data))
		if trimmed == "" {
			return nil
		}
		return strings.Split(trimmed, "\n")
	}

	runExec := func(failOnAction bool, args ...string) (string, error) {
		t.Helper()
		resetMarkers()
		cmd := exec.Command(binPath, args...)
		cmd.Dir = dir
		failVal := "0"
		if failOnAction {
			failVal = "1"
		}
		cmd.Env = append(os.Environ(),
			"ISSUE513_ALIAS_MARKER_FILE="+markerFile,
			"ISSUE513_ALIAS_FAIL_ON_ACTION="+failVal,
		)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	// 1. Bare invocation runs application root (custom function RunApp, not Root)
	out, err := runExec(false)
	if err != nil {
		t.Fatalf("bare invocation failed: %v\n%s", err, out)
	}
	wantRootMarkers := []string{"provider:alias-runtime", "app-root:config=default.cfg,state=alias-ready"}
	if got := readMarkers(); !reflect.DeepEqual(got, wantRootMarkers) {
		t.Fatalf("markers = %v, want %v", got, wantRootMarkers)
	}

	// 2. Explicit root child invocation via canonical name and aliases
	for _, aliasArgs := range [][]string{
		{"root", "--serve"},
		{"supervisor", "--serve"},
		{"r", "--serve"},
	} {
		out, err = runExec(false, aliasArgs...)
		if err != nil {
			t.Fatalf("explicit root invocation %v failed: %v\n%s", aliasArgs, err, out)
		}
		wantChildMarkers := []string{"provider:alias-runtime", "child-root:config=default.cfg,serve=true,state=alias-ready"}
		if got := readMarkers(); !reflect.DeepEqual(got, wantChildMarkers) {
			t.Fatalf("markers for %v = %v, want %v", aliasArgs, got, wantChildMarkers)
		}
	}

	// 3. Nested child dispatch via canonical and alias names
	for _, nestedArgs := range [][]string{
		{"svc", "list", "--all"},
		{"service", "ls", "--all"},
		{"s", "list", "--all"},
		{"service", "list", "--all"},
		{"s", "ls", "--all"},
	} {
		out, err = runExec(false, nestedArgs...)
		if err != nil {
			t.Fatalf("nested invocation %v failed: %v\n%s", nestedArgs, err, out)
		}
		if got, want := readMarkers(), []string{"svc-list:all=true"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("markers for %v = %v, want %v", nestedArgs, got, want)
		}
	}

	// 4. Aliased help and usage traversal executes ZERO actions or providers
	for _, helpArgs := range [][]string{
		{"help", "supervisor"},
		{"supervisor", "--help"},
		{"r", "--help"},
		{"help", "r"},
		{"help", "service", "ls"},
		{"service", "ls", "--help"},
		{"help", "s", "list"},
		{"s", "ls", "--help"},
	} {
		out, err = runExec(true, helpArgs...)
		if err != nil {
			t.Fatalf("help invocation %v failed: %v\n%s", helpArgs, err, out)
		}
		if markers := readMarkers(); len(markers) > 0 {
			t.Fatalf("help invocation %v unexpectedly executed actions/providers: %v", helpArgs, markers)
		}
	}
}

func TestGenerate_Issue513_DefaultHelpRouteEquivalence(t *testing.T) {
	dir := t.TempDir()
	writeRuntimeFixture(t, filepath.Join(dir, "go.mod"), "module example.com/helprouteapp\n\ngo 1.22\n")
	writeRuntimeFixture(t, filepath.Join(dir, "app.go"), issue513DefaultHelpRouteSource)

	if err := Generate(dir, "", "commentv1", nil, true, true, false, nil, false, false, "", "", ""); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	binPath := filepath.Join(dir, "helprouteapp-bin")
	buildCmd := exec.Command("go", "build", "-o", binPath, "./cmd/prog")
	buildCmd.Dir = dir
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}

	markerFile := filepath.Join(dir, "markers.txt")
	resetMarkers := func() {
		t.Helper()
		_ = os.Remove(markerFile)
	}
	readMarkers := func() []string {
		t.Helper()
		data, err := os.ReadFile(markerFile)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			t.Fatalf("read markers: %v", err)
		}
		trimmed := strings.TrimSpace(string(data))
		if trimmed == "" {
			return nil
		}
		return strings.Split(trimmed, "\n")
	}

	runExec := func(failOnAction bool, args ...string) (string, error) {
		t.Helper()
		resetMarkers()
		cmd := exec.Command(binPath, args...)
		cmd.Dir = dir
		failVal := "0"
		if failOnAction {
			failVal = "1"
		}
		cmd.Env = append(os.Environ(),
			"ISSUE513_MARKER_FILE="+markerFile,
			"ISSUE513_FAIL_ON_ACTION="+failVal,
		)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	// 1. Bare invocation and "help simple" must produce identical output and execute zero actions/providers
	outBare, err := runExec(true)
	if err != nil {
		t.Fatalf("bare invocation failed: %v\n%s", err, outBare)
	}
	if markers := readMarkers(); len(markers) > 0 {
		t.Fatalf("bare invocation unexpectedly executed actions/providers: %v", markers)
	}

	outHelpSimple, err := runExec(true, "help", "simple")
	if err != nil {
		t.Fatalf("help simple invocation failed: %v\n%s", err, outHelpSimple)
	}
	if markers := readMarkers(); len(markers) > 0 {
		t.Fatalf("help simple unexpectedly executed actions/providers: %v", markers)
	}

	if outBare != outHelpSimple {
		t.Errorf("expected bare invocation output to match 'help simple':\nbare:\n%s\nhelp simple:\n%s", outBare, outHelpSimple)
	}
	if !strings.Contains(outBare, "Usage: prog simple") {
		t.Errorf("bare usage output missing 'Usage: prog simple':\n%s", outBare)
	}

	// 2. prog help shows root usage, not simple's usage
	outHelp, err := runExec(true, "help")
	if err != nil {
		t.Fatalf("help invocation failed: %v\n%s", err, outHelp)
	}
	if !strings.Contains(outHelp, "Usage: prog <subcommand>") {
		t.Errorf("root help output missing expected root usage:\n%s", outHelp)
	}

	// 3. prog help -deep shows recursive usage
	outDeep, err := runExec(true, "help", "-deep")
	if err != nil {
		t.Fatalf("help -deep invocation failed: %v\n%s", err, outDeep)
	}
	if !strings.Contains(outDeep, "Usage: prog <subcommand>") || !strings.Contains(outDeep, "Simple demonstration command.") {
		t.Errorf("recursive help output missing expected command trees:\n%s", outDeep)
	}

	// 4. Action execution when explicitly invoked
	out, err := runExec(false, "simple", "--name", "alice")
	if err != nil {
		t.Fatalf("prog simple failed: %v\n%s", err, out)
	}
	wantSimpleMarkers := []string{"provider:state", "action:simple:name=alice,state=ready"}
	if got := readMarkers(); !reflect.DeepEqual(got, wantSimpleMarkers) {
		t.Fatalf("markers for simple = %v, want %v", got, wantSimpleMarkers)
	}

	// 5. Explicit root child execution
	out, err = runExec(false, "root", "--serve")
	if err != nil {
		t.Fatalf("prog root failed: %v\n%s", err, out)
	}
	wantRootMarkers := []string{"action:root:serve=true"}
	if got := readMarkers(); !reflect.DeepEqual(got, wantRootMarkers) {
		t.Fatalf("markers for root = %v, want %v", got, wantRootMarkers)
	}

	// 6. Unknown command returns error
	out, err = runExec(false, "nonexistent")
	if err == nil {
		t.Fatalf("expected error for nonexistent command, got nil:\n%s", out)
	}
	if !strings.Contains(out, "unknown command: nonexistent") {
		t.Errorf("expected unknown command error message, got:\n%s", out)
	}
}

func TestGenerate_Issue513_NestedActionAliasMultiLevel(t *testing.T) {
	dir := t.TempDir()
	writeRuntimeFixture(t, filepath.Join(dir, "go.mod"), "module example.com/nestedaliasapp\n\ngo 1.22\n")
	writeRuntimeFixture(t, filepath.Join(dir, "app.go"), issue513NestedActionAliasSource)

	if err := Generate(dir, "", "commentv1", nil, true, true, false, nil, false, false, "", "", ""); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	binPath := filepath.Join(dir, "nestedaliasapp-bin")
	buildCmd := exec.Command("go", "build", "-o", binPath, "./cmd/prog")
	buildCmd.Dir = dir
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}

	markerFile := filepath.Join(dir, "markers.txt")
	resetMarkers := func() {
		t.Helper()
		_ = os.Remove(markerFile)
	}
	readMarkers := func() []string {
		t.Helper()
		data, err := os.ReadFile(markerFile)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			t.Fatalf("read markers: %v", err)
		}
		trimmed := strings.TrimSpace(string(data))
		if trimmed == "" {
			return nil
		}
		return strings.Split(trimmed, "\n")
	}

	runExec := func(failOnAction bool, args ...string) (string, error) {
		t.Helper()
		resetMarkers()
		cmd := exec.Command(binPath, args...)
		cmd.Dir = dir
		failVal := "0"
		if failOnAction {
			failVal = "1"
		}
		cmd.Env = append(os.Environ(),
			"ISSUE513_MARKER_FILE="+markerFile,
			"ISSUE513_FAIL_ON_ACTION="+failVal,
		)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	// 1. Bare invocation runs application root action
	out, err := runExec(false)
	if err != nil {
		t.Fatalf("bare invocation failed: %v\n%s", err, out)
	}
	wantRootMarkers := []string{"provider:state", "app-root:config=default.cfg,state=ready"}
	if got := readMarkers(); !reflect.DeepEqual(got, wantRootMarkers) {
		t.Fatalf("markers for bare invocation = %v, want %v", got, wantRootMarkers)
	}

	// 2. Explicit 3-level-deep command path invocations (canonical and intermediate aliases)
	// All select the EXACT same underlying action without duplicate invocations
	for _, pathArgs := range [][]string{
		{"tools", "docs", "simple"},
		{"tools", "docs", "s"},
		{"t", "d", "simple"},
		{"t", "d", "s"},
	} {
		out, err = runExec(false, pathArgs...)
		if err != nil {
			t.Fatalf("nested path invocation %v failed: %v\n%s", pathArgs, err, out)
		}
		if got := readMarkers(); !reflect.DeepEqual(got, wantRootMarkers) {
			t.Fatalf("markers for %v = %v, want %v", pathArgs, got, wantRootMarkers)
		}
	}

	// 3. Flags and inherited properties on nested path
	out, err = runExec(false, "tools", "docs", "simple", "--config", "custom.cfg")
	if err != nil {
		t.Fatalf("nested path with flags failed: %v\n%s", err, out)
	}
	wantCustomMarkers := []string{"provider:state", "app-root:config=custom.cfg,state=ready"}
	if got := readMarkers(); !reflect.DeepEqual(got, wantCustomMarkers) {
		t.Fatalf("markers for nested path with flag = %v, want %v", got, wantCustomMarkers)
	}

	// 4. Explicit root child invocation is independent and not confused with root action
	out, err = runExec(false, "root", "--serve")
	if err != nil {
		t.Fatalf("explicit root child failed: %v\n%s", err, out)
	}
	wantChildMarkers := []string{"child-root:serve=true"}
	if got := readMarkers(); !reflect.DeepEqual(got, wantChildMarkers) {
		t.Fatalf("markers for root child = %v, want %v", got, wantChildMarkers)
	}

	out, err = runExec(false, "supervisor", "--serve")
	if err != nil {
		t.Fatalf("explicit root child via supervisor alias failed: %v\n%s", err, out)
	}
	if got := readMarkers(); !reflect.DeepEqual(got, wantChildMarkers) {
		t.Fatalf("markers for supervisor alias = %v, want %v", got, wantChildMarkers)
	}

	out, err = runExec(false, "r")
	if err != nil {
		t.Fatalf("explicit root child via r alias failed: %v\n%s", err, out)
	}
	wantRMarkers := []string{"child-root:serve=false"}
	if got := readMarkers(); !reflect.DeepEqual(got, wantRMarkers) {
		t.Fatalf("markers for r alias = %v, want %v", got, wantRMarkers)
	}

	// 5. Help traversal on nested paths and aliases executes ZERO actions or providers
	for _, helpArgs := range [][]string{
		{"help", "tools", "docs", "simple"},
		{"tools", "docs", "simple", "--help"},
		{"tools", "docs", "s", "--help"},
		{"t", "d", "s", "--help"},
		{"help", "root"},
		{"root", "--help"},
		{"supervisor", "--help"},
		{"r", "--help"},
	} {
		out, err = runExec(true, helpArgs...)
		if err != nil {
			t.Fatalf("help invocation %v failed: %v\n%s", helpArgs, err, out)
		}
		if markers := readMarkers(); len(markers) > 0 {
			t.Fatalf("help invocation %v unexpectedly executed actions/providers: %v", helpArgs, markers)
		}
	}
}

func TestGenerate_Issue513_SubcommandDefaultRoute(t *testing.T) {
	dir := t.TempDir()
	writeRuntimeFixture(t, filepath.Join(dir, "go.mod"), "module example.com/subdefaultapp\n\ngo 1.22\n")
	writeRuntimeFixture(t, filepath.Join(dir, "app.go"), issue513SubcommandDefaultSource)

	if err := Generate(dir, "", "commentv1", nil, true, true, false, nil, false, false, "", "", ""); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	binPath := filepath.Join(dir, "subdefaultapp-bin")
	buildCmd := exec.Command("go", "build", "-o", binPath, "./cmd/prog")
	buildCmd.Dir = dir
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}

	markerFile := filepath.Join(dir, "markers.txt")
	resetMarkers := func() {
		t.Helper()
		_ = os.Remove(markerFile)
	}
	readMarkers := func() []string {
		t.Helper()
		data, err := os.ReadFile(markerFile)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			t.Fatalf("read markers: %v", err)
		}
		trimmed := strings.TrimSpace(string(data))
		if trimmed == "" {
			return nil
		}
		return strings.Split(trimmed, "\n")
	}

	runExec := func(failOnAction bool, args ...string) (string, error) {
		t.Helper()
		resetMarkers()
		cmd := exec.Command(binPath, args...)
		cmd.Dir = dir
		failVal := "0"
		if failOnAction {
			failVal = "1"
		}
		cmd.Env = append(os.Environ(),
			"ISSUE513_MARKER_FILE="+markerFile,
			"ISSUE513_FAIL_ON_ACTION="+failVal,
		)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	// 1. Bare invocation executes default subcommand
	out, err := runExec(false)
	if err != nil {
		t.Fatalf("bare invocation failed: %v\n%s", err, out)
	}
	wantDefaultMarkers := []string{"simple:val=nested-default"}
	if got := readMarkers(); !reflect.DeepEqual(got, wantDefaultMarkers) {
		t.Fatalf("markers for bare invocation = %v, want %v", got, wantDefaultMarkers)
	}

	// 2. Direct nested invocation executes with custom flags
	out, err = runExec(false, "tools", "docs", "simple", "--val", "custom-val")
	if err != nil {
		t.Fatalf("direct invocation failed: %v\n%s", err, out)
	}
	wantCustomMarkers := []string{"simple:val=custom-val"}
	if got := readMarkers(); !reflect.DeepEqual(got, wantCustomMarkers) {
		t.Fatalf("markers for direct invocation = %v, want %v", got, wantCustomMarkers)
	}

	// 3. Explicit root child
	out, err = runExec(false, "root")
	if err != nil {
		t.Fatalf("root child failed: %v\n%s", err, out)
	}
	wantRootMarkers := []string{"child-root"}
	if got := readMarkers(); !reflect.DeepEqual(got, wantRootMarkers) {
		t.Fatalf("markers for root child = %v, want %v", got, wantRootMarkers)
	}
}

func TestValidate_Issue513_Collisions(t *testing.T) {
	testCollision := func(name, src, wantErrSubstring string) {
		t.Run(name, func(t *testing.T) {
			fs := setupProject(t, src)
			p, err := parsers.Get("commentv1")
			if err != nil {
				t.Fatalf("get parser: %v", err)
			}
			dm, err := p.Parse(fs, ".", nil)
			if err != nil {
				t.Fatalf("parse failed: %v", err)
			}
			err = dm.Validate()
			if err == nil {
				t.Fatalf("expected validation error containing %q, got nil", wantErrSubstring)
			}
			if !strings.Contains(err.Error(), wantErrSubstring) {
				t.Errorf("validation error mismatch:\nwant substring: %q\ngot: %v", wantErrSubstring, err)
			}
		})
	}

	// Canonical conflicts with built-in commands
	testCollision("canonical_help", `package main
// Help is a subcommand `+"`app help`"+`
func Help() {}
`, `subcommand "help" conflicts with built-in command "help"`)

	testCollision("canonical_usage", `package main
// Usage is a subcommand `+"`app usage`"+`
func Usage() {}
`, `subcommand "usage" conflicts with built-in command "usage"`)

	testCollision("canonical_version", `package main
// Version is a subcommand `+"`app version`"+`
func Version() {}
`, `subcommand "version" conflicts with built-in command "version"`)

	// Alias conflicts with built-in commands
	testCollision("alias_help", `package main
// Child is a subcommand `+"`app child`"+` (alias: help)
func Child() {}
`, `alias "help" on subcommand "child" conflicts with built-in command "help"`)

	testCollision("alias_usage", `package main
// Child is a subcommand `+"`app child`"+`
// Aliases: usage
func Child() {}
`, `alias "usage" on subcommand "child" conflicts with built-in command "usage"`)

	testCollision("alias_version", `package main
// Child is a subcommand `+"`app child`"+` (aka: version)
func Child() {}
`, `alias "version" on subcommand "child" conflicts with built-in command "version"`)

	// Alias conflicts with canonical command at same level
	testCollision("alias_conflicts_with_canonical_root", `package main
// Root is a subcommand `+"`app root`"+`
func Root() {}

// Child is a subcommand `+"`app child`"+` (aka: root)
func Child() {}
`, `alias "root" on subcommand "child" conflicts with subcommand "root"`)

	testCollision("alias_conflicts_with_other_canonical", `package main
// Status is a subcommand `+"`app status`"+`
func Status() {}

// Child is a subcommand `+"`app child`"+` (aka: status)
func Child() {}
`, `alias "status" on subcommand "child" conflicts with subcommand "status"`)

	// Alias conflicts with another alias at same level
	testCollision("alias_conflicts_with_other_alias", `package main
// Status is a subcommand `+"`app status`"+` (alias: s)
func Status() {}

// Child is a subcommand `+"`app child`"+` (alias: s)
func Child() {}
`, `conflicts with alias on subcommand`)

	// Duplicate alias on same command
	testCollision("duplicate_alias_on_same_command", `package main
// Status is a subcommand `+"`app status`"+` (aliases: s, s)
func Status() {}
`, `duplicate alias "s" on subcommand "status"`)

	// Root alias collisions and validation
	testCollision("alias_root_self", `package main
// App is a subcommand `+"`app`"+` (alias: app)
func App() {}
`, `alias "app" cannot alias the root command itself`)

	testCollision("alias_root_builtin_help", `package main
// App is a subcommand `+"`app`"+` (alias: help)
func App() {}
`, `alias "help" conflicts with built-in command "help"`)

	testCollision("alias_root_conflicts_with_subcommand", `package main
// App is a subcommand `+"`app`"+` (alias: child)
func App() {}

// Child is a subcommand `+"`app child`"+`
func Child() {}
`, `alias "child" on root command conflicts with subcommand "child"`)

	testCollision("alias_root_duplicate", `package main
// App is a subcommand `+"`app`"+` (aliases: run, run)
func App() {}
`, `duplicate alias "run" on root command`)

	// Default route validation
	testCollision("default_route_self", `package main
// Child is a subcommand `+"`app child`"+`
// Default route: app
func Child() {}
`, `default route cannot reference the root command itself`)

	testCollision("default_route_not_found", `package main
// Child is a subcommand `+"`app child`"+`
// Default route: nonexistent
func Child() {}
`, `default route target "nonexistent" not found in command tree`)

	testCollision("default_route_help_not_found", `package main
// Child is a subcommand `+"`app child`"+`
// Default route: help nonexistent
func Child() {}
`, `default route target "help nonexistent" not found in command tree`)

	testCollision("default_route_action_conflict", `package main
// App is a subcommand `+"`app`"+`
// Default route: child
func App() {}

// Child is a subcommand `+"`app child`"+`
func Child() {}
`, `cannot declare default route "child" when root command already has an action (App)`)
}

func TestGenerate_LegacyAPI_Compiles(t *testing.T) {
	// Verify signature exists and matches compilation
	accept := func(_ func(
		dir string,
		manDir string,
		parserName string,
		paths []string,
		recursive bool,
		force bool,
		clean bool,
		replaceTemplates []string,
		projectProvenance bool,
		timestamp bool,
		provVersion string,
		provCommit string,
		provDate string,
	) error) {
	}

	accept(Generate)
}

func TestGenerateWithFS_LegacyAPI_Compiles(t *testing.T) {
	// Verify signature exists and matches compilation
	accept := func(_ func(inputFS fs.FS, writer FileWriter, dir string, manDir string, parserName string, options *parsers.ParseOptions, force bool, clean bool, replaceTemplates []string, projectProvenance bool, timestamp bool, provVersion string, provCommit string, provDate string, ops ...any) error) {
	}

	accept(GenerateWithFS)
}

func TestGenerateCLI_ForwardsCLIParser(t *testing.T) {
	accept := func(_ func(dir string, manDir string, parserName string, cliParser string, paths []string, recursive bool, force bool, clean bool, replaceTemplates []string, projectProvenance bool, timestamp bool, provVersion string, provCommit string, provDate string) error) {
	}
	accept(GenerateCLI)
	input, expected := splitInputExpected(txtar.Parse(plusMinusFixture))
	dir := t.TempDir()
	for name, file := range input {
		data := file.Data
		if name == "app.go" {
			data = bytes.Replace(data, []byte("// CLI-Parser: plus-minus\n"), nil, 1)
		}
		writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
	}
	if err := GenerateCLI(dir, "", "commentv1", "plus-minus", nil, false, false, false, nil, false, false, "", "", ""); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "app")
	build := exec.Command("go", "build", "-o", binary, "./cmd/app")
	build.Dir = dir
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	var invocations []struct {
		Args   []string
		Stdout string
	}
	if err := json.Unmarshal(expected["invocations.json"].Data, &invocations); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(binary, invocations[1].Args...)
	if out, err := command.CombinedOutput(); err != nil || string(out) != invocations[1].Stdout {
		t.Fatalf("forwarded parser: %v output=%q", err, out)
	}
}

func TestGenerate_RuntimeUsageHelpFormatting(t *testing.T) {
	dir := t.TempDir()
	writeRuntimeFixture(t, filepath.Join(dir, "go.mod"), "module example.com/issue481\n\ngo 1.22\n")
	src := strings.Replace(issue481Source, "package main", "package issue481", 1)
	writeRuntimeFixture(t, filepath.Join(dir, "app.go"), src)

	if err := Generate(dir, "", "commentv1", nil, true, true, false, nil, false, false, "", "", ""); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	binPath := filepath.Join(dir, "app-bin")
	buildCmd := exec.Command("go", "build", "-o", binPath, "./cmd/app")
	buildCmd.Dir = dir
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build generated CLI: %v\n%s", err, out)
	}

	runCLIAtWidth := func(columns string, args ...string) string {
		t.Helper()
		cmd := exec.Command(binPath, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "COLUMNS="+columns)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("CLI %v (COLUMNS=%s) failed: %v\n%s", args, columns, err, out)
		}
		return string(out)
	}
	runCLI := func(args ...string) string {
		t.Helper()
		return runCLIAtWidth("140", args...)
	}

	rootShallow := runCLI("help")
	for _, want := range []string{
		"Short root description with {{.Injected}} literal braces.",
		`Extended help with {{printf "%s" .Exploit}} and unmatched }} or {{.`,
		"    render                      Render {{.Injected}} template output }} safely {{.",
		"    scenario",
		"    serve                       Run the primary server.",
		"    service                     Manage services.",
		"    up                          Start everything.",
		"    very-long-top-level-command Execute the long top-level command and wrap continuation lines under the description column.",
		"    help                        Print this help message",
		"    usage                       Print this usage message",
	} {
		if !strings.Contains(rootShallow, want) {
			t.Errorf("root help missing %q:\n%s", want, rootShallow)
		}
	}

	rootShallowNarrow := runCLIAtWidth("52", "help")
	wantRootNarrowWrapped := strings.Join([]string{
		"    very-long-top-level-command Execute the long",
		"                                top-level command",
		"                                and wrap",
		"                                continuation lines",
		"                                under the",
		"                                description column.",
	}, "\n")
	if !strings.Contains(rootShallowNarrow, wantRootNarrowWrapped) {
		t.Errorf("root narrow help did not wrap with hanging indent:\nwant substring:\n%s\ngot:\n%s", wantRootNarrowWrapped, rootShallowNarrow)
	}

	serviceShallow := runCLI("service", "--help")
	for _, want := range []string{
		"    silent-group",
		"    status       Show service status and health details across all configured environments.",
		"    help         Print this help message",
		"    usage        Print this usage message",
	} {
		if !strings.Contains(serviceShallow, want) {
			t.Errorf("service --help missing %q:\n%s", want, serviceShallow)
		}
	}

	serviceDeep := runCLI("service", "help", "-deep")
	for _, want := range []string{
		"    service silent-group",
		"    service silent-group deep-leaf-command Deep nested leaf action.",
		"    service status                         Show service status and health details across all configured environments.",
		"    help                                   Print this help message",
		"    usage                                  Print this usage message",
	} {
		if !strings.Contains(serviceDeep, want) {
			t.Errorf("service help -deep missing %q:\n%s", want, serviceDeep)
		}
	}

	serviceDeepNarrow := runCLIAtWidth("62", "service", "help", "-deep")
	wantServiceDeepNarrow := strings.Join([]string{
		"    service status                         Show service status",
		"                                           and health details",
		"                                           across all",
		"                                           configured",
		"                                           environments.",
	}, "\n")
	if !strings.Contains(serviceDeepNarrow, wantServiceDeepNarrow) {
		t.Errorf("service deep narrow help did not wrap with hanging indent:\nwant substring:\n%s\ngot:\n%s", wantServiceDeepNarrow, serviceDeepNarrow)
	}

	serveShallow := runCLIAtWidth("64", "serve", "help")
	serveDeep := runCLIAtWidth("64", "serve", "help", "-deep")
	if serveShallow != serveDeep {
		t.Errorf("expected identical shallow and deep help for leaf command serve:\nshallow:\n%q\ndeep:\n%q", serveShallow, serveDeep)
	}
	wantServeFlagNarrow := strings.Join([]string{
		"    --port int          (default: 8080)    Port to listen on",
		"                                           when starting the",
		"                                           HTTP listener and",
		"                                           accepting client",
		"                                           connections",
	}, "\n")
	if !strings.Contains(serveShallow, wantServeFlagNarrow) {
		t.Errorf("serve narrow flag help did not wrap with hanging indent:\nwant substring:\n%s\ngot:\n%s", wantServeFlagNarrow, serveShallow)
	}
	if !strings.Contains(serveShallow, "\n    --quiet             (default: false)\n") {
		t.Errorf("serve flag without description should have no trailing spaces:\n%q", serveShallow)
	}

	serveUsageTemplate, err := os.ReadFile(filepath.Join(dir, "cmd", "app", "templates", "serve_usage.txt"))
	if err != nil {
		t.Fatalf("failed to read generated serve_usage.txt: %v", err)
	}
	if strings.Contains(string(serveUsageTemplate), ".Recursive") {
		t.Errorf("leaf command serve_usage.txt must not contain redundant .Recursive branch:\n%s", serveUsageTemplate)
	}

	serveCompact40 := runCLIAtWidth("40", "serve", "help")
	wantServeCompact40 := strings.Join([]string{
		"    --port int (default: 8080)",
		"        Port to listen on when starting",
		"        the HTTP listener and accepting",
		"        client connections",
	}, "\n")
	if !strings.Contains(serveCompact40, wantServeCompact40) {
		t.Errorf("serve COLUMNS=40 flag help did not switch to compact fallback:\nwant substring:\n%s\ngot:\n%s", wantServeCompact40, serveCompact40)
	}
	if !strings.Contains(serveCompact40, "https://service.example.com/very/long/endpoint/path/without/spaces") {
		t.Errorf("serve COLUMNS=40 truncated unbreakable URL token:\n%s", serveCompact40)
	}
	for _, line := range strings.Split(serveCompact40, "\n") {
		if strings.Contains(line, "https://service.example.com/") {
			continue
		}
		if len([]rune(line)) > 40 {
			t.Errorf("serve COLUMNS=40 line exceeded 40 columns (len=%d): %q", len([]rune(line)), line)
		}
	}
}

func TestGenerateCLICommandControlsGoGenerateDirective(t *testing.T) {
	generate := func(t *testing.T, emitGoGenerate bool) string {
		t.Helper()
		dir := t.TempDir()
		writeRuntimeFixture(t, filepath.Join(dir, "go.mod"), "module example.com/directive\n\ngo 1.22\n")
		writeRuntimeFixture(t, filepath.Join(dir, "app.go"), "package app\n\n// Root is a subcommand `app`\nfunc Root() {}\n")
		if err := GenerateCLICommand(dir, "", "commentv1", "gnu", nil, false, true, false, nil, false, false, emitGoGenerate, "", "", ""); err != nil {
			t.Fatalf("GenerateCLICommand: %v", err)
		}
		output, err := os.ReadFile(filepath.Join(dir, "cmd", "app", "main.go"))
		if err != nil {
			t.Fatalf("read generated main.go: %v", err)
		}
		return string(output)
	}

	if output := generate(t, true); !strings.Contains(output, "//go:generate") {
		t.Fatalf("--emit-go-generate=true did not emit the directive:\n%s", output)
	}
	if output := generate(t, false); strings.Contains(output, "//go:generate") {
		t.Fatalf("--emit-go-generate=false did not suppress the directive:\n%s", output)
	}
}

func TestGosubcGenerateEmitGoGenerateFlag(t *testing.T) {
	if testing.Short() {
		t.Skip("self-hosted CLI integration test")
	}

	workingDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("get working directory: %v", err)
	}
	generate := func(t *testing.T, emitGoGenerate bool) string {
		t.Helper()
		dir := t.TempDir()
		writeRuntimeFixture(t, filepath.Join(dir, "go.mod"), "module example.com/directivecli\n\ngo 1.22\n")
		writeRuntimeFixture(t, filepath.Join(dir, "app.go"), "package app\n\n// Root is a subcommand `app`\nfunc Root() {}\n")

		command := exec.Command("go", "run", "./cmd/gosubc", "gen", "--dir", dir, "--project-provenance=false", "--timestamp=false", "--emit-go-generate="+strconv.FormatBool(emitGoGenerate))
		command.Dir = workingDir
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("gosubc gen --emit-go-generate=%t: %v\n%s", emitGoGenerate, err, output)
		}

		output, err := os.ReadFile(filepath.Join(dir, "cmd", "app", "main.go"))
		if err != nil {
			t.Fatalf("read generated main.go: %v", err)
		}
		return string(output)
	}

	if output := generate(t, true); !strings.Contains(output, "//go:generate") {
		t.Fatalf("CLI --emit-go-generate=true did not emit the directive:\n%s", output)
	}
	if output := generate(t, false); strings.Contains(output, "//go:generate") {
		t.Fatalf("CLI --emit-go-generate=false did not suppress the directive:\n%s", output)
	}
}

//go:embed templates/testdata/runtime/project_owned_generation.txtar
var projectOwnedGenerationFixture []byte

func TestProjectOwnedGeneration(t *testing.T) {
	if testing.Short() {
		t.Skip("requires registered Go tools and the Go 1.22 toolchain")
	}
	checkout, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOWORK", "off")
	goRoot, err := exec.Command("go", "env", "GOROOT").CombinedOutput()
	if err != nil {
		t.Fatalf("locate the generator toolchain: %v\n%s", err, goRoot)
	}
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("SOURCE_DATE_EPOCH", "")
	modernBin := filepath.Join(strings.TrimSpace(string(goRoot)), "bin")
	t.Setenv("PATH", modernBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	run := func(t *testing.T, dir, goBin string, args ...string) string {
		t.Helper()
		cmd := exec.Command(filepath.Join(goBin, "go"), args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOROOT="+filepath.Dir(goBin), "PATH="+goBin+string(os.PathListSeparator)+os.Getenv("PATH"))
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go %v in %s: %v\n%s", args, dir, err, output)
		}
		return string(output)
	}
	read := func(t *testing.T, name string) string {
		t.Helper()
		content, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}

	archive := txtar.Parse(projectOwnedGenerationFixture)
	for _, isolated := range []bool{false, true} {
		name := "registered"
		if isolated {
			name = "isolated"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			var wantGreeting string
			for _, file := range archive.Files {
				if input, ok := strings.CutPrefix(file.Name, "input/"); ok {
					writeRuntimeFixture(t, filepath.Join(dir, input), string(file.Data))
				} else if file.Name == "expected/greeting.stdout" {
					wantGreeting = string(file.Data)
				}
			}
			app := filepath.Join(dir, "app")
			toolsDir := app
			if isolated {
				toolsDir = filepath.Join(dir, "tools")
			}

			const module = "github.com/arran4/go-subcommand"
			run(t, toolsDir, modernBin, "mod", "edit", "-replace", module+"="+checkout)
			run(t, toolsDir, modernBin, "get", "-tool", module+"/cmd/gosubc@v0.0.36")
			appMod := read(t, filepath.Join(app, "go.mod"))
			toolMod := read(t, filepath.Join(toolsDir, "go.mod"))
			toolSum := read(t, filepath.Join(toolsDir, "go.sum"))
			handwrittenPath := filepath.Join(app, "legacy", "handwritten.go")
			handwritten := read(t, handwrittenPath)
			directivePath := filepath.Join(app, "generation", "generate.go")
			directive := read(t, directivePath)
			var projectCommit string
			if isolated {
				git := func(args ...string) string {
					t.Helper()
					cmd := exec.Command("git", args...)
					cmd.Dir = app
					output, err := cmd.CombinedOutput()
					if err != nil {
						t.Fatalf("git %v: %v\n%s", args, err, output)
					}
					return strings.TrimSpace(string(output))
				}
				git("init", "--quiet")
				git("add", "go.mod")
				git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "Application module")
				projectCommit = git("rev-parse", "HEAD")
			}

			generate := func() {
				if isolated {
					run(t, toolsDir, modernBin, "tool", "gosubc", "generate", "--dir", "../app", "--path", "commands", "--config", "../app/generation/generate.mdc", "--project-provenance=true")
				} else {
					run(t, filepath.Join(app, "generation"), modernBin, "generate", ".")
				}
			}
			snapshot := func() map[string]string {
				contents := make(map[string]string)
				root := filepath.Join(app, "cmd")
				err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
					if err == nil && !entry.IsDir() {
						contents[path] = read(t, path)
					}
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
				return contents
			}
			generate()
			first := snapshot()
			generate()
			if !reflect.DeepEqual(first, snapshot()) {
				t.Fatal("generated files changed on the second invocation")
			}
			main := read(t, filepath.Join(app, "cmd", "greeting", "main.go"))
			if strings.Contains(main, "//go:generate") || !strings.Contains(main, "(devel)") {
				t.Fatalf("expected checkout provenance without a nested directive:\n%s", main)
			}
			if isolated && !strings.Contains(main, projectCommit) {
				t.Fatalf("generated provenance did not record application commit %s:\n%s", projectCommit, main)
			}
			if !isolated && !strings.Contains(read(t, filepath.Join(app, "cmd", "AGENTS.md")), "go generate ./generation") {
				t.Fatal("project regeneration command is missing from generated guidance")
			}
			if read(t, handwrittenPath) != handwritten || read(t, directivePath) != directive {
				t.Fatal("generation changed a handwritten source file")
			}

			appBin := modernBin
			if isolated {
				find := exec.Command(filepath.Join(modernBin, "go"), "env", "GOROOT")
				find.Dir = app
				find.Env = append(os.Environ(), "GOTOOLCHAIN=go1.22.12")
				location, err := find.CombinedOutput()
				if err != nil {
					t.Fatalf("select Go 1.22.12: %v\n%s", err, location)
				}
				appBin = filepath.Join(strings.TrimSpace(string(location)), "bin")
				if version := run(t, app, appBin, "version"); !strings.HasPrefix(version, "go version go1.22.12 ") {
					t.Fatalf("expected the independent Go 1.22 compiler, got %q", version)
				} else {
					t.Log(strings.TrimSpace(version))
				}
				if _, err := os.Stat(filepath.Join(app, "go.sum")); !os.IsNotExist(err) {
					t.Fatalf("isolated generation created go.sum or failed to inspect it: %v", err)
				}
			}
			run(t, app, appBin, "test", "./...")
			if got := run(t, app, appBin, "run", "./cmd/greeting", "hello", "-name", "Codex"); got != wantGreeting {
				t.Fatalf("greeting output = %q, want %q", got, wantGreeting)
			}
			if deps := run(t, app, appBin, "list", "-deps", "./cmd/greeting"); strings.Contains(deps, module) {
				t.Fatalf("generated application imports the generator:\n%s", deps)
			}
			if read(t, filepath.Join(app, "go.mod")) != appMod || read(t, filepath.Join(toolsDir, "go.mod")) != toolMod ||
				read(t, filepath.Join(toolsDir, "go.sum")) != toolSum {
				t.Fatal("generation or compilation modified module metadata")
			}
		})
	}
}

func TestGenerate_ManWhitespace(t *testing.T) {
	fsys := fstest.MapFS{
		"go.mod":      &fstest.MapFile{Data: []byte("module example.com/app\n\ngo 1.25.0\n")},
		"main.go":     &fstest.MapFile{Data: []byte("package main\n\n// Root is a subcommand `app` -- application root\nfunc Root() {}\n")},
		"pkg1/cmd.go": &fstest.MapFile{Data: []byte("package pkg1\n\n// Cmd1 is a subcommand `app cmd1` -- test command\n// Flags:\n//\tparam1: (default: \"foo\") Parameter 1\n//\tparam2: Parameter 2\n//\tlabel: --label (default: nil) Optional label.\nfunc Cmd1(param1 string, param2 int, label *string) {}\n")},
	}

	generate := func() []byte {
		t.Helper()
		writer := NewCollectingFileWriter()
		if err := GenerateWithFS(fsys, writer, ".", "man", "commentv1", nil, false, false, nil, false, false, "", "", ""); err != nil {
			t.Fatalf("GenerateWithFS failed: %v", err)
		}
		content, ok := writer.Files["man/app-cmd1.1"]
		if !ok {
			t.Fatal("man/app-cmd1.1 was not generated")
		}
		return append([]byte(nil), content...)
	}

	first := generate()
	second := generate()
	if string(first) != string(second) {
		t.Fatal("repeated man-page generation was not byte-for-byte stable")
	}

	output := string(first)
	if !strings.Contains(output, "\n[param1] [param2] [label]\n") {
		t.Fatalf("synopsis parameters are not separated correctly:\n%s", output)
	}

	if !strings.Contains(output, `.BR \-\-label *string`+"\nOptional label. (default: <unset>)") || strings.Contains(output, "(default: nil)") {
		t.Fatalf("pointer flag man page misrepresents an unset default:\n%s", output)
	}
	sawDefault := false
	sawNoDefault := false
	for i, line := range strings.Split(output, "\n") {
		if strings.TrimRight(line, " \t") != line {
			t.Errorf("line %d has trailing whitespace: %q", i+1, line)
		}
		if strings.Contains(line, "Parameter 1") {
			sawDefault = true
			if !strings.Contains(line, "(default:") {
				t.Errorf("defaulted option lost its default: %q", line)
			}
		}
		if strings.Contains(line, "Parameter 2") {
			sawNoDefault = true
			if strings.Contains(line, "(default:") {
				t.Errorf("option without a default gained one: %q", line)
			}
		}
	}
	if !sawDefault || !sawNoDefault {
		t.Fatalf("expected both defaulted and non-defaulted option descriptions:\n%s", output)
	}
}

//go:embed templates/testdata/issue524.go.txtar
var noCommandFixture []byte

//go:embed testdata/issue524_process_test.go
var noCommandProcessTests string

func TestGenerateNoCommandPolicy(t *testing.T) {
	archive := txtar.Parse(noCommandFixture)
	input, expected := splitInputExpected(archive)
	var invocations []struct {
		Args                       []string
		Stdout, Stderr, StderrFile string
		Status                     int
	}
	if err := json.Unmarshal(expected["invocations.json"].Data, &invocations); err != nil {
		t.Fatal(err)
	}
	var golden []byte
	for _, file := range archive.Files {
		if file.Name == "output.go" {
			golden = file.Data
		}
	}
	for _, backend := range []string{"gnu", "go-flag"} {
		var equivalent, emptyEquivalent map[string][]byte
		for _, variant := range []string{"go", "config", "empty-go", "empty-config", "omitted"} {
			t.Run(backend+"/"+variant, func(t *testing.T) {
				empty := strings.HasPrefix(variant, "empty-")
				configured := strings.HasSuffix(variant, "config")
				scenario := fstest.MapFS{"go.mod": input["go.mod"]}
				if !empty {
					scenario["commands.go"] = input["commands.go"]
				}
				options := GenerateOptions{CLIParser: backend}
				if configured {
					config, err := LoadGenerateConfigFS(input, "gosubc.mdc")
					if err != nil {
						t.Fatal(err)
					}
					options.CommandDeclarations = config.CommandDeclarations
				} else {
					data := input["metadata.go"].Data
					if variant == "omitted" {
						data = bytes.ReplaceAll(data, []byte("// No command: error\n"), nil)
					}
					scenario["metadata.go"] = &fstest.MapFile{Data: data}
				}
				generate := func() map[string][]byte {
					writer := NewCollectingFileWriter()
					if err := GenerateWithFS(scenario, writer, ".", "", "commentv1", nil, false, false, nil, false, false, "", "", "", options); err != nil {
						t.Fatal(err)
					}
					return writer.Files
				}
				files := generate()
				if !reflect.DeepEqual(files, generate()) {
					t.Fatal("nondeterministic generation")
				}
				if variant == "go" {
					equivalent = files
				}
				if variant == "empty-go" {
					emptyEquivalent = files
				}
				if configured {
					want := equivalent
					if empty {
						want = emptyEquivalent
					}
					if !reflect.DeepEqual(files, want) {
						t.Fatal("Go and native policy generated different output")
					}
				}
				if empty && backend == "gnu" && !bytes.Equal(files["cmd/app/root.go"], golden) {
					t.Fatal("real empty policy root differs from template golden")
				}
				for name, data := range files {
					if bytes.Contains(data, []byte(`"github.com/arran4/go-subcommand"`)) {
						t.Fatalf("runtime dependency in %s", name)
					}
				}
				// Materialize only for the compiler and executable boundary.
				dir := t.TempDir()
				for name, file := range scenario {
					writeRuntimeFixture(t, filepath.Join(dir, name), string(file.Data))
				}
				for name, data := range files {
					writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
				}
				if !empty && variant != "omitted" {
					writeRuntimeFixture(t, filepath.Join(dir, "cmd/app/process_test.go"), noCommandProcessTests)
					command := exec.Command("go", "test", "./cmd/app", "-run", "TestNoCommandErrors")
					command.Dir = dir
					if out, err := command.CombinedOutput(); err != nil {
						t.Fatalf("API tests: %v\n%s", err, out)
					}
				}
				binary := filepath.Join(dir, "app")
				build := exec.Command("go", "build", "-o", binary, "./cmd/app")
				build.Dir = dir
				if out, err := build.CombinedOutput(); err != nil {
					t.Fatalf("build: %v\n%s", err, out)
				}
				for _, invocation := range invocations {
					if empty && len(invocation.Args) != 0 {
						continue
					}
					if variant == "omitted" && len(invocation.Args) != 0 {
						continue
					}
					wantStatus, wantStderr := invocation.Status, invocation.Stderr
					if variant == "omitted" {
						wantStatus = 0
						wantStderr = string(expected["root-help.stderr"].Data)
					}
					if invocation.StderrFile != "" {
						file := expected[invocation.StderrFile]
						if file == nil {
							t.Fatalf("missing snapshot %s", invocation.StderrFile)
						}
						wantStderr = string(file.Data)
					}
					command := exec.Command(binary, invocation.Args...)
					command.Dir = dir
					command.Env = append(os.Environ(), "COLUMNS=80")
					var stdout, stderr bytes.Buffer
					command.Stdout, command.Stderr = &stdout, &stderr
					err := command.Run()
					status := 0
					if err != nil {
						if exit, ok := err.(*exec.ExitError); ok {
							status = exit.ExitCode()
						} else {
							t.Fatal(err)
						}
					}
					gotStderr := strings.ReplaceAll(stderr.String(), binary, "app")
					if status != wantStatus || stdout.String() != invocation.Stdout || gotStderr != wantStderr {
						t.Errorf("%v: status=%d stdout=%q stderr=%q; want status=%d stdout=%q stderr=%q", invocation.Args, status, stdout.String(), gotStderr, wantStatus, invocation.Stdout, wantStderr)
					}
				}
			})
		}
	}
}

func TestGenerateNoCommandConflicts(t *testing.T) {
	input, _ := splitInputExpected(txtar.Parse(noCommandFixture))
	for _, tc := range []struct{ name, text, source, want string }{
		{"action", "No command: error", "root-action.go", "conflicts with a root action"},
		{"action annotation", "", "action-policy.go", "conflicts with an executable action"},
		{"route", "No command: error\nDefault route: run", "", "conflicts with a root action or Default route"},
		{"help route", "No command: error\nDefault route: help run", "", "conflicts with a root action or Default route"},
		{"default child", "No command: error", "default-child.go", "conflicts with a root action or Default route"},
		{"unknown policy", "No command: ignore", "", "unsupported No command policy"},
		{"empty policy", "No command:", "", "empty metadata directive"},
		{"duplicate", "No command: error\nNo command: error", "", "duplicate metadata directive"},
		{"untyped root flag", "No command: error\nFlags:\n  name: --name", "", "cannot declare flags"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scenario := fstest.MapFS{"go.mod": input["go.mod"], "commands.go": input["commands.go"]}
			if tc.source != "" {
				scenario[tc.source] = input[tc.source]
			}
			var declarations []parsers.CommandDeclaration
			if tc.text != "" {
				declarations = []parsers.CommandDeclaration{{Kind: "command", Path: "app", Text: tc.text, Filename: "gosubc.mdc", Line: 7}}
			}
			writer := NewCollectingFileWriter()
			err := GenerateWithFS(scenario, writer, ".", "", "commentv1", nil, false, false, nil, false, false, "", "", "", GenerateOptions{CommandDeclarations: declarations})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error=%v want %q", err, tc.want)
			}
			if !strings.Contains(err.Error(), ":") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
			if len(writer.Files) != 0 || len(writer.Dirs) != 0 {
				t.Fatal("invalid policy wrote output")
			}
		})
	}
}

//go:embed templates/testdata/issue516.go.txtar
var metadataFixture []byte

func TestGenerateCommandMetadata(t *testing.T) {
	archive := txtar.Parse(metadataFixture)
	input, expected := splitInputExpected(archive)
	config, err := LoadGenerateConfigFS(input, "gosubc.mdc")
	if err != nil {
		t.Fatal(err)
	}
	var invocations []struct {
		Args     []string
		Variants []string
		Children bool
		Stdout   string
		Status   int
		Help     bool
		Error    string
	}
	if err := json.Unmarshal(expected["invocations.json"].Data, &invocations); err != nil {
		t.Fatal(err)
	}
	var rootGolden []byte
	for _, f := range archive.Files {
		if f.Name == "output.go" {
			rootGolden = f.Data
		}
	}
	for _, backend := range []string{"gnu", "go-flag"} {
		var equivalent map[string][]byte
		for _, variant := range []string{"implicit", "go-metadata", "config-metadata", "action", "combined", "empty-go", "empty-config", "default-route", "help-default"} {
			t.Run(backend+"/"+variant, func(t *testing.T) {
				empty := strings.HasPrefix(variant, "empty-")
				action := variant == "action" || variant == "combined"
				metadata := variant != "implicit" && variant != "action"
				scenario := fstest.MapFS{"go.mod": input["go.mod"]}
				if !empty {
					scenario["commands.go"] = input["commands.go"]
				}
				if action {
					scenario["root-action.go"] = input["root-action.go"]
				}
				if variant == "go-metadata" {
					scenario["metadata.go"] = input["metadata.go"]
				}
				if variant == "empty-go" {
					rootSource, _, _ := strings.Cut(string(input["metadata.go"].Data), "\n// Config")
					scenario["metadata.go"] = &fstest.MapFile{Data: []byte(rootSource)}
				}
				var declarations []parsers.CommandDeclaration
				if metadata && !empty {
					for _, declaration := range config.CommandDeclarations {
						if variant == "go-metadata" && declaration.Kind == "command" {
							continue
						}
						if declaration.Kind == "command" && declaration.Path == "app" {
							if variant == "default-route" {
								declaration.Text += "\nDefault route: config show\n"
							}
							if variant == "help-default" {
								declaration.Text += "\nDefault route: help config show\n"
							}
						}
						declarations = append(declarations, declaration)
					}
				} else if variant == "empty-config" {
					for _, declaration := range config.CommandDeclarations {
						if declaration.Kind == "command" && declaration.Path == "app" {
							declarations = append(declarations, declaration)
						}
					}
				}
				generate := func() map[string][]byte {
					writer := NewCollectingFileWriter()
					options := GenerateOptions{CLIParser: backend, SuppressGoGenerate: true, CommandDeclarations: declarations}
					if err := GenerateWithFS(scenario, writer, ".", "man", "commentv1", nil, false, false, nil, false, false, "", "", "", scenario, options); err != nil {
						t.Fatal(err)
					}
					return writer.Files
				}
				files := generate()
				if !reflect.DeepEqual(files, generate()) {
					t.Fatal("non-deterministic metadata generation")
				}
				if variant == "go-metadata" {
					equivalent = files
				}
				if variant == "config-metadata" && !reflect.DeepEqual(equivalent, files) {
					t.Fatal("Go and native metadata produce different generated files")
				}
				if empty && backend == "gnu" && !bytes.Equal(rootGolden, files["cmd/app/root.go"]) {
					t.Fatal("real generated root differs from inspectable golden")
				}
				if !action && bytes.Contains(files["cmd/app/root.go"], []byte("c.CommandAction = func")) {
					t.Fatal("metadata registered a root action")
				}
				if metadata && !empty {
					if !bytes.Contains(files["man/app.1"], []byte(".SH EXAMPLES\napp generate")) || !bytes.Contains(files["man/app-config.1"], []byte("app config show")) || !bytes.Contains(files["man/app.1"], []byte("Literal {{braces}} remain text.")) {
						t.Fatal("metadata/documentation missing from manual pages")
					}
					if bytes.Contains(files["man/app.1"], []byte(".TH APP-")) {
						t.Fatal("root man name has a spurious hyphen")
					}
				}
				// Only the actual Go compiler and process tests need disk materialization.
				dir := t.TempDir()
				for name, file := range scenario {
					writeRuntimeFixture(t, filepath.Join(dir, name), string(file.Data))
				}
				for name, data := range files {
					if strings.HasSuffix(name, ".go") && bytes.Contains(data, []byte(`"github.com/arran4/go-subcommand"`)) {
						t.Fatalf("runtime generator dependency in %s", name)
					}
					writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
				}
				binary := filepath.Join(dir, "app")
				build := exec.Command("go", "build", "-o", binary, "./cmd/app")
				build.Dir = dir
				if out, err := build.CombinedOutput(); err != nil {
					t.Fatalf("build: %v\n%s", err, out)
				}
				for _, invocation := range invocations {
					if invocation.Children && empty {
						continue
					}
					if len(invocation.Variants) != 0 && !slices.Contains(invocation.Variants, variant) {
						continue
					}
					command := exec.Command(binary, invocation.Args...)
					command.Dir = dir
					command.Env = append(os.Environ(), "COLUMNS=80")
					var stdout, stderr bytes.Buffer
					command.Stdout, command.Stderr = &stdout, &stderr
					err := command.Run()
					status := 0
					if err != nil {
						if exit, ok := err.(*exec.ExitError); ok {
							status = exit.ExitCode()
						} else {
							t.Fatal(err)
						}
					}
					if status != invocation.Status || stdout.String() != invocation.Stdout {
						t.Errorf("%v: status=%d stdout=%q stderr=%q", invocation.Args, status, stdout.String(), stderr.String())
					}
					if invocation.Help {
						if !strings.HasPrefix(stderr.String(), "Usage: app") {
							t.Errorf("%v: missing help: %q", invocation.Args, stderr.String())
						}
						if metadata && !empty && (len(invocation.Args) == 0 || reflect.DeepEqual(invocation.Args, []string{"--help"})) && !strings.Contains(stderr.String(), "Literal {{braces}} remain text.") {
							if variant != "help-default" {
								t.Errorf("root appendix not preserved: %s", stderr.String())
							}
						}
						if (len(invocation.Args) == 0 || reflect.DeepEqual(invocation.Args, []string{"--help"})) && variant != "help-default" && variant != "default-route" {
							key := variant
							if key == "config-metadata" {
								key = "go-metadata"
							}
							if key == "empty-config" {
								key = "empty-go"
							}
							name := "root-" + key + ".stderr"
							golden := expected[name]
							if golden == nil || string(golden.Data) != stderr.String() {
								t.Errorf("snapshot %s: %q", name, stderr.String())
							}
						}
					} else if invocation.Error == "" && stderr.Len() != 0 {
						t.Errorf("unexpected stderr: %q", stderr.String())
					}
					if invocation.Error != "" && !strings.HasSuffix(stderr.String(), "Error: "+invocation.Error+"\n") {
						t.Errorf("error output=%q", stderr.String())
					}
				}
			})
		}
	}
}

func TestGenerateMetadataValidationBeforeOutput(t *testing.T) {
	input, _ := splitInputExpected(txtar.Parse(metadataFixture))
	for _, tc := range []struct {
		name, want   string
		declarations []parsers.CommandDeclaration
		action       bool
	}{
		{"duplicate", "duplicate command metadata", []parsers.CommandDeclaration{{Kind: "command", Path: "app", Filename: "a.mdc", Line: 1}, {Kind: "command", Path: "app", Filename: "b.mdc", Line: 4}}, false},
		{"unknown topic", "does not exist", []parsers.CommandDeclaration{{Kind: "markdown", Path: "app missing", Text: "help", Filename: "project.mdc", Line: 5}}, false},
		{"duplicate manual", "duplicate man section", []parsers.CommandDeclaration{{Kind: "man", Path: "app", Section: "EXAMPLES", Filename: "project.mdc", Line: 5}, {Kind: "man", Path: "app", Section: "EXAMPLES", Filename: "project.mdc", Line: 8}}, false},
		{"manual conflict", "built-in section", []parsers.CommandDeclaration{{Kind: "man", Path: "app", Section: "DESCRIPTION", Filename: "project.mdc", Line: 5}}, false},
		{"unknown kind", "unsupported declaration kind", []parsers.CommandDeclaration{{Kind: "shell", Path: "app", Filename: "project.mdc", Line: 5}}, false},
		{"action route conflict", "already has an action", []parsers.CommandDeclaration{{Kind: "command", Path: "app", Text: "Default route: config show", Filename: "project.mdc", Line: 5}}, true},
		{"invalid route", "not found", []parsers.CommandDeclaration{{Kind: "command", Path: "app", Text: "Default route: missing", Filename: "project.mdc", Line: 5}}, false},
		{"root alias without action", "without an action", []parsers.CommandDeclaration{{Kind: "command", Path: "app", Text: "Aliases: alternate", Filename: "project.mdc", Line: 5}}, false},
		{"typed metadata flag", "cannot declare flags", []parsers.CommandDeclaration{{Kind: "command", Path: "app", Text: "Flags:\n  name: string --name", Filename: "project.mdc", Line: 5}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scenario := fstest.MapFS{"go.mod": input["go.mod"], "commands.go": input["commands.go"]}
			if tc.action {
				scenario["root-action.go"] = input["root-action.go"]
			}
			writer := NewCollectingFileWriter()
			// Keep these invalid-input cases in memory. The CLI test separately
			// verifies preservation of real old output with --clean selected.
			err := GenerateWithFS(scenario, writer, "/nonexistent/metadata-validation", "", "commentv1", nil, false, true, nil, false, false, "", "", "", GenerateOptions{CommandDeclarations: tc.declarations})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error=%v want %q", err, tc.want)
			}
			if len(writer.Files) != 0 || len(writer.Dirs) != 0 {
				t.Fatal("invalid metadata wrote output")
			}
		})
	}
}

func TestGenerateConfiguredMetadataCLI(t *testing.T) {
	input, _ := splitInputExpected(txtar.Parse(metadataFixture))
	project := t.TempDir()
	for name, file := range input {
		if name == "metadata.go" || name == "root-action.go" {
			continue
		}
		writeRuntimeFixture(t, filepath.Join(project, name), string(file.Data))
	}
	generate := func() ([]byte, error) {
		command := exec.Command("go", "run", "./cmd/gosubc", "generate", "--dir", project, "--config", filepath.Join(project, "gosubc.mdc"), "--man-dir", filepath.Join(project, "man"), "--clean", "--project-provenance=false", "--timestamp=false")
		return command.CombinedOutput()
	}
	snapshot := func() map[string]string {
		t.Helper()
		result := make(map[string]string)
		for _, directory := range []string{"cmd", "man"} {
			err := fs.WalkDir(os.DirFS(project), directory, func(name string, entry fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				if entry.IsDir() {
					return nil
				}
				content, err := os.ReadFile(filepath.Join(project, name))
				if err != nil {
					return err
				}
				result[name] = string(content)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	if out, err := generate(); err != nil {
		t.Fatalf("configured CLI generation: %v\n%s", err, out)
	}
	first := snapshot()
	if out, err := generate(); err != nil {
		t.Fatalf("second configured generation: %v\n%s", err, out)
	}
	if !reflect.DeepEqual(first, snapshot()) {
		t.Fatal("CLI regeneration changed output")
	}
	binary := filepath.Join(project, "app")
	build := exec.Command("go", "build", "-o", binary, "./cmd/app")
	build.Dir = project
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	command := exec.Command(binary, "c", "show")
	if out, err := command.CombinedOutput(); err != nil || string(out) != "show\n" {
		t.Fatalf("metadata alias: %v output=%q", err, out)
	}
	writeRuntimeFixture(t, filepath.Join(project, "gosubc.mdc"), "format-version: 1\n# Commands\n```command: app\nFlags:\n  name: --name\n```\n")
	if out, err := generate(); err == nil || !bytes.Contains(out, []byte("cannot declare flags")) {
		t.Fatalf("invalid metadata: %v output=%q", err, out)
	}
	if !reflect.DeepEqual(first, snapshot()) {
		t.Fatal("invalid --clean request removed or changed existing output")
	}
}

//go:embed templates/testdata/issue523.go.txtar
var typedErrorsFixture []byte

//go:embed testdata/issue523_process_test.go
var typedErrorsProcessTests string

func TestGenerateTypedErrors(t *testing.T) {
	archive := txtar.Parse(typedErrorsFixture)
	input, expected := splitInputExpected(archive)
	var invocations []struct {
		Args       []string
		Stdout     string
		Stderr     json.RawMessage
		StderrFile string
		Status     int
		Help       bool
	}
	if err := json.Unmarshal(expected["invocations.json"].Data, &invocations); err != nil {
		t.Fatal(err)
	}
	var errorGolden []byte
	for _, f := range archive.Files {
		if f.Name == "output.go" {
			errorGolden = f.Data
		}
	}
	for _, backend := range []string{"gnu", "go-flag", "gnu-cmd-package"} {
		t.Run(backend, func(t *testing.T) {
			parserBackend := strings.TrimSuffix(backend, "-cmd-package")
			scenarioInput := fstest.MapFS{}
			for name, file := range input {
				scenarioInput[name] = file
			}
			if backend == "gnu-cmd-package" {
				scenarioInput["app.go"] = &fstest.MapFile{Data: []byte(strings.Replace(string(input["app.go"].Data), "package app", "package cmd", 1))}
			}
			generate := func() map[string][]byte {
				writer := NewCollectingFileWriter()
				if err := GenerateWithFS(scenarioInput, writer, ".", "", "commentv1", nil, false, false, nil, false, false, "", "", "", scenarioInput, GenerateOptions{CLIParser: parserBackend}); err != nil {
					t.Fatal(err)
				}
				return writer.Files
			}
			files := generate()
			if !reflect.DeepEqual(files, generate()) {
				t.Fatal("nondeterministic generation")
			}
			if !bytes.Equal(files["cmd/errors.go"], errorGolden) {
				t.Fatal("actual generated error contract differs from inspectable golden")
			}
			for name, data := range files {
				if strings.Contains(string(data), `"github.com/arran4/go-subcommand"`) {
					t.Fatalf("runtime generator dependency in %s", name)
				}
				if name != "cmd/app/main.go" && bytes.Contains(data, []byte("os.Exit(")) {
					t.Fatalf("process exit outside main in %s", name)
				}
			}
			// Disk materialization is limited to the Go compiler/process boundary.
			dir := t.TempDir()
			for name, f := range scenarioInput {
				writeRuntimeFixture(t, filepath.Join(dir, name), string(f.Data))
			}
			for name, data := range files {
				writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
			}
			writeRuntimeFixture(t, filepath.Join(dir, "cmd/app/process_test.go"), typedErrorsProcessTests)
			tests := exec.Command("go", "test", "./cmd/app", "-run", "TestTypedUsageErrors|TestGeneratedProcessErrors|TestGoFlagGrammarParity")
			tests.Dir = dir
			if out, err := tests.CombinedOutput(); err != nil {
				t.Fatalf("generated API tests: %v\n%s", err, out)
			}
			binary := filepath.Join(dir, "app")
			build := exec.Command("go", "build", "-o", binary, "./cmd/app")
			build.Dir = dir
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("build: %v\n%s", err, out)
			}
			for _, invocation := range invocations {
				command := exec.Command(binary, invocation.Args...)
				command.Dir = dir
				command.Env = append(os.Environ(), "COLUMNS=80")
				var stdout, stderr bytes.Buffer
				command.Stdout, command.Stderr = &stdout, &stderr
				err := command.Run()
				status := 0
				if err != nil {
					if exit, ok := err.(*exec.ExitError); ok {
						status = exit.ExitCode()
					} else {
						t.Fatal(err)
					}
				}
				if status != invocation.Status || stdout.String() != invocation.Stdout {
					t.Errorf("%v: status=%d stdout=%q stderr=%q", invocation.Args, status, stdout.String(), stderr.String())
				}
				if invocation.Help {
					if !strings.HasPrefix(stderr.String(), "Usage:") || strings.Contains(stderr.String(), "Error:") {
						t.Errorf("%v: help=%q", invocation.Args, stderr.String())
					}
				}
				want := ""
				if invocation.StderrFile != "" {
					file, ok := expected[invocation.StderrFile]
					if !ok {
						t.Fatalf("missing expected stderr %s", invocation.StderrFile)
					}
					want = string(file.Data)
				}
				if len(invocation.Stderr) != 0 {
					if invocation.Stderr[0] == '{' {
						var alternatives map[string]string
						if err := json.Unmarshal(invocation.Stderr, &alternatives); err != nil {
							t.Fatal(err)
						}
						want = alternatives[parserBackend]
					} else if err := json.Unmarshal(invocation.Stderr, &want); err != nil {
						t.Fatal(err)
					}
				}
				if strings.ReplaceAll(stderr.String(), binary, "app") != want {
					t.Errorf("%v: stderr=%q want=%q", invocation.Args, stderr.String(), want)
				}
			}
		})
	}
}

func TestGenerateOptionalValueDirect(t *testing.T) {
	dir := t.TempDir()
	writeRuntimeFixture(t, filepath.Join(dir, "go.mod"), "module example.com/optional\n\ngo 1.22\n")
	writeRuntimeFixture(t, filepath.Join(dir, "app.go"), optionalValueSource)
	if err := Generate(dir, "", "commentv1", nil, false, false, false, nil, false, false, "", "", ""); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	bin := filepath.Join(dir, "app")
	build := exec.Command("go", "build", "-o", bin, "./cmd/app")
	build.Dir = dir
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build generated optional-value app: %v\n%s", err, output)
	}
	for _, test := range []struct {
		args []string
		want string
	}{
		{nil, "label=\"\" verbose=false"},
		{[]string{"--label"}, "label=\"\" verbose=false"},
		{[]string{"--label="}, "label=\"\" verbose=false"},
		{[]string{"--label=zero"}, "label=\"zero\" verbose=false"},
		{[]string{"-lblue"}, "label=\"blue\" verbose=false"},
		{[]string{"numeric", "--big", "--ports", "-t5s"}, "big=0 ports=[0] timeout=5s rate=<nil> ratio=<nil> speed=<nil> defCount=<nil>"},
		{[]string{"numeric", "-b=123", "-p443", "-r3.14"}, "big=123 ports=[443] timeout=<nil> rate=3.14 ratio=<nil> speed=<nil> defCount=<nil>"},
		{[]string{"numeric", "--ports", "-p80", "-p", "-p=443"}, "big=<nil> ports=[0 80 0 443] timeout=<nil> rate=<nil> ratio=<nil> speed=<nil> defCount=<nil>"},
		{[]string{"numeric", "--def-count"}, "big=<nil> ports=[] timeout=<nil> rate=<nil> ratio=<nil> speed=<nil> defCount=50"},
	} {
		run := exec.Command(bin, test.args...)
		output, err := run.CombinedOutput()
		if err != nil || strings.TrimSpace(string(output)) != test.want {
			t.Fatalf("run %v = %q, %v; want %q", test.args, output, err, test.want)
		}
	}
}

func TestGenerateOptionalValueFlagRuntime(t *testing.T) {
	archive := txtar.Parse(optionalValueRuntimeFixture)
	input, expected := splitInputExpected(archive)
	var invocations []struct {
		Args       []string
		Stdout     string
		Stderr     string
		StderrFile string
		Status     int
	}
	if err := json.Unmarshal(expected["invocations.json"].Data, &invocations); err != nil {
		t.Fatal(err)
	}

	// 1. Verify Go-flag rejects optional-value flag on generation
	goFlagWriter := NewCollectingFileWriter()
	err := GenerateWithFS(input, goFlagWriter, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{CLIParser: "go-flag"})
	if err == nil || !strings.Contains(err.Error(), "optional-value flag") || !strings.Contains(err.Error(), "unsupported by go-flag") {
		t.Fatalf("expected go-flag rejection error, got: %v", err)
	}

	// 2. Generate with GNU parser
	generate := func() map[string][]byte {
		writer := NewCollectingFileWriter()
		if err := GenerateWithFS(input, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{CLIParser: "gnu"}); err != nil {
			t.Fatal(err)
		}
		return writer.Files
	}
	files := generate()
	if !reflect.DeepEqual(files, generate()) {
		t.Fatal("nondeterministic generation")
	}

	// 3. Verify no runtime dependency on gosubc
	for name, data := range files {
		if strings.Contains(string(data), `"github.com/arran4/go-subcommand"`) {
			t.Fatalf("runtime generator dependency in %s", name)
		}
	}

	// Update golden files if requested
	if *updateGolden {
		var buf bytes.Buffer
		buf.WriteString(strings.TrimSpace(string(archive.Comment)) + "\n")
		for _, f := range archive.Files {
			if strings.HasPrefix(f.Name, "input/") || f.Name == "expected/invocations.json" {
				buf.WriteString(string(txtar.Format(&txtar.Archive{Files: []txtar.File{f}})))
			}
		}
		for _, name := range []string{"root.go", "scalar.go", "pointers.go", "slices.go", "scope.go", "convert.go", "custom.go", "numeric.go"} {
			buf.WriteString(string(txtar.Format(&txtar.Archive{Files: []txtar.File{{
				Name: "expected/" + name,
				Data: files["cmd/app/"+name],
			}}})))
		}
		// Materialize and run --help to capture root-help.stderr
		dir := t.TempDir()
		for name, file := range input {
			writeRuntimeFixture(t, filepath.Join(dir, name), string(file.Data))
		}
		for name, data := range files {
			writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
		}
		binary := filepath.Join(dir, "app")
		build := exec.Command("go", "build", "-o", binary, "./cmd/app")
		build.Dir = dir
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build: %v\n%s", err, out)
		}
		cmd := exec.Command(binary, "--help")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "COLUMNS=80")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		_ = cmd.Run()
		buf.WriteString(string(txtar.Format(&txtar.Archive{Files: []txtar.File{{
			Name: "expected/root-help.stderr",
			Data: []byte(strings.ReplaceAll(stderr.String(), binary, "app")),
		}}})))
		if err := os.WriteFile("templates/testdata/runtime/issue401_optional_value.txtar", buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Log("updated issue401_optional_value.txtar")
		return
	}

	// 4. Verify golden files in expected/
	for _, name := range []string{"root.go", "scalar.go", "pointers.go", "slices.go", "scope.go", "convert.go", "custom.go", "numeric.go"} {
		golden, ok := expected[name]
		if !ok {
			t.Fatalf("missing expected golden %s", name)
		}
		generated, ok := files["cmd/app/"+name]
		if !ok {
			t.Fatalf("missing generated file cmd/app/%s", name)
		}
		if !bytes.Equal(generated, golden.Data) {
			t.Fatalf("generated %s differs from golden:\n%s", name, string(generated))
		}
	}

	// 5. Build and execute invocations
	dir := t.TempDir()
	for name, file := range input {
		writeRuntimeFixture(t, filepath.Join(dir, name), string(file.Data))
	}
	for name, data := range files {
		writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
	}
	binary := filepath.Join(dir, "app")
	build := exec.Command("go", "build", "-o", binary, "./cmd/app")
	build.Dir = dir
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	for _, invocation := range invocations {
		command := exec.Command(binary, invocation.Args...)
		command.Dir = dir
		command.Env = append(os.Environ(), "COLUMNS=80")
		var stdout, stderr bytes.Buffer
		command.Stdout, command.Stderr = &stdout, &stderr
		err := command.Run()
		status := 0
		if err != nil {
			if exit, ok := err.(*exec.ExitError); ok {
				status = exit.ExitCode()
			} else {
				t.Fatal(err)
			}
		}
		wantStderr := invocation.Stderr
		if invocation.StderrFile != "" {
			file, ok := expected[invocation.StderrFile]
			if !ok {
				t.Fatalf("missing expected stderr file %s", invocation.StderrFile)
			}
			wantStderr = string(file.Data)
		}
		gotStderr := strings.ReplaceAll(stderr.String(), binary, "app")
		if status != invocation.Status || stdout.String() != invocation.Stdout || gotStderr != wantStderr {
			t.Errorf("%v: status=%d stdout=%q stderr=%q; want status=%d stdout=%q stderr=%q",
				invocation.Args, status, stdout.String(), gotStderr, invocation.Status, invocation.Stdout, wantStderr)
		}
	}
}

func TestOptionalValueRejectsGoFlagBackend(t *testing.T) {
	param := &model.FunctionParameter{Name: "label", OptionalValue: true}
	command := &model.Command{MainCmdName: "app", Parameters: []*model.FunctionParameter{param}, CLIParser: "go-flag"}
	err := resolveCLIParsers([]*model.Command{command}, "gnu")
	if err == nil || !strings.Contains(err.Error(), "unsupported by go-flag") {
		t.Fatalf("expected go-flag rejection error, got: %v", err)
	}

	subCmd := &model.SubCommand{SubCommandName: "sub", Parameters: []*model.FunctionParameter{param}, CLIParser: "go-flag"}
	rootCmd := &model.Command{MainCmdName: "app", SubCommands: []*model.SubCommand{subCmd}, CLIParser: "gnu"}
	err = resolveCLIParsers([]*model.Command{rootCmd}, "gnu")
	if err == nil || !strings.Contains(err.Error(), "unsupported by go-flag") {
		t.Fatalf("expected subcommand go-flag rejection error, got: %v", err)
	}
}

func TestUnmatchedArgvRejectsNonPlusMinusBackends(t *testing.T) {
	for _, backend := range []string{"gnu", "go-flag"} {
		t.Run("root_"+backend, func(t *testing.T) {
			param := &model.FunctionParameter{Name: "args", Type: "[]string", IsUnmatchedArgv: true}
			command := &model.Command{MainCmdName: "app", Parameters: []*model.FunctionParameter{param}, CLIParser: backend}
			err := resolveCLIParsers([]*model.Command{command}, "plus-minus")
			if err == nil || !strings.Contains(err.Error(), "(unmatched) argv filter is only supported with CLI-Parser: plus-minus") {
				t.Fatalf("expected plus-minus rejection error for %s, got: %v", backend, err)
			}
		})

		t.Run("subcommand_"+backend, func(t *testing.T) {
			param := &model.FunctionParameter{Name: "args", Type: "[]string", IsUnmatchedArgv: true}
			subCmd := &model.SubCommand{SubCommandName: "sub", Parameters: []*model.FunctionParameter{param}, CLIParser: backend}
			rootCmd := &model.Command{MainCmdName: "app", SubCommands: []*model.SubCommand{subCmd}, CLIParser: "plus-minus"}
			err := resolveCLIParsers([]*model.Command{rootCmd}, "plus-minus")
			if err == nil || !strings.Contains(err.Error(), "(unmatched) argv filter is only supported with CLI-Parser: plus-minus") {
				t.Fatalf("expected subcommand plus-minus rejection error for %s, got: %v", backend, err)
			}
		})
	}
}

//go:embed templates/testdata/runtime/issue550_unmatched.txtar
var issue550UnmatchedFixture []byte

func TestGenerateIssue550Unmatched(t *testing.T) {
	ar := txtar.Parse(issue550UnmatchedFixture)
	input, expected := splitInputExpected(ar)
	writer := NewCollectingFileWriter()
	if err := GenerateWithFS(input, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", ""); err != nil {
		t.Fatal(err)
	}
	files := writer.Files

	writer2 := NewCollectingFileWriter()
	if err := GenerateWithFS(input, writer2, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", ""); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(files, writer2.Files) {
		t.Fatal("nondeterministic generation")
	}

	dir := t.TempDir()
	for name, file := range input {
		writeRuntimeFixture(t, filepath.Join(dir, name), string(file.Data))
	}
	for name, data := range files {
		writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
	}

	contractTestCode := `package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestIssue550Contract_Types(t *testing.T) {
	root, err := NewRoot("app", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	rootVal := reflect.ValueOf(root).Elem()
	argsField := rootVal.FieldByName("args")
	if !argsField.IsValid() {
		t.Fatal("expected args field on RootCmd")
	}
	if argsField.Type() != reflect.TypeOf([]string(nil)) {
		t.Fatalf("expected args to have type []string, got %v", argsField.Type())
	}

	vol := root.NewVolume()
	volVal := reflect.ValueOf(vol).Elem()
	volArgs := volVal.FieldByName("args")
	if !volArgs.IsValid() {
		t.Fatal("expected args field on Volume")
	}
	if volArgs.Type() != reflect.TypeOf([]string(nil)) {
		t.Fatalf("expected args to have type []string, got %v", volArgs.Type())
	}
}

func TestIssue550Contract_LateHelpNoSideEffects(t *testing.T) {
	dir := t.TempDir()
	sentinel := filepath.Join(dir, "sentinel.txt")
	if err := os.WriteFile(sentinel, []byte("original"), 0644); err != nil {
		t.Fatal(err)
	}

	root, err := NewRoot("app", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	actionRan := false
	root.CommandAction = func(c *RootCmd) error {
		actionRan = true
		return os.WriteFile(sentinel, []byte("mutated"), 0644)
	}

	err = root.Execute([]string{"-10", "--help"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if actionRan {
		t.Fatal("action should not have executed during late help")
	}
	data, err := os.ReadFile(sentinel)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "original" {
		t.Fatalf("sentinel file was mutated: %s", string(data))
	}
}
`
	writeRuntimeFixture(t, filepath.Join(dir, "cmd/app/contract_test.go"), contractTestCode)

	var goEnv []string
	for _, env := range os.Environ() {
		if strings.HasPrefix(env, "GOROOT=") || strings.HasPrefix(env, "GOTOOLDIR=") || strings.HasPrefix(env, "GOTOOLCHAIN=") {
			continue
		}
		goEnv = append(goEnv, env)
	}

	localEnv := append(append([]string{}, goEnv...), "GOTOOLCHAIN=local")
	testCmd := exec.Command("go", "test", "./cmd/app")
	testCmd.Dir = dir
	testCmd.Env = localEnv
	if out, err := testCmd.CombinedOutput(); err != nil {
		t.Fatalf("go test ./cmd/app failed: %v\n%s", err, out)
	}

	binary := filepath.Join(dir, "app")
	buildCmd := exec.Command("go", "build", "-o", binary, "./cmd/app")
	buildCmd.Dir = dir
	buildCmd.Env = localEnv
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build failed: %v\n%s", err, out)
	}

	binary122 := buildGeneratedGo122Binary(t, dir, filepath.Join(dir, "app-122"), "./cmd/app")
	binaries := []string{binary, binary122}

	testInvocations := []struct {
		Args       []string
		Stdout     string
		Stderr     string
		StderrFile string
		Status     int
	}{
		{Args: []string{"volume", "-0.1", "--player", "vlc"}, Stdout: "volume: player=vlc args=[\"-0.1\"]\n", Status: 0},
		{Args: []string{"volume", "+0.1"}, Stdout: "volume: player= args=[\"+0.1\"]\n", Status: 0},
		{Args: []string{"volume", "0.5"}, Stdout: "volume: player= args=[\"0.5\"]\n", Status: 0},
		{Args: []string{"volume", "-0.1", "--help"}, StderrFile: "volume-help.stderr", Status: 0},
		{Args: []string{"-10"}, Stdout: "root: a=false n=0 known=0 args=[\"-10\"]\n", Status: 0},
		{Args: []string{"run", "unknown", "text"}, Stdout: "run: args=[\"unknown\" \"text\"]\n", Status: 0},
		{Args: []string{"child", "--foreign", "value"}, Stdout: "child: known= known2= args=[\"--foreign\" \"value\"]\n", Status: 0},
		{Args: []string{"--foreign", "child"}, Stdout: "root: a=false n=0 known=0 args=[\"--foreign\" \"child\"]\n", Status: 0},
		{Args: []string{"unknown", "child"}, Stdout: "root: a=false n=0 known=0 args=[\"unknown\" \"child\"]\n", Status: 0},
		{Args: []string{"child", "--known=value", "-0.1", "--known2=value2"}, Stdout: "child: known=value known2=value2 args=[\"-0.1\"]\n", Status: 0},
		{Args: []string{"-az"}, Stdout: "root: a=false n=0 known=0 args=[\"-az\"]\n", Status: 0},
		{Args: []string{"-n5"}, Stdout: "root: a=false n=5 known=0 args=[]\n", Status: 0},
		{Args: []string{"--known=invalid"}, Stderr: "Error: invalid value \"invalid\" for flag known: strconv.Atoi: parsing \"invalid\": invalid syntax\n", Status: 1},
		{Args: []string{"--", "literal", "-0.1"}, Stdout: "root: a=false n=0 known=0 args=[\"literal\" \"-0.1\"]\n", Status: 0},
		{Args: []string{"other", "-0.1"}, Stderr: "Error: invalid short option syntax: -0.1\n", Status: 1},
		{Args: []string{"other", "--foreign"}, Stderr: "Error: unknown flag: --foreign\n", Status: 1},
	}

	capturedStderrFiles := make(map[string]string)
	for _, bin := range binaries {
		for i, inv := range testInvocations {
			cmd := exec.Command(bin, inv.Args...)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "COLUMNS=80")
			var outBuf, errBuf bytes.Buffer
			cmd.Stdout = &outBuf
			cmd.Stderr = &errBuf
			err := cmd.Run()
			status := 0
			if err != nil {
				if exit, ok := err.(*exec.ExitError); ok {
					status = exit.ExitCode()
				} else {
					t.Fatalf("run error: %v", err)
				}
			}
			gotStdout := outBuf.String()
			gotStderr := strings.ReplaceAll(errBuf.String(), bin, "app")
			if inv.StderrFile != "" {
				capturedStderrFiles[inv.StderrFile] = gotStderr
			}
			if status != inv.Status {
				t.Errorf("[%s %d] %v status=%d, want %d (stderr: %s)", filepath.Base(bin), i, inv.Args, status, inv.Status, gotStderr)
			}
			wantStdout := inv.Stdout
			wantStderr := inv.Stderr
			if inv.StderrFile != "" {
				if f, ok := expected[inv.StderrFile]; ok {
					wantStderr = string(f.Data)
				} else if captured, ok := capturedStderrFiles[inv.StderrFile]; ok {
					wantStderr = captured
				}
			}
			if gotStdout != wantStdout {
				t.Errorf("[%s %d] %v stdout=%q, want %q", filepath.Base(bin), i, inv.Args, gotStdout, wantStdout)
			}
			if gotStderr != wantStderr {
				t.Errorf("[%s %d] %v stderr=%q, want %q", filepath.Base(bin), i, inv.Args, gotStderr, wantStderr)
			}
		}
	}

	if os.Getenv("UPDATE_GOLDENS") == "1" || len(expected) == 0 {
		var newFiles []txtar.File
		for _, f := range ar.Files {
			if strings.HasPrefix(f.Name, "input/") {
				newFiles = append(newFiles, f)
			}
		}

		invocationsJSON, err := json.MarshalIndent(testInvocations, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		newFiles = append(newFiles, txtar.File{
			Name: "expected/invocations.json",
			Data: append(invocationsJSON, '\n'),
		})

		for fileName, fileData := range capturedStderrFiles {
			newFiles = append(newFiles, txtar.File{
				Name: "expected/" + fileName,
				Data: []byte(fileData),
			})
		}

		newFiles = append(newFiles, txtar.File{
			Name: "expected/contract_test.go",
			Data: []byte(contractTestCode),
		})

		expectedNames := []string{
			"root.go",
			"volume.go",
			"child.go",
			"run.go",
			"other.go",
			"plus_minus.go",
			"templates/app_usage.txt",
			"templates/volume_usage.txt",
			"templates/child_usage.txt",
			"templates/run_usage.txt",
			"templates/other_usage.txt",
		}
		for _, name := range expectedNames {
			data := files["cmd/app/"+name]
			if data == nil {
				t.Fatalf("missing expected generated file %s", name)
			}
			newFiles = append(newFiles, txtar.File{
				Name: "expected/" + name,
				Data: data,
			})
		}

		ar.Files = newFiles
		formatted := txtar.Format(ar)
		if err := os.WriteFile("templates/testdata/runtime/issue550_unmatched.txtar", formatted, 0644); err != nil {
			t.Fatal(err)
		}
		t.Log("Successfully updated templates/testdata/runtime/issue550_unmatched.txtar with complete goldens")
		issue550UnmatchedFixture = formatted
		_, expected = splitInputExpected(ar)
	}

	// Verify generated files match expected goldens
	for _, name := range []string{"root.go", "volume.go", "child.go", "run.go", "other.go", "plus_minus.go", "templates/app_usage.txt", "templates/volume_usage.txt"} {
		exp := expected[name]
		if exp == nil {
			t.Fatalf("missing expected golden for %s", name)
		}
		gen := files["cmd/app/"+name]
		if !bytes.Equal(gen, exp.Data) {
			t.Fatalf("generated file cmd/app/%s does not match expected golden", name)
		}
	}
}

func TestManPageOnlyUnmatchedArgvOmitsOptions(t *testing.T) {
	if err := initTemplates(TemplatesFS); err != nil {
		t.Fatal(err)
	}
	sub := &model.SubCommand{
		Command: &model.Command{
			MainCmdName:       "app",
			ResolvedCLIParser: "plus-minus",
		},
		SubCommandName: "run",
		Parameters: []*model.FunctionParameter{
			{Name: "args", Type: "[]string", IsUnmatchedArgv: true},
		},
	}

	writer := NewCollectingFileWriter()
	if err := generateFile(writer, "man", "app-run.1", "man.gotmpl", sub, false); err != nil {
		t.Fatal(err)
	}
	content := string(writer.Files["man/app-run.1"])
	if strings.Contains(content, ".SH OPTIONS") {
		t.Fatalf("man page for command with only (unmatched) emitted empty .SH OPTIONS:\n%s", content)
	}
}

//go:embed templates/testdata/runtime/issue547_help.txtar
var issue547HelpFixture []byte

func TestGenerateIssue547Help(t *testing.T) {
	archive := txtar.Parse(issue547HelpFixture)
	input, expected := splitInputExpected(archive)
	var invocations []struct {
		Args          []string
		Stdout        string
		Stderr        string
		StderrFile    string
		Status        int
		Help          bool
		CheckSentinel bool
	}
	if err := json.Unmarshal(expected["invocations.json"].Data, &invocations); err != nil {
		t.Fatal(err)
	}

	for _, backend := range []string{"gnu", "go-flag"} {
		t.Run(backend, func(t *testing.T) {
			generate := func() map[string][]byte {
				writer := NewCollectingFileWriter()
				if err := GenerateWithFS(input, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{CLIParser: backend}); err != nil {
					t.Fatal(err)
				}
				return writer.Files
			}
			files := generate()
			if !reflect.DeepEqual(files, generate()) {
				t.Fatal("nondeterministic generation")
			}
			for name, data := range files {
				if strings.Contains(string(data), `"github.com/arran4/go-subcommand"`) {
					t.Fatalf("runtime generator dependency in %s", name)
				}
				if name != "cmd/app/main.go" && bytes.Contains(data, []byte("os.Exit(")) {
					t.Fatalf("process exit outside main in %s", name)
				}
			}

			if backend == "gnu" {
				if *updateGolden {
					ar := txtar.Parse(issue547HelpFixture)
					for _, name := range []string{"root.go", "group_leaf.go"} {
						found := false
						for i, f := range ar.Files {
							if f.Name == "expected/"+name {
								ar.Files[i].Data = files["cmd/app/"+name]
								found = true
								break
							}
						}
						if !found {
							ar.Files = append(ar.Files, txtar.File{
								Name: "expected/" + name,
								Data: files["cmd/app/"+name],
							})
						}
					}
					if err := os.WriteFile("templates/testdata/runtime/issue547_help.txtar", txtar.Format(ar), 0644); err != nil {
						t.Fatal(err)
					}
					issue547HelpFixture = txtar.Format(ar)
					_, expected = splitInputExpected(ar)
				}
				for _, name := range []string{"root.go", "group_leaf.go"} {
					if expected[name] == nil || !bytes.Equal(files["cmd/app/"+name], expected[name].Data) {
						t.Fatalf("generated %s differs from source-comment golden:\n%s", name, files["cmd/app/"+name])
					}
				}
			}

			dir := t.TempDir()
			for name, file := range input {
				writeRuntimeFixture(t, filepath.Join(dir, name), string(file.Data))
			}
			for name, data := range files {
				writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
			}
			binary := filepath.Join(dir, "app")
			build := exec.Command("go", "build", "-o", binary, "./cmd/app")
			build.Dir = dir
			build.Env = append(os.Environ(), "GOTOOLCHAIN=local")
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("build: %v\n%s", err, out)
			}

			sideEffectsPath := filepath.Join(dir, "side_effects.log")
			sentinelPath := filepath.Join(dir, "sentinel.txt")
			const sentinelContent = "SENTINEL ORIGINAL CONTENTS\n"

			for _, invocation := range invocations {
				_ = os.Remove(sideEffectsPath)
				_ = os.WriteFile(sentinelPath, []byte(sentinelContent), 0644)
				command := exec.Command(binary, invocation.Args...)
				command.Dir = dir
				command.Env = append(os.Environ(), "COLUMNS=80")
				var stdout, stderr bytes.Buffer
				command.Stdout, command.Stderr = &stdout, &stderr
				err := command.Run()
				status := 0
				if err != nil {
					if exit, ok := err.(*exec.ExitError); ok {
						status = exit.ExitCode()
					} else {
						t.Fatal(err)
					}
				}

				wantStderr := invocation.Stderr
				if invocation.StderrFile != "" {
					file, ok := expected[invocation.StderrFile]
					if !ok {
						t.Fatalf("missing expected stderr file %s", invocation.StderrFile)
					}
					wantStderr = string(file.Data)
				}
				gotStderr := strings.ReplaceAll(stderr.String(), binary, "app")
				if status != invocation.Status || stdout.String() != invocation.Stdout || gotStderr != wantStderr {
					if *updateGolden && invocation.StderrFile != "" && status == invocation.Status && stdout.String() == invocation.Stdout {
						ar := txtar.Parse(issue547HelpFixture)
						for i, f := range ar.Files {
							if f.Name == "expected/"+invocation.StderrFile {
								ar.Files[i].Data = []byte(gotStderr)
							}
						}
						_ = os.WriteFile("templates/testdata/runtime/issue547_help.txtar", txtar.Format(ar), 0644)
						issue547HelpFixture = txtar.Format(ar)
						_, expected = splitInputExpected(ar)
					} else {
						t.Errorf("%s %v: status=%d stdout=%q stderr=%q; want status=%d stdout=%q stderr=%q",
							backend, invocation.Args, status, stdout.String(), gotStderr, invocation.Status, invocation.Stdout, wantStderr)
					}
				}

				if invocation.Help {
					if _, err := os.Stat(sideEffectsPath); !os.IsNotExist(err) {
						content, _ := os.ReadFile(sideEffectsPath)
						t.Errorf("%s %v: expected no side effects on help request, got: %s",
							backend, invocation.Args, string(content))
					}
					data, err := os.ReadFile(sentinelPath)
					if err != nil || string(data) != sentinelContent {
						t.Errorf("%s %v: sentinel file altered on help request: data=%q err=%v",
							backend, invocation.Args, string(data), err)
					}
				}

				if slices.Contains(invocation.Args, "--output=normal_out.txt") {
					data, err := os.ReadFile(filepath.Join(dir, "normal_out.txt"))
					if err != nil || string(data) != "written_data\n" {
						t.Errorf("%s %v: expected normal_out.txt to contain written_data, got %q (err=%v)",
							backend, invocation.Args, string(data), err)
					}
				}
			}
		})
	}

	t.Run("plus-minus", func(t *testing.T) {
		writer := NewCollectingFileWriter()
		if err := GenerateWithFS(input, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{CLIParser: "plus-minus"}); err != nil {
			t.Fatal(err)
		}
		files := writer.Files
		dir := t.TempDir()
		for name, file := range input {
			writeRuntimeFixture(t, filepath.Join(dir, name), string(file.Data))
		}
		for name, data := range files {
			writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
		}
		binary := filepath.Join(dir, "app")
		build := exec.Command("go", "build", "-o", binary, "./cmd/app")
		build.Dir = dir
		build.Env = append(os.Environ(), "GOTOOLCHAIN=local")
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build: %v\n%s", err, out)
		}

		sideEffectsPath := filepath.Join(dir, "side_effects.log")
		sentinelPath := filepath.Join(dir, "sentinel.txt")
		const sentinelContent = "SENTINEL ORIGINAL CONTENTS\n"

		runCLI := func(args ...string) (stdout string, stderr string, exitCode int) {
			_ = os.Remove(sideEffectsPath)
			_ = os.WriteFile(sentinelPath, []byte(sentinelContent), 0644)
			cmd := exec.Command(binary, args...)
			cmd.Dir = dir
			var outBuf, errBuf bytes.Buffer
			cmd.Stdout = &outBuf
			cmd.Stderr = &errBuf
			err := cmd.Run()
			code := 0
			if err != nil {
				if exitErr, ok := err.(*exec.ExitError); ok {
					code = exitErr.ExitCode()
				} else {
					code = -1
				}
			}
			return outBuf.String(), errBuf.String(), code
		}

		// 1. Root help
		_, errOut, code := runCLI("--help")
		if code != 0 || !strings.Contains(errOut, "Root command with positional") {
			t.Fatalf("plus-minus --help failed: code=%d err=%s", code, errOut)
		}
		if _, err := os.Stat(sideEffectsPath); !os.IsNotExist(err) {
			t.Fatal("plus-minus --help triggered side effects")
		}

		// 2. Leaf help with late flag after positional
		_, errOut, code = runCLI("group", "leaf", "mypos", "--help")
		if code != 0 || !strings.Contains(errOut, "Leaf command demonstration") {
			t.Fatalf("plus-minus leaf mypos --help failed: code=%d err=%s", code, errOut)
		}
		if _, err := os.Stat(sideEffectsPath); !os.IsNotExist(err) {
			t.Fatal("plus-minus leaf mypos --help triggered side effects")
		}

		// 3. Leaf help with output sentinel and custom parser
		_, errOut, code = runCLI("group", "leaf", "--output=sentinel.txt", "--custom=custom_val", "mypos", "--help")
		if code != 0 || !strings.Contains(errOut, "Leaf command demonstration") {
			t.Fatalf("plus-minus leaf with output and custom --help failed: code=%d err=%s", code, errOut)
		}
		if _, err := os.Stat(sideEffectsPath); !os.IsNotExist(err) {
			t.Fatal("plus-minus leaf with output and custom --help triggered side effects")
		}
		data, err := os.ReadFile(sentinelPath)
		if err != nil || string(data) != sentinelContent {
			t.Fatalf("sentinel file modified in plus-minus: %q (err=%v)", string(data), err)
		}

		// 4. Literal terminator -- --help
		out, _, code := runCLI("group", "leaf", "--", "mypos", "--help")
		if code != 0 || !strings.Contains(out, "leaf pos=mypos tag=default custom= extra=--help") {
			t.Fatalf("plus-minus leaf -- mypos --help failed: code=%d out=%s", code, out)
		}

		// 5. Normal execution writing output
		outPath := filepath.Join(dir, "pm_normal.txt")
		out, _, code = runCLI("group", "leaf", "--output="+outPath, "mypos")
		if code != 0 || !strings.Contains(out, "leaf pos=mypos") {
			t.Fatalf("plus-minus leaf execution failed: code=%d out=%s", code, out)
		}
		data, err = os.ReadFile(outPath)
		if err != nil || string(data) != "written_data\n" {
			t.Fatalf("plus-minus normal output failed: %q (err=%v)", string(data), err)
		}
	})

	t.Run("mixed-hierarchy", func(t *testing.T) {
		boundaryInput, _ := splitInputExpected(txtar.Parse(commandBoundaryFixture))
		writer := NewCollectingFileWriter()
		if err := GenerateWithFS(boundaryInput, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{CLIParser: "plus-minus"}); err != nil {
			t.Fatal(err)
		}
		files := writer.Files
		dir := t.TempDir()
		for name, file := range boundaryInput {
			writeRuntimeFixture(t, filepath.Join(dir, name), string(file.Data))
		}
		for name, data := range files {
			writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
		}
		binary := filepath.Join(dir, "app")
		build := exec.Command("go", "build", "-o", binary, "./cmd/app")
		build.Dir = dir
		build.Env = append(os.Environ(), "GOTOOLCHAIN=local")
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build: %v\n%s", err, out)
		}

		sentinelPath := filepath.Join(dir, "sentinel.txt")
		const sentinelContent = "SENTINEL ORIGINAL CONTENTS\n"

		runCLI := func(args ...string) (stdout string, stderr string, exitCode int) {
			_ = os.WriteFile(sentinelPath, []byte(sentinelContent), 0644)
			cmd := exec.Command(binary, args...)
			cmd.Dir = dir
			var outBuf, errBuf bytes.Buffer
			cmd.Stdout = &outBuf
			cmd.Stderr = &errBuf
			err := cmd.Run()
			code := 0
			if err != nil {
				if exitErr, ok := err.(*exec.ExitError); ok {
					code = exitErr.ExitCode()
				} else {
					code = -1
				}
			}
			return outBuf.String(), errBuf.String(), code
		}

		// 1. Root --help in mixed tree
		_, errOut, code := runCLI("--help")
		if code != 0 || !strings.Contains(errOut, "Usage:") {
			t.Fatalf("mixed root --help failed: code=%d err=%s", code, errOut)
		}

		// 2. Child help before and after positional in GNU child:
		_, errOut, code = runCLI("gnu", "--help")
		if code != 0 || !strings.Contains(errOut, "gnu") || !strings.Contains(errOut, "<target>") {
			t.Fatalf("mixed gnu --help failed: code=%d err=%s", code, errOut)
		}

		_, errOut, code = runCLI("gnu", "target1", "--help")
		if code != 0 || !strings.Contains(errOut, "gnu") || !strings.Contains(errOut, "<target>") {
			t.Fatalf("mixed gnu target1 --help failed: code=%d err=%s", code, errOut)
		}

		// Root has out writer flag, child has late help: sentinel must remain untouched!
		_, errOut, code = runCLI("--out="+sentinelPath, "gnu", "target1", "--help")
		if code != 0 || !strings.Contains(errOut, "gnu") || !strings.Contains(errOut, "<target>") {
			t.Fatalf("mixed late help with root out flag failed: code=%d err=%s", code, errOut)
		}
		data, err := os.ReadFile(sentinelPath)
		if err != nil || string(data) != sentinelContent {
			t.Fatalf("sentinel file modified in mixed tree: %q (err=%v)", string(data), err)
		}

		// 3. Child help in go-flag grandchild:
		_, errOut, code = runCLI("goflag", "item1", "--help")
		if code != 0 || !strings.Contains(errOut, "goflag") || !strings.Contains(errOut, "<item>") {
			t.Fatalf("mixed goflag item1 --help failed: code=%d err=%s", code, errOut)
		}
	})
}

//go:embed templates/testdata/runtime/issue548_optional_positional.txtar
var issue548OptionalPositionalFixture []byte

func TestGenerateIssue548OptionalPositional(t *testing.T) {
	archive := txtar.Parse(issue548OptionalPositionalFixture)
	input, expected := splitInputExpected(archive)
	var invocations []struct {
		Args       []string
		Stdout     string
		Stderr     string
		StderrFile string
		Status     int
	}
	if err := json.Unmarshal(expected["invocations.json"].Data, &invocations); err != nil {
		t.Fatal(err)
	}

	for _, backend := range []string{"gnu", "go-flag", "plus-minus"} {
		t.Run(backend, func(t *testing.T) {
			generate := func() map[string][]byte {
				writer := NewCollectingFileWriter()
				if err := GenerateWithFS(input, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{CLIParser: backend}); err != nil {
					t.Fatal(err)
				}
				return writer.Files
			}
			files := generate()
			if !reflect.DeepEqual(files, generate()) {
				t.Fatal("nondeterministic generation")
			}
			for name, data := range files {
				if strings.Contains(string(data), `"github.com/arran4/go-subcommand"`) {
					t.Fatalf("runtime generator dependency in %s", name)
				}
				if name != "cmd/app/main.go" && bytes.Contains(data, []byte("os.Exit(")) {
					t.Fatalf("process exit outside main in %s", name)
				}
			}

			// Verify generated root.go does NOT require positional arguments check
			rootGo := string(files["cmd/app/root.go"])
			if strings.Contains(rootGo, "expected at least 1 positional arguments") {
				t.Fatalf("root.go unexpectedly requires positional arguments check: %s", rootGo)
			}
			// Verify generated sub.go DOES require positional arguments check
			subGo := string(files["cmd/app/sub.go"])
			if !strings.Contains(subGo, "expected at least 1 positional arguments") {
				t.Fatalf("sub.go missing expected positional check: %s", subGo)
			}
			// Verify generated pair.go requires at least 1 positional argument (not 2)
			pairGo := string(files["cmd/app/pair.go"])
			if !strings.Contains(pairGo, "expected at least 1 positional arguments") {
				t.Fatalf("pair.go missing expected positional check: %s", pairGo)
			}

			if backend == "gnu" {
				if *updateGolden {
					ar := txtar.Parse(issue548OptionalPositionalFixture)
					for _, name := range []string{"root.go", "sub.go", "pair.go"} {
						found := false
						for i, f := range ar.Files {
							if f.Name == "expected/"+name {
								ar.Files[i].Data = files["cmd/app/"+name]
								found = true
								break
							}
						}
						if !found {
							ar.Files = append(ar.Files, txtar.File{
								Name: "expected/" + name,
								Data: files["cmd/app/"+name],
							})
						}
					}
					if err := os.WriteFile("templates/testdata/runtime/issue548_optional_positional.txtar", txtar.Format(ar), 0644); err != nil {
						t.Fatal(err)
					}
					issue548OptionalPositionalFixture = txtar.Format(ar)
					_, expected = splitInputExpected(ar)
				}
				for _, name := range []string{"root.go", "sub.go", "pair.go"} {
					if expected[name] == nil || !bytes.Equal(files["cmd/app/"+name], expected[name].Data) {
						t.Fatalf("generated %s differs from source-comment golden:\n%s", name, files["cmd/app/"+name])
					}
				}
			}

			dir := t.TempDir()
			for name, file := range input {
				writeRuntimeFixture(t, filepath.Join(dir, name), string(file.Data))
			}
			for name, data := range files {
				writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
			}
			binary := filepath.Join(dir, "app")
			build := exec.Command("go", "build", "-o", binary, "./cmd/app")
			build.Dir = dir
			build.Env = append(os.Environ(), "GOTOOLCHAIN=local")
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("build: %v\n%s", err, out)
			}

			for _, invocation := range invocations {
				command := exec.Command(binary, invocation.Args...)
				command.Dir = dir
				command.Env = append(os.Environ(), "COLUMNS=80")
				var stdout, stderr bytes.Buffer
				command.Stdout, command.Stderr = &stdout, &stderr
				err := command.Run()
				status := 0
				if err != nil {
					if exit, ok := err.(*exec.ExitError); ok {
						status = exit.ExitCode()
					} else {
						t.Fatal(err)
					}
				}

				wantStderr := invocation.Stderr
				if invocation.StderrFile != "" {
					file, ok := expected[invocation.StderrFile]
					if !ok {
						t.Fatalf("missing expected stderr file %s", invocation.StderrFile)
					}
					wantStderr = string(file.Data)
				}
				gotStderr := strings.ReplaceAll(stderr.String(), binary, "app")
				if status != invocation.Status || stdout.String() != invocation.Stdout || gotStderr != wantStderr {
					t.Errorf("%s %v: status=%d stdout=%q stderr=%q; want status=%d stdout=%q stderr=%q",
						backend, invocation.Args, status, stdout.String(), gotStderr, invocation.Status, invocation.Stdout, wantStderr)
				}
			}
		})
	}

	t.Run("mixed-hierarchy", func(t *testing.T) {
		mixedSource := `package app

import "fmt"

// Root is a subcommand ` + "`app`" + ` (cli: plus-minus)
//
// Flags:
//
//	url: @1 (optional) URL to extract
//	verbose: -v --verbose Verbose output
func Root(url string, verbose bool) error {
	if url == "" {
		fmt.Println("Usage policy: root help")
		return nil
	}
	fmt.Printf("root url=%s verbose=%t\n", url, verbose)
	return nil
}

// Sub is a subcommand ` + "`app sub`" + ` (cli: gnu)
//
// Flags:
//
//	target: @1 (required) Required target
func Sub(target string) error {
	fmt.Printf("sub target=%s\n", target)
	return nil
}

// Pair is a subcommand ` + "`app pair`" + ` (cli: go-flag)
//
// Flags:
//
//	first: @1 (required) First target
//	second: @2 (optional) Second target
func Pair(first string, second string) error {
	fmt.Printf("pair first=%s second=%s\n", first, second)
	return nil
}
`
		input := fstest.MapFS{
			"go.mod": &fstest.MapFile{Data: []byte("module example.com/mixedoptional\ngo 1.22\n")},
			"app.go": &fstest.MapFile{Data: []byte(mixedSource)},
		}
		writer := NewCollectingFileWriter()
		if err := GenerateWithFS(input, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{CLIParser: "plus-minus"}); err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		for name, file := range input {
			writeRuntimeFixture(t, filepath.Join(dir, name), string(file.Data))
		}
		for name, data := range writer.Files {
			writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
		}
		binary := filepath.Join(dir, "app")
		build := exec.Command("go", "build", "-o", binary, "./cmd/app")
		build.Dir = dir
		build.Env = append(os.Environ(), "GOTOOLCHAIN=local")
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build: %v\n%s", err, out)
		}

		runCLI := func(args ...string) (string, string, int) {
			cmd := exec.Command(binary, args...)
			cmd.Dir = dir
			var outBuf, errBuf bytes.Buffer
			cmd.Stdout, cmd.Stderr = &outBuf, &errBuf
			err := cmd.Run()
			code := 0
			if err != nil {
				if exitErr, ok := err.(*exec.ExitError); ok {
					code = exitErr.ExitCode()
				} else {
					code = -1
				}
			}
			return outBuf.String(), errBuf.String(), code
		}

		// 1. Bare root: executes root action with zero-value
		out, _, code := runCLI()
		if code != 0 || out != "Usage policy: root help\n" {
			t.Fatalf("bare root failed: code=%d out=%q", code, out)
		}

		// 2. Root with positional
		out, _, code = runCLI("https://example.com")
		if code != 0 || out != "root url=https://example.com verbose=false\n" {
			t.Fatalf("root url failed: code=%d out=%q", code, out)
		}

		// 3. Sub (GNU child) with missing positional: fails with status 1
		_, errOut, code := runCLI("sub")
		if code != 1 || !strings.Contains(errOut, "expected at least 1 positional arguments") {
			t.Fatalf("sub missing arg failed: code=%d err=%s", code, errOut)
		}

		// 4. Sub with positional: succeeds
		out, _, code = runCLI("sub", "target1")
		if code != 0 || out != "sub target=target1\n" {
			t.Fatalf("sub target1 failed: code=%d out=%q", code, out)
		}

		// 5. Pair (go-flag child) with 1 arg: succeeds with second=""
		out, _, code = runCLI("pair", "one")
		if code != 0 || out != "pair first=one second=\n" {
			t.Fatalf("pair one failed: code=%d out=%q", code, out)
		}

		// 6. Pair with 2 args: succeeds
		out, _, code = runCLI("pair", "one", "two")
		if code != 0 || out != "pair first=one second=two\n" {
			t.Fatalf("pair one two failed: code=%d out=%q", code, out)
		}

		// 7. Pair with 0 args: fails with status 1
		_, errOut, code = runCLI("pair")
		if code != 1 || !strings.Contains(errOut, "expected at least 1 positional arguments") {
			t.Fatalf("pair missing arg failed: code=%d err=%s", code, errOut)
		}
	})
}

func TestGenerateIssue548RejectUnsupportedOptional(t *testing.T) {
	for name, tc := range map[string]struct {
		source  string
		wantErr string
	}{
		"named_flag_optional_suffix": {
			source: `package app
// Root is a subcommand ` + "`app`" + `
//
// Flags:
//
//	target: --target (optional)
func Root(target string) error { return nil }
`,
			wantErr: "(optional value)",
		},
		"named_flag_optional_prefix": {
			source: `package app
// Root is a subcommand ` + "`app`" + `
//
// Flags:
//
//	target: (optional) --target Target flag
func Root(target string) error { return nil }
`,
			wantErr: "(optional value)",
		},
		"variadic_optional": {
			source: `package app
// Root is a subcommand ` + "`app`" + `
//
// Flags:
//
//	args: ... (optional) Variadic args
func Root(args ...string) error { return nil }
`,
			wantErr: "cannot be used on a variadic parameter",
		},
		"required_after_optional_positional": {
			source: `package app
// Root is a subcommand ` + "`app`" + `
//
// Flags:
//
//	opt: @1 (optional) Optional positional
//	req: @2 (required) Required positional
func Root(opt string, req string) error { return nil }
`,
			wantErr: "required positional argument req appears after an optional positional argument",
		},
		"inherited_optional": {
			source: `package app
// Root is a subcommand ` + "`app`" + `
//
// Flags:
//
//	parent: (from parent) (optional) Inherited flag
func Root(parent string) error { return nil }
`,
			wantErr: "cannot be used on an inherited parameter",
		},
		"generator_optional": {
			source: `package app
func Gen() (string, error) { return "ok", nil }
// Root is a subcommand ` + "`app`" + `
//
// Flags:
//
//	dep: (generator: Gen) (optional) Provider
func Root(dep string) error { return nil }
`,
			wantErr: "cannot be used on a generator/provider parameter",
		},
		"default_route_with_action": {
			source: `package app
// Root is a subcommand ` + "`app`" + `
// Default route: sub
func Root() error { return nil }
// Sub is a subcommand ` + "`app sub`" + `
func Sub() error { return nil }
`,
			wantErr: "cannot declare default route",
		},
	} {
		t.Run(name, func(t *testing.T) {
			input := fstest.MapFS{
				"go.mod": &fstest.MapFile{Data: []byte("module example.com/test\ngo 1.22\n")},
				"app.go": &fstest.MapFile{Data: []byte(tc.source)},
			}
			writer := NewCollectingFileWriter()
			err := GenerateWithFS(input, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{CLIParser: "gnu"})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got: %v", tc.wantErr, err)
			}
			if len(writer.Files) != 0 {
				t.Fatalf("expected no output files on validation failure, got %d files", len(writer.Files))
			}
		})
	}
}

//go:embed templates/testdata/runtime/issue549_streams.txtar
var streamsFixture []byte

//go:embed templates/testdata/runtime/issue549_collisions.txtar
var streamsCollisionsFixture []byte

//go:embed templates/testdata/runtime/issue561_requires.txtar
var issue561RequiresFixture []byte

//go:embed templates/testdata/runtime/issue561_explicit_inferred_args.txtar
var issue561ExplicitInferredArgsFixture []byte

//go:embed templates/testdata/runtime/issue561_legacy_compat.txtar
var issue561LegacyCompatFixture []byte

//go:embed templates/testdata/runtime/issue562_mixed_variadics.txtar
var mixedVariadicsFixture []byte

func TestMixedVariadicArguments(t *testing.T) {
	archive := txtar.Parse(mixedVariadicsFixture)
	input, expected := splitInputExpected(archive)
	var invocations []struct {
		Args, Backends                     []string
		Stdout, StderrContains, AbsentFile string
		Status                             int
	}
	if err := json.Unmarshal(expected["invocations.json"].Data, &invocations); err != nil {
		t.Fatal(err)
	}
	go122 := actualGo122(t)
	for _, backend := range []string{"gnu", "go-flag", "plus-minus"} {
		for _, separated := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/split=%t", backend, separated), func(t *testing.T) {
				generate := func() map[string][]byte {
					writer := NewCollectingFileWriter()
					opts := GenerateOptions{SeparateDispatch: separated, CLIParser: backend, SuppressGoGenerate: true}
					if err := GenerateWithFS(input, writer, ".", "man", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", opts); err != nil {
						t.Fatal(err)
					}
					return writer.Files
				}
				files := generate()
				if !reflect.DeepEqual(files, generate()) {
					t.Fatal("nondeterministic generation")
				}
				if backend == "gnu" && separated {
					verifyMixedGoldens(t, archive, expected, files)
				}
				dir := t.TempDir()
				for name, file := range input {
					writeRuntimeFixture(t, filepath.Join(dir, name), string(file.Data))
				}
				for name, data := range files {
					writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
				}
				binary := filepath.Join(dir, "tool")
				testArgs := []string{"test"}
				if separated {
					testArgs = append(testArgs, "-tags=mixed_dispatch_fixture")
				}
				for _, args := range [][]string{append(testArgs, "./..."), {"build", "-o", binary, "./cmd/tool"}} {
					cmd := exec.Command(go122, args...)
					cmd.Dir = dir
					cmd.Env = append(go122TestEnv("local"), "MIXED_FIXTURE_BACKEND="+backend)
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("Go 1.22 %v: %v\n%s", args, err, out)
					}
				}
				current := exec.Command("go", "build", "-o", binary+"-current", "./cmd/tool")
				current.Dir = dir
				if out, err := current.CombinedOutput(); err != nil {
					t.Fatalf("current compiler: %v\n%s", err, out)
				}
				for _, binary := range []string{binary, binary + "-current"} {
					for _, inv := range invocations {
						if len(inv.Backends) != 0 && !slices.Contains(inv.Backends, backend) {
							continue
						}
						cmd := exec.Command(binary, inv.Args...)
						cmd.Dir = dir
						var stdout, stderr bytes.Buffer
						cmd.Stdout, cmd.Stderr = &stdout, &stderr
						status := 0
						if err := cmd.Run(); err != nil {
							exit, ok := err.(*exec.ExitError)
							if !ok {
								t.Fatal(err)
							}
							status = exit.ExitCode()
						}
						if status != inv.Status || stdout.String() != inv.Stdout ||
							(inv.StderrContains == "" && stderr.Len() != 0) ||
							(inv.StderrContains != "" && !strings.Contains(stderr.String(), inv.StderrContains)) {
							t.Errorf("%v: status=%d stdout=%q stderr=%q; want status=%d stdout=%q stderr containing %q", inv.Args, status, &stdout, &stderr, inv.Status, inv.Stdout, inv.StderrContains)
						}
						if inv.AbsentFile != "" {
							if _, err := os.Stat(filepath.Join(dir, inv.AbsentFile)); !os.IsNotExist(err) {
								t.Errorf("%v created %s before validation", inv.Args, inv.AbsentFile)
							}
						}
					}
				}
			})
		}
	}
}

func TestMixedVariadicInvalidDeclarations(t *testing.T) {
	for _, tc := range []struct {
		name, signature, flags, want string
	}{
		{"requires a tail", "()", "//\ttag: (as: Tag) --tag\n", "requires a mixed ...any parameter"},
		{"string alias", "(args ...any)", "//\ttag: (as: Alias) --tag\n", "distinguishable from a positional string"},
		{"duplicate alias", "(args ...any)", "//\tfirst: (as: Tag) -x\n//\tsecond: (as: int) -x\n", "flag -x is declared by both"},
		{"second collector", "(foreign []cmd.Unmatched, args ...any)", "", "cannot combine a typed unmatched slice"},
		{"provider in tail", "(args ...any)", "//\targs: (generator: Make)\n", "a mixed tail accepts positional words"},
		{"provider type mismatch", "(cfg int, args ...any)", "//\tcfg: (generator: Make(tag))\n//\ttag: (as: Tag) --tag\n", "cannot bind to int"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := "package app\nimport \"example.com/invalid/cmd\"\ntype Tag string\ntype Alias = string\n" +
				"func Make(n int) (int, error) { return n, nil }\n" +
				"// Run is a subcommand `invalid`.\n//\n// Flags:\n//\n" + tc.flags +
				"func Run" + tc.signature + " {}\n"
			input := fstest.MapFS{
				"go.mod": {Data: []byte("module example.com/invalid\n\ngo 1.22\n")},
				"app.go": {Data: []byte(source)},
			}
			writer := NewCollectingFileWriter()
			err := GenerateWithFS(input, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func actualGo122(t *testing.T) string {
	t.Helper()
	selectGo := exec.Command("go", "env", "GOROOT")
	selectGo.Env = go122TestEnv("go1.22.12")
	root, err := selectGo.Output()
	if err != nil {
		t.Fatalf("locating Go 1.22: %v", err)
	}
	executable := filepath.Join(strings.TrimSpace(string(root)), "bin", "go")
	version := exec.Command(executable, "version")
	version.Env = go122TestEnv("local")
	if out, err := version.CombinedOutput(); err != nil || !strings.Contains(string(out), "go1.22.12") {
		t.Fatalf("expected Go 1.22.12, got %s (%v)", out, err)
	} else {
		t.Logf("Actual local compiler: %s", strings.TrimSpace(string(out)))
	}
	return executable
}

func go122TestEnv(toolchain string) []string {
	env := slices.DeleteFunc(os.Environ(), func(value string) bool {
		key, _, _ := strings.Cut(value, "=")
		return key == "GOROOT" || key == "GOTOOLDIR" || key == "GOTOOLCHAIN"
	})
	return append(env, "GOTOOLCHAIN="+toolchain)
}

func verifyMixedGoldens(t *testing.T, archive *txtar.Archive, expected fstest.MapFS, files map[string][]byte) {
	t.Helper()
	if *updateGolden {
		out := &txtar.Archive{Comment: archive.Comment}
		for _, file := range archive.Files {
			if strings.HasPrefix(file.Name, "input/") || file.Name == "expected/invocations.json" {
				out.Files = append(out.Files, file)
			}
		}
		names := make([]string, 0, len(files))
		for name := range files {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			out.Files = append(out.Files, txtar.File{Name: "expected/" + name, Data: files[name]})
		}
		if err := os.WriteFile("templates/testdata/runtime/issue562_mixed_variadics.txtar", txtar.Format(out), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if len(expected)-1 != len(files) {
		t.Fatalf("%d golden files, generated %d", len(expected)-1, len(files))
	}
	for name, data := range files {
		if file, ok := expected[name]; !ok || !bytes.Equal(file.Data, data) {
			t.Errorf("generated source differs: %s", name)
		}
	}
}

//go:embed templates/testdata/runtime/issue561_mixed_cleanup.txtar
var issue561MixedCleanupFixture []byte

func TestGenerateIssue522Lifecycle(t *testing.T) {
	archive := txtar.Parse(issue522LifecycleFixture)
	input, expected := splitInputExpected(archive)
	var invocations []struct {
		Args       []string
		Stdout     string
		Stderr     string
		StderrFile string
		Status     int
	}
	if err := json.Unmarshal(expected["invocations.json"].Data, &invocations); err != nil {
		t.Fatal(err)
	}

	for _, backend := range []string{"gnu", "go-flag"} {
		t.Run(backend, func(t *testing.T) {
			generate := func() map[string][]byte {
				writer := NewCollectingFileWriter()
				if err := GenerateWithFS(input, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{CLIParser: backend}); err != nil {
					t.Fatal(err)
				}
				return writer.Files
			}
			files := generate()
			if !reflect.DeepEqual(files, generate()) {
				t.Fatal("nondeterministic generation")
			}

			// Verify no runtime dependency on gosubc
			for name, data := range files {
				if strings.Contains(string(data), `"github.com/arran4/go-subcommand"`) {
					t.Fatalf("runtime generator dependency in %s", name)
				}
			}

			// Update golden files if requested
			if *updateGolden && backend == "gnu" {
				var buf bytes.Buffer
				buf.WriteString(strings.TrimSpace(string(archive.Comment)) + "\n")
				for _, f := range archive.Files {
					if strings.HasPrefix(f.Name, "input/") || f.Name == "expected/invocations.json" {
						buf.WriteString(string(txtar.Format(&txtar.Archive{Files: []txtar.File{f}})))
					}
				}
				for _, name := range []string{"root.go", "admin.go", "admin_list.go", "admin_delete.go", "admin_audit.go", "admin_about.go"} {
					buf.WriteString(string(txtar.Format(&txtar.Archive{Files: []txtar.File{{
						Name: "expected/" + name,
						Data: files["cmd/app/"+name],
					}}})))
				}
				if err := os.WriteFile("templates/testdata/runtime/issue522_lifecycle.txtar", buf.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
				t.Log("updated issue522_lifecycle.txtar")
				return
			}

			if backend == "gnu" {
				for _, name := range []string{"root.go", "admin.go", "admin_list.go", "admin_delete.go", "admin_audit.go", "admin_about.go"} {
					golden, ok := expected[name]
					if !ok {
						t.Fatalf("missing expected golden %s", name)
					}
					if !bytes.Equal(files["cmd/app/"+name], golden.Data) {
						t.Fatalf("generated %s differs from golden:\n%s", name, files["cmd/app/"+name])
					}
				}
			}

			// Materialize and compile
			dir := t.TempDir()
			for name, file := range input {
				writeRuntimeFixture(t, filepath.Join(dir, name), string(file.Data))
			}
			for name, data := range files {
				writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
			}
			binary := filepath.Join(dir, "app")
			build := exec.Command("go", "build", "-o", binary, "./cmd/app")
			build.Dir = dir
			build.Env = append(os.Environ(), "GOTOOLCHAIN=go1.22.12")
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("build: %v\n%s", err, out)
			}

			// Run standard invocations
			for _, invocation := range invocations {
				command := exec.Command(binary, invocation.Args...)
				command.Dir = dir
				command.Env = append(os.Environ(), "COLUMNS=80")
				var stdout, stderr bytes.Buffer
				command.Stdout, command.Stderr = &stdout, &stderr
				err := command.Run()
				status := 0
				if err != nil {
					if exit, ok := err.(*exec.ExitError); ok {
						status = exit.ExitCode()
					} else {
						t.Fatal(err)
					}
				}
				if status != invocation.Status || stdout.String() != invocation.Stdout {
					t.Errorf("%v: status=%d stdout=%q stderr=%q; want status=%d stdout=%q",
						invocation.Args, status, stdout.String(), stderr.String(), invocation.Status, invocation.Stdout)
				}
			}

			// Side-effect freedom on help: zero initializers or providers run
			for _, helpArgs := range [][]string{
				{"admin", "--help"},
				{"admin", "list", "--help"},
				{"admin", "audit", "--help"},
			} {
				command := exec.Command(binary, helpArgs...)
				command.Dir = dir
				var stdout, stderr bytes.Buffer
				command.Stdout, command.Stderr = &stdout, &stderr
				_ = command.Run()
				combined := stdout.String() + stderr.String()
				if strings.Contains(combined, "init:require-admin") {
					t.Errorf("%v: executed initializer during help", helpArgs)
				}
				if strings.Contains(combined, "provider:open-session") {
					t.Errorf("%v: executed provider during help", helpArgs)
				}
			}

			// Failures: FAIL_ADMIN=1
			{
				command := exec.Command(binary, "admin", "list")
				command.Dir = dir
				command.Env = append(os.Environ(), "FAIL_ADMIN=1")
				var stdout, stderr bytes.Buffer
				command.Stdout, command.Stderr = &stdout, &stderr
				err := command.Run()
				if err == nil {
					t.Error("FAIL_ADMIN: expected error, got nil")
				}
				if !strings.Contains(stderr.String(), "admin authorization failed") {
					t.Errorf("FAIL_ADMIN: stderr = %q, want 'admin authorization failed'", stderr.String())
				}
				if strings.Contains(stdout.String(), "provider:open-session") || strings.Contains(stdout.String(), "action:") {
					t.Errorf("FAIL_ADMIN: unexpected execution in stdout: %q", stdout.String())
				}
			}

			// Failures: FAIL_SESSION=1
			{
				command := exec.Command(binary, "admin", "list")
				command.Dir = dir
				command.Env = append(os.Environ(), "FAIL_SESSION=1")
				var stdout, stderr bytes.Buffer
				command.Stdout, command.Stderr = &stdout, &stderr
				err := command.Run()
				if err == nil {
					t.Error("FAIL_SESSION: expected error, got nil")
				}
				if !strings.Contains(stderr.String(), "session connection failed") {
					t.Errorf("FAIL_SESSION: stderr = %q, want 'session connection failed'", stderr.String())
				}
				if strings.Contains(stdout.String(), "action:") {
					t.Errorf("FAIL_SESSION: unexpected action in stdout: %q", stdout.String())
				}
			}

			// Failures: FAIL_CLOSE=1
			{
				command := exec.Command(binary, "admin", "list")
				command.Dir = dir
				command.Env = append(os.Environ(), "FAIL_CLOSE=1")
				var stdout, stderr bytes.Buffer
				command.Stdout, command.Stderr = &stdout, &stderr
				err := command.Run()
				if err == nil {
					t.Error("FAIL_CLOSE: expected error, got nil")
				}
				if !strings.Contains(stderr.String(), "cleanup failure") {
					t.Errorf("FAIL_CLOSE: stderr = %q, want 'cleanup failure'", stderr.String())
				}
			}

			// In-process root reuse: calling rootCmd.Execute twice resets state and re-executes cleanly
			{
				testSrc := `package main

import (
	"testing"
)

func TestRootCmd_ReusedExecution(t *testing.T) {
	rootCmd, err := NewRoot("app", "", "", "")
	if err != nil {
		t.Fatalf("NewRoot failed: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := rootCmd.Execute([]string{"admin", "list"}); err != nil {
			t.Fatalf("run %d: %v", i+1, err)
		}
	}
}
`
				writeRuntimeFixture(t, filepath.Join(dir, "cmd", "app", "root_reuse_test.go"), testSrc)
				cmd := exec.Command("go", "test", "-v", "./cmd/app", "-run", "TestRootCmd_ReusedExecution")
				cmd.Dir = dir
				var stdout, stderr bytes.Buffer
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				if err := cmd.Run(); err != nil {
					t.Fatalf("in-process root reuse test failed: %v\nstderr: %s\nstdout: %s", err, stderr.String(), stdout.String())
				}
				wantOutput := "init:require-admin\nprovider:open-session\naction:list:admin-user\nclose:session:admin-user\ninit:require-admin\nprovider:open-session\naction:list:admin-user\nclose:session:admin-user\n"
				if !strings.Contains(stdout.String(), wantOutput) {
					t.Errorf("in-process root reuse stdout = %q, want containing %q", stdout.String(), wantOutput)
				}
			}
		})
	}

	// Validation tests: duplicate initializer or missing function
	for _, tc := range []struct {
		name string
		cmd  *model.Command
		want string
	}{
		{
			name: "missing func",
			cmd: &model.Command{
				MainCmdName:  "app",
				Initializers: []*model.InitializerConfig{{Name: "init1"}},
			},
			want: "initializer declaration has no function",
		},
		{
			name: "duplicate initializer",
			cmd: &model.Command{
				MainCmdName: "app",
				Initializers: []*model.InitializerConfig{
					{Name: "init1", Func: &model.FuncRef{FunctionName: "Init1"}},
					{Name: "init1", Func: &model.FuncRef{FunctionName: "Init1"}},
				},
			},
			want: "duplicate initializer",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dm := &model.DataModel{Commands: []*model.Command{tc.cmd}}
			err := dm.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected validation error containing %q, got: %v", tc.want, err)
			}
		})
	}

	t.Run("mdc_native_config", func(t *testing.T) {
		mdcDecls := []parsers.CommandDeclaration{
			{
				Kind:     "command",
				Path:     "app admin",
				Text:     "Description: Administrative commands.\nInitializer: \"example.com/lifecycleapp/session\".RequireAdmin\nShared provider: session = \"example.com/lifecycleapp/session\".OpenAdminSession\n",
				Filename: "commands.mdc",
				Line:     1,
			},
		}
		// Strip the metadata comments from input/app.go to ensure they come purely from .mdc
		mdcInput := fstest.MapFS{}
		for k, v := range input {
			if k == "app.go" {
				stripped := strings.Replace(string(v.Data), "// Admin is a command `app admin` -- Administrative commands.\n// Initializer: \"example.com/lifecycleapp/session\".RequireAdmin\n// Shared provider: session = \"example.com/lifecycleapp/session\".OpenAdminSession\n", "", 1)
				mdcInput[k] = &fstest.MapFile{Data: []byte(stripped)}
			} else {
				mdcInput[k] = v
			}
		}
		writer := NewCollectingFileWriter()
		if err := GenerateWithFS(mdcInput, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{CLIParser: "gnu", CommandDeclarations: mdcDecls}); err != nil {
			t.Fatalf("mdc generation failed: %v", err)
		}
		for _, name := range []string{"root.go", "admin.go", "admin_list.go", "admin_delete.go", "admin_audit.go", "admin_about.go"} {
			if !bytes.Equal(writer.Files["cmd/app/"+name], expected[name].Data) {
				t.Fatalf("mdc generated %s differs from golden:\n%s", name, writer.Files["cmd/app/"+name])
			}
		}
	})
}

//go:embed templates/testdata/runtime/lifecycle_contracts.txtar
var lifecycleContractsFixture []byte

func TestLifecycleContracts(t *testing.T) {
	input, expected := splitInputExpected(txtar.Parse(lifecycleContractsFixture))
	var invocations []struct {
		Name, Stdin, Stdout, StderrContains string
		Args, Equivalent                    []string
		Status                              int
		File, Seed, Contents                string
		Missing, PlusMinus                  bool
	}
	if err := json.Unmarshal(expected["invocations.json"].Data, &invocations); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []struct {
		name, backend string
		separate      bool
	}{
		{"gnu", "gnu", false},
		{"go-flag", "go-flag", false},
		{"plus-minus", "plus-minus", false},
		{"separated", "plus-minus", true},
	} {
		t.Run(mode.name, func(t *testing.T) {
			source := t.TempDir()
			writer := NewCollectingFileWriter()
			opts := GenerateOptions{SeparateDispatch: mode.separate, CLIParser: mode.backend}
			if err := GenerateWithFS(input, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", opts); err != nil {
				t.Fatal(err)
			}
			for name, file := range input {
				writeRuntimeFixture(t, filepath.Join(source, name), string(file.Data))
			}
			for name, data := range writer.Files {
				writeRuntimeFixture(t, filepath.Join(source, name), string(data))
			}
			binary := buildGeneratedGo122Binary(t, source, filepath.Join(source, "lifecycle"), "./cmd/lifecycle")
			for _, inv := range invocations {
				if inv.PlusMinus && mode.backend != "plus-minus" {
					continue
				}
				t.Run(inv.Name, func(t *testing.T) {
					run := func(args []string) (string, string, int) {
						dir := t.TempDir()
						writeRuntimeFixture(t, filepath.Join(dir, "input.txt"), "file payload\n")
						if inv.Seed != "" {
							writeRuntimeFixture(t, filepath.Join(dir, inv.File), inv.Seed)
						}
						cmd := exec.Command(binary, args...)
						cmd.Dir = dir
						cmd.Env = append(os.Environ(), "COLUMNS=80")
						cmd.Stdin = strings.NewReader(inv.Stdin)
						var stdout, stderr bytes.Buffer
						cmd.Stdout, cmd.Stderr = &stdout, &stderr
						status := 0
						if err := cmd.Run(); err != nil {
							exit, ok := err.(*exec.ExitError)
							if !ok {
								t.Fatal(err)
							}
							status = exit.ExitCode()
						}
						if inv.File != "" {
							data, err := os.ReadFile(filepath.Join(dir, inv.File))
							if inv.Missing {
								if !os.IsNotExist(err) {
									t.Errorf("%v: %s exists or could not be checked: %v", args, inv.File, err)
								}
							} else if err != nil || string(data) != inv.Contents {
								t.Errorf("%v: %s = %q (%v), want %q", args, inv.File, data, err, inv.Contents)
							}
						}
						return stdout.String(), stderr.String(), status
					}
					stdout, stderr, status := run(inv.Args)
					if status != inv.Status || stdout != inv.Stdout {
						t.Errorf("%v: status=%d stdout=%q, want status=%d stdout=%q", inv.Args, status, stdout, inv.Status, inv.Stdout)
					}
					if inv.StderrContains == "" && stderr != "" || inv.StderrContains != "" && !strings.Contains(stderr, inv.StderrContains) {
						t.Errorf("%v: unexpected stderr %q", inv.Args, stderr)
					}
					if inv.Equivalent != nil {
						otherOut, otherErr, otherStatus := run(inv.Equivalent)
						if otherOut != stdout || otherErr != stderr || otherStatus != status {
							t.Errorf("%v and %v differ: (%q, %q, %d) versus (%q, %q, %d)", inv.Args, inv.Equivalent, stdout, stderr, status, otherOut, otherErr, otherStatus)
						}
					}
				})
			}
		})
	}
}

func TestGenerateIssue549Streams(t *testing.T) {
	archive := txtar.Parse(streamsFixture)
	input, expected := splitInputExpected(archive)

	generate := func() map[string][]byte {
		writer := NewCollectingFileWriter()
		if err := GenerateWithFS(input, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{}); err != nil {
			t.Fatal(err)
		}
		return writer.Files
	}

	files := generate()
	if !reflect.DeepEqual(files, generate()) {
		t.Fatal("nondeterministic generation")
	}

	for name, data := range files {
		if strings.Contains(string(data), `"github.com/arran4/go-subcommand"`) {
			t.Fatalf("runtime generator dependency in %s", name)
		}
	}

	if *updateGolden || os.Getenv("UPDATE_SNAPSHOTS") == "1" || os.Getenv("UPDATE_GOLDENS") == "1" {
		var buf bytes.Buffer
		buf.WriteString(strings.TrimSpace(string(archive.Comment)) + "\n")
		for _, f := range archive.Files {
			if strings.HasPrefix(f.Name, "input/") || f.Name == "expected/invocations.json" {
				buf.WriteString(string(txtar.Format(&txtar.Archive{Files: []txtar.File{f}})))
			}
		}
		for _, name := range []string{"root.go", "child.go", "mixed.go", "echo.go"} {
			if files["cmd/app/"+name] != nil {
				buf.WriteString(string(txtar.Format(&txtar.Archive{Files: []txtar.File{{
					Name: "expected/" + name,
					Data: files["cmd/app/"+name],
				}}})))
			}
		}
		if err := os.WriteFile("templates/testdata/runtime/issue549_streams.txtar", buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		streamsFixture = buf.Bytes()
		archive = txtar.Parse(streamsFixture)
		_, expected = splitInputExpected(archive)
	}

	for _, name := range []string{"root.go", "child.go", "mixed.go", "echo.go"} {
		golden, ok := expected[name]
		if !ok {
			t.Fatalf("missing expected golden %s", name)
		}
		generated, ok := files["cmd/app/"+name]
		if !ok {
			t.Fatalf("missing generated file cmd/app/%s", name)
		}
		if !bytes.Equal(generated, golden.Data) {
			t.Fatalf("generated %s differs from golden:\n%s", name, string(generated))
		}
	}

	dir := t.TempDir()
	for name, file := range input {
		writeRuntimeFixture(t, filepath.Join(dir, name), string(file.Data))
	}
	for name, data := range files {
		writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
	}

	streamUnitTest := `package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type countingReadCloser struct {
	r          io.Reader
	closeCount int
}

func (c *countingReadCloser) Read(p []byte) (int, error) { return c.r.Read(p) }
func (c *countingReadCloser) Close() error {
	c.closeCount++
	return nil
}

type countingWriteCloser struct {
	w          io.Writer
	closeCount int
	closed     bool
}

func (c *countingWriteCloser) Write(p []byte) (int, error) {
	if c.closed {
		return 0, errors.New("write after close")
	}
	return c.w.Write(p)
}
func (c *countingWriteCloser) Close() error {
	c.closeCount++
	c.closed = true
	return nil
}

type hookedFileReadCloser struct {
	*os.File
	onClose func()
}

func (h *hookedFileReadCloser) Close() error {
	if h.onClose != nil {
		h.onClose()
	}
	return h.File.Close()
}

type hookedFileWriteCloser struct {
	*os.File
	onClose func()
}

func (h *hookedFileWriteCloser) Close() error {
	if h.onClose != nil {
		h.onClose()
	}
	return h.File.Close()
}

func TestGeneratedRunWithStreamsHelpAndVersion(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := generatedRunWithStreams([]string{"--help"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("help exit code = %d, want 0", code)
	}
	if stdout.Len() != 0 {
		t.Fatalf("help stdout = %q, want empty", stdout.String())
	}
	if !strings.Contains(stderr.String(), "Usage: app [flags...]") {
		t.Fatalf("help stderr missing usage: %q", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = generatedRunWithStreams([]string{"version"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("version exit code = %d, want 0", code)
	}
	if stderr.Len() != 0 {
		t.Fatalf("version stderr = %q, want empty", stderr.String())
	}
	if !strings.Contains(stdout.String(), "Version: dev") {
		t.Fatalf("version stdout missing version: %q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = generatedRunWithStreams([]string{"--exit-err"}, &stdout, &stderr)
	if code != 42 {
		t.Fatalf("exit-err code = %d, want 42", code)
	}
	if !strings.Contains(stderr.String(), "Error: custom exit code") {
		t.Fatalf("exit-err stderr missing custom error: %q", stderr.String())
	}
}

func TestGeneratedRunWithStreamsConcurrency(t *testing.T) {
	const goroutines = 50
	var wg sync.WaitGroup
	wg.Add(goroutines)

	for i := 0; i < goroutines; i++ {
		go func(id int) {
			defer wg.Done()
			var stdout, stderr bytes.Buffer
			switch id % 4 {
			case 0:
				code := generatedRunWithStreams([]string{"version"}, &stdout, &stderr)
				if code != 0 || !strings.Contains(stdout.String(), "Version: dev") || stderr.Len() != 0 {
					t.Errorf("routine %d version failed: code=%d out=%q err=%q", id, code, stdout.String(), stderr.String())
				}
			case 1:
				code := generatedRunWithStreams([]string{"--help"}, &stdout, &stderr)
				if code != 0 || !strings.Contains(stderr.String(), "Usage: app") || stdout.Len() != 0 {
					t.Errorf("routine %d help failed: code=%d out=%q err=%q", id, code, stdout.String(), stderr.String())
				}
			case 2:
				code := generatedRunWithStreams([]string{"child", "-h"}, &stdout, &stderr)
				if code != 0 || !strings.Contains(stderr.String(), "Child command with go-flag parser.") || stdout.Len() != 0 {
					t.Errorf("routine %d child help failed: code=%d out=%q err=%q", id, code, stdout.String(), stderr.String())
				}
			case 3:
				code := generatedRunWithStreams([]string{"unknown"}, &stdout, &stderr)
				if code != 1 || !strings.Contains(stderr.String(), "unknown command: unknown") {
					t.Errorf("routine %d unknown failed: code=%d out=%q err=%q", id, code, stdout.String(), stderr.String())
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestRootCmdNewRootWithOptionsAndDashStreams(t *testing.T) {
	var stdout, stderr bytes.Buffer
	stdin := strings.NewReader("hello from injected stdin")
	root, err := NewRootWithOptions("app", "1.0", "none", "today", RootOptions{
		IO: CommandIO{
			Stdin:  stdin,
			Stdout: &stdout,
			Stderr: &stderr,
		},
	})
	if err != nil {
		t.Fatalf("NewRootWithOptions: %v", err)
	}

	err = root.Execute([]string{"echo", "--in=-", "--out=-"})
	if err != nil {
		t.Fatalf("Execute echo: %v", err)
	}
	if got := stdout.String(); got != "hello from injected stdin" {
		t.Fatalf("echo stdout = %q, want %q", got, "hello from injected stdin")
	}
}

func TestRootCmdBorrowedCloserOwnership(t *testing.T) {
	var outBuf, errBuf bytes.Buffer
	inCloser := &countingReadCloser{r: strings.NewReader("borrowed closer payload")}
	outCloser := &countingWriteCloser{w: &outBuf}

	root, err := NewRootWithOptions("app", "1.0", "none", "today", RootOptions{
		IO: CommandIO{
			Stdin:  inCloser,
			Stdout: outCloser,
			Stderr: &errBuf,
		},
	})
	if err != nil {
		t.Fatalf("NewRootWithOptions: %v", err)
	}

	if err := root.Execute([]string{"echo", "--close-in=-", "--close-out=-"}); err != nil {
		t.Fatalf("Execute echo borrowed closer: %v", err)
	}
	if got := outBuf.String(); got != "borrowed closer payload" {
		t.Fatalf("stdout = %q, want %q", got, "borrowed closer payload")
	}
	if inCloser.closeCount != 0 {
		t.Fatalf("borrowed stdin close count = %d, want 0", inCloser.closeCount)
	}
	if outCloser.closeCount != 0 {
		t.Fatalf("borrowed stdout close count = %d, want 0", outCloser.closeCount)
	}
	if _, err := outCloser.Write([]byte("!")); err != nil {
		t.Fatalf("caller write after command returned failed: %v", err)
	}
}

func TestRootCmdActualFileCleanup(t *testing.T) {
	tmpDir := t.TempDir()
	inPath := filepath.Join(tmpDir, "in.txt")
	outPath := filepath.Join(tmpDir, "out.txt")
	if err := os.WriteFile(inPath, []byte("file cleanup payload"), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	origOpenReader, origOpenWriter := generatedOpenReader, generatedOpenWriter
	t.Cleanup(func() {
		generatedOpenReader, generatedOpenWriter = origOpenReader, origOpenWriter
	})

	var inCloseCount, outCloseCount int
	generatedOpenReader = func(name string) (io.ReadCloser, error) {
		f, err := origOpenReader(name)
		if err != nil {
			return nil, err
		}
		return &hookedFileReadCloser{File: f.(*os.File), onClose: func() { inCloseCount++ }}, nil
	}
	generatedOpenWriter = func(name string) (io.WriteCloser, error) {
		f, err := origOpenWriter(name)
		if err != nil {
			return nil, err
		}
		return &hookedFileWriteCloser{File: f.(*os.File), onClose: func() { outCloseCount++ }}, nil
	}

	root, err := NewRoot("app", "1.0", "none", "today")
	if err != nil {
		t.Fatalf("NewRoot: %v", err)
	}
	if err := root.Execute([]string{"echo", "--in=" + inPath, "--out=" + outPath}); err != nil {
		t.Fatalf("Execute file copy: %v", err)
	}
	got, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read output file: %v", err)
	}
	if string(got) != "file cleanup payload" {
		t.Fatalf("output file = %q, want %q", string(got), "file cleanup payload")
	}
	if inCloseCount != 1 || outCloseCount != 1 {
		t.Fatalf("file close counts: in=%d out=%d, want 1 each", inCloseCount, outCloseCount)
	}
}

func TestRootCmdStandaloneBorrowedStdoutNotClosed(t *testing.T) {
	emptyIn := filepath.Join(t.TempDir(), "empty.txt")
	if err := os.WriteFile(emptyIn, nil, 0o644); err != nil {
		t.Fatalf("write empty input: %v", err)
	}
	root, err := NewRoot("app", "1.0", "none", "today")
	if err != nil {
		t.Fatalf("NewRoot: %v", err)
	}
	if err := root.Execute([]string{"echo", "--in=" + emptyIn, "--close-out=-"}); err != nil {
		t.Fatalf("Execute standalone borrowed closer: %v", err)
	}
	if _, err := os.Stdout.Stat(); err != nil {
		t.Fatalf("os.Stdout should remain open after closing borrowed adapter: %v", err)
	}
}
`
	writeRuntimeFixture(t, filepath.Join(dir, "cmd/app/stream_test.go"), streamUnitTest)

	unitTest := exec.Command("go", "test", "-race", "./cmd/app", "-run", "TestGeneratedRunWithStreams|TestRootCmd")
	unitTest.Dir = dir
	if out, err := unitTest.CombinedOutput(); err != nil {
		t.Fatalf("stream race unit tests failed: %v\n%s", err, out)
	}

	binary := filepath.Join(dir, "app")
	build := exec.Command("go", "build", "-o", binary, "./cmd/app")
	build.Dir = dir
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	binary122 := buildGeneratedGo122Binary(t, dir, filepath.Join(dir, "app-122"), "./cmd/app")
	binaries := []string{binary, binary122}

	var invocations []struct {
		Args   []string
		Stdout string
		Stderr string
		Status int
	}
	if err := json.Unmarshal(expected["invocations.json"].Data, &invocations); err != nil {
		t.Fatalf("unmarshal invocations: %v", err)
	}

	for _, bin := range binaries {
		for _, inv := range invocations {
			cmd := exec.Command(bin, inv.Args...)
			cmd.Dir = dir
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			err := cmd.Run()
			status := 0
			if err != nil {
				if exitErr, ok := err.(*exec.ExitError); ok {
					status = exitErr.ExitCode()
				} else {
					t.Fatalf("run failed: %v", err)
				}
			}
			gotStderr := strings.ReplaceAll(stderr.String(), bin, "app")
			if status != inv.Status || stdout.String() != inv.Stdout || gotStderr != inv.Stderr {
				t.Errorf("%v on %s: status=%d stdout=%q stderr=%q; want status=%d stdout=%q stderr=%q",
					inv.Args, filepath.Base(bin), status, stdout.String(), gotStderr, inv.Status, inv.Stdout, inv.Stderr)
			}
		}
	}
}

func buildGeneratedGo122Binary(t *testing.T, dir, outPath, pkg string) string {
	t.Helper()
	var env122 []string
	for _, env := range os.Environ() {
		if strings.HasPrefix(env, "GOROOT=") || strings.HasPrefix(env, "GOTOOLDIR=") || strings.HasPrefix(env, "GOTOOLCHAIN=") {
			continue
		}
		env122 = append(env122, env)
	}
	env122 = append(env122, "GOTOOLCHAIN=go1.22.12")

	verCmd := exec.Command("go", "version")
	verCmd.Env = env122
	verOut, err := verCmd.CombinedOutput()
	if err != nil || !strings.Contains(string(verOut), "go1.22") {
		t.Fatalf("expected Go 1.22 toolchain for compatibility test, got %q (err: %v)", strings.TrimSpace(string(verOut)), err)
	}

	build122 := exec.Command("go", "build", "-o", outPath, pkg)
	build122.Dir = dir
	build122.Env = env122
	if out, err := build122.CombinedOutput(); err != nil {
		t.Fatalf("go 1.22.12 build failed: %v\n%s", err, out)
	}
	t.Logf("Go 1.22 toolchain verified: %s", strings.TrimSpace(string(verOut)))
	return outPath
}

func TestGenerateIssue549Collisions(t *testing.T) {
	archive := txtar.Parse(streamsCollisionsFixture)
	input, expected := splitInputExpected(archive)

	generate := func() map[string][]byte {
		writer := NewCollectingFileWriter()
		if err := GenerateWithFS(input, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{}); err != nil {
			t.Fatal(err)
		}
		return writer.Files
	}

	files := generate()
	if !reflect.DeepEqual(files, generate()) {
		t.Fatal("nondeterministic generation")
	}

	for name, data := range files {
		if strings.Contains(string(data), `"github.com/arran4/go-subcommand"`) {
			t.Fatalf("runtime generator dependency in %s", name)
		}
	}

	goldenNames := []string{"root.go", "process.go", "sub_a.go"}
	if *updateGolden || os.Getenv("UPDATE_SNAPSHOTS") == "1" || os.Getenv("UPDATE_GOLDENS") == "1" {
		var buf bytes.Buffer
		buf.WriteString(strings.TrimSpace(string(archive.Comment)) + "\n")
		for _, f := range archive.Files {
			if strings.HasPrefix(f.Name, "input/") {
				buf.WriteString(string(txtar.Format(&txtar.Archive{Files: []txtar.File{f}})))
			}
		}
		for _, name := range goldenNames {
			if files["cmd/app/"+name] != nil {
				buf.WriteString(string(txtar.Format(&txtar.Archive{Files: []txtar.File{{
					Name: "expected/" + name,
					Data: files["cmd/app/"+name],
				}}})))
			}
		}
		if err := os.WriteFile("templates/testdata/runtime/issue549_collisions.txtar", buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		streamsCollisionsFixture = buf.Bytes()
		archive = txtar.Parse(streamsCollisionsFixture)
		_, expected = splitInputExpected(archive)
	}

	for _, name := range goldenNames {
		golden, ok := expected[name]
		if !ok {
			t.Fatalf("missing expected golden %s", name)
		}
		generated, ok := files["cmd/app/"+name]
		if !ok {
			t.Fatalf("missing generated file cmd/app/%s", name)
		}
		if !bytes.Equal(generated, golden.Data) {
			t.Fatalf("generated %s differs from golden:\n%s", name, string(generated))
		}
	}

	dir := t.TempDir()
	for name, file := range input {
		writeRuntimeFixture(t, filepath.Join(dir, name), string(file.Data))
	}
	for name, data := range files {
		writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
	}

	collisionTest := `package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestCollisionsRuntimeConstructorsAndCommands(t *testing.T) {
	if _, err := NewRoot("app", "1.0", "c", "d"); err != nil {
		t.Fatalf("NewRoot failed: %v", err)
	}

	ctxRoot, err := NewRootWithContext("app", "1.0", "c", "d", "ctx-io", "ctx-name")
	if err != nil {
		t.Fatalf("NewRootWithContext failed: %v", err)
	}
	if ctxRoot.IO != "ctx-io" || ctxRoot.name != "ctx-name" {
		t.Fatalf("context fields mismatch: IO=%q name=%q", ctxRoot.IO, ctxRoot.name)
	}

	var out, errOut bytes.Buffer
	optsRoot, err := NewRootWithOptions("app", "1.0", "c", "d", RootOptions{
		Streams: CommandIO{
			Stdout: &out,
			Stderr: &errOut,
		},
		IO:   "opt-io",
		name: "opt-name",
	})
	if err != nil {
		t.Fatalf("NewRootWithOptions failed: %v", err)
	}
	if err := optsRoot.Execute([]string{"version"}); err != nil {
		t.Fatalf("version execute failed: %v", err)
	}
	if !strings.Contains(out.String(), "Version: 1.0") {
		t.Fatalf("version stdout = %q, want Version: 1.0", out.String())
	}

	if err := optsRoot.Execute([]string{"--in-arg=vIn", "--out-arg=vOut", "--err-arg=vErr"}); err != nil {
		t.Fatalf("root action execute failed: %v", err)
	}
	if optsRoot.Stdin != "vIn" || optsRoot.Stdout != "vOut" || optsRoot.Stderr != "vErr" {
		t.Fatalf("root param fields mismatch: %q %q %q", optsRoot.Stdin, optsRoot.Stdout, optsRoot.Stderr)
	}
	if err := optsRoot.Execute([]string{"sub-a", "--sub-stdout=val"}); err != nil {
		t.Fatalf("sub-a execute failed: %v", err)
	}
	if err := optsRoot.Execute([]string{"sub-b"}); err != nil {
		t.Fatalf("sub-b execute failed: %v", err)
	}
}
`
	writeRuntimeFixture(t, filepath.Join(dir, "cmd/app/collisions_test.go"), collisionTest)

	unitCmd := exec.Command("go", "test", "-race", "./...")
	unitCmd.Dir = dir
	if out, err := unitCmd.CombinedOutput(); err != nil {
		t.Fatalf("collision module go test failed: %v\n%s", err, out)
	}

	bin := filepath.Join(dir, "collisions")
	buildLocal := exec.Command("go", "build", "-o", bin, "./cmd/app")
	buildLocal.Dir = dir
	buildLocal.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	if out, err := buildLocal.CombinedOutput(); err != nil {
		t.Fatalf("local build failed: %v\n%s", err, out)
	}

	bin122 := buildGeneratedGo122Binary(t, dir, filepath.Join(dir, "collisions-122"), "./cmd/app")

	for _, b := range []string{bin, bin122} {
		for _, args := range [][]string{
			{"version"},
			{"--in-arg=a", "--out-arg=b", "--err-arg=c"},
			{"sub-a", "--sub-stdout=x"},
			{"sub-b"},
			{"command-io"},
			{"root-options"},
			{"new-root-with-options"},
			{"new-root-with-context"},
		} {
			cmd := exec.Command(b, args...)
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s %v failed: %v\n%s", filepath.Base(b), args, err, out)
			}
		}
	}
}

func TestGenerateIssue561Requires(t *testing.T) {
	archive := txtar.Parse(issue561RequiresFixture)
	input, expected := splitInputExpected(archive)
	var invocations []struct {
		Args   []string
		Stdout string
		Status int
	}
	if err := json.Unmarshal(expected["invocations.json"].Data, &invocations); err != nil {
		t.Fatal(err)
	}

	goldenFiles := []string{
		"root.go",
		"api.go",
		"api_health.go",
		"api_profile.go",
		"api_users.go",
		"api_users_list.go",
		"api_users_delete.go",
		"admin.go",
		"admin_ping.go",
		"admin_inspect.go",
		"jobs.go",
		"jobs_run.go",
		"jobs_custom.go",
		"db.go",
		"db_query.go",
		"stores.go",
		"stores_sync.go",
		"compat.go",
	}

	for _, backend := range []string{"gnu", "go-flag", "plus-minus"} {
		t.Run(backend, func(t *testing.T) {
			generate := func() map[string][]byte {
				writer := NewCollectingFileWriter()
				if err := GenerateWithFS(input, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{CLIParser: backend}); err != nil {
					t.Fatal(err)
				}
				return writer.Files
			}
			files := generate()
			if !reflect.DeepEqual(files, generate()) {
				t.Fatal("nondeterministic generation")
			}

			// Verify zero runtime dependency on go-subcommand.
			for name, data := range files {
				if strings.Contains(string(data), `"github.com/arran4/go-subcommand"`) {
					t.Fatalf("runtime generator dependency in %s", name)
				}
			}

			// Type-alias leaf api_profile.go uses *app.UserAlias and must not emit unused auth import.
			if bytes.Contains(files["cmd/app/api_profile.go"], []byte(`"example.com/requiresapp/auth"`)) {
				t.Fatalf("api_profile.go unexpectedly imports auth package:\n%s", files["cmd/app/api_profile.go"])
			}

			if *updateGolden && backend == "gnu" {
				var buf bytes.Buffer
				buf.WriteString(strings.TrimSpace(string(archive.Comment)) + "\n")
				for _, f := range archive.Files {
					if strings.HasPrefix(f.Name, "input/") || f.Name == "expected/invocations.json" {
						buf.WriteString(string(txtar.Format(&txtar.Archive{Files: []txtar.File{f}})))
					}
				}
				for _, name := range goldenFiles {
					buf.WriteString(string(txtar.Format(&txtar.Archive{Files: []txtar.File{{
						Name: "expected/" + name,
						Data: files["cmd/app/"+name],
					}}})))
				}
				if err := os.WriteFile("templates/testdata/runtime/issue561_requires.txtar", buf.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
				t.Log("updated issue561_requires.txtar")
				return
			}

			if backend == "gnu" {
				for _, name := range goldenFiles {
					golden, ok := expected[name]
					if !ok {
						t.Fatalf("missing expected golden %s", name)
					}
					if !bytes.Equal(files["cmd/app/"+name], golden.Data) {
						t.Fatalf("generated %s differs from golden:\n%s", name, files["cmd/app/"+name])
					}
				}
			}

			// Materialize and compile with local Go toolchain.
			dir := t.TempDir()
			for name, file := range input {
				writeRuntimeFixture(t, filepath.Join(dir, name), string(file.Data))
			}
			for name, data := range files {
				writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
			}
			binary := filepath.Join(dir, "app")
			build := exec.Command("go", "build", "-o", binary, "./cmd/app")
			build.Dir = dir
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("local build: %v\n%s", err, out)
			}

			// Also verify actual Go 1.22 toolchain compilation and execution!
			go122Binary := buildGeneratedGo122Binary(t, dir, filepath.Join(dir, "app-go122"), "./cmd/app")

			for _, bin := range []string{binary, go122Binary} {
				for _, invocation := range invocations {
					command := exec.Command(bin, invocation.Args...)
					command.Dir = dir
					command.Env = append(os.Environ(), "COLUMNS=80")
					var stdout, stderr bytes.Buffer
					command.Stdout, command.Stderr = &stdout, &stderr
					err := command.Run()
					status := 0
					if err != nil {
						if exit, ok := err.(*exec.ExitError); ok {
							status = exit.ExitCode()
						} else {
							t.Fatal(err)
						}
					}
					if status != invocation.Status || stdout.String() != invocation.Stdout {
						t.Errorf("%s %v: status=%d stdout=%q stderr=%q; want status=%d stdout=%q",
							filepath.Base(bin), invocation.Args, status, stdout.String(), stderr.String(), invocation.Status, invocation.Stdout)
					}
				}
			}

			// Verify help, usage, version, unknown command, and invalid flag suppress business execution.
			suppressCases := []struct {
				args   []string
				wantOK bool
			}{
				{[]string{"api", "--help"}, true},
				{[]string{"api", "users", "list", "--help"}, true},
				{[]string{"admin", "--help"}, true},
				{[]string{"jobs", "run", "--help"}, true},
				{[]string{"help", "api", "users", "list"}, true},
				{[]string{"usage"}, true},
				{[]string{"version"}, true},
				{[]string{"api", "unknown-cmd"}, false},
				{[]string{"admin", "unknown-cmd"}, false},
				{[]string{"jobs", "run", "--unknown-flag"}, false},
			}
			if backend != "go-flag" {
				suppressCases = append(suppressCases, struct {
					args   []string
					wantOK bool
				}{[]string{"unknown-cmd"}, false})
			}
			if backend == "plus-minus" {
				suppressCases = append(suppressCases,
					struct {
						args   []string
						wantOK bool
					}{[]string{"jobs", "run", "--dry-run", "--help"}, true},
					struct {
						args   []string
						wantOK bool
					}{[]string{"jobs", "run", "++unknown-plus"}, false},
				)
			}
			for _, suppress := range suppressCases {
				command := exec.Command(binary, suppress.args...)
				command.Dir = dir
				var stdout, stderr bytes.Buffer
				command.Stdout, command.Stderr = &stdout, &stderr
				err := command.Run()
				if suppress.wantOK && err != nil {
					t.Errorf("%v: unexpected error %v (stderr=%q)", suppress.args, err, stderr.String())
				}
				if !suppress.wantOK && err == nil {
					t.Errorf("%v: expected error, got nil", suppress.args)
				}
				combined := stdout.String() + stderr.String()
				for _, marker := range []string{"auth:", "jobs:", "db:", "storea:", "storeb:", "action:", "close:"} {
					if strings.Contains(combined, marker) {
						t.Errorf("%v: unexpected business side effect %q in output:\n%s", suppress.args, marker, combined)
					}
				}
			}

			// Failures and partial cleanup verification.
			t.Run("failure_and_partial_cleanup", func(t *testing.T) {
				for _, fc := range []struct {
					name        string
					args        []string
					env         string
					wantStdout  string
					forbidOut   []string
					wantErrText string
				}{
					{
						name:        "FAIL_USER",
						args:        []string{"api", "users", "list"},
						env:         "FAIL_USER=1",
						wantStdout:  "auth:current-user:fail\n",
						forbidOut:   []string{"auth:require-admin", "action:"},
						wantErrText: "user lookup failed",
					},
					{
						name:        "FAIL_ADMIN",
						args:        []string{"admin", "inspect"},
						env:         "FAIL_ADMIN=1",
						wantStdout:  "auth:current-user\nauth:require-admin:admin\n",
						forbidOut:   []string{"auth:audit-trail", "action:"},
						wantErrText: "admin authorization failed",
					},
					{
						name:        "FAIL_CLIENT_CLOSES_STORE",
						args:        []string{"jobs", "run", "--check-err"},
						env:         "FAIL_CLIENT=1",
						wantStdout:  "jobs:load-meta\njobs:open-store:prod:cli-default\njobs:open-client:prod\naction:jobs-run:check-err:true:true\nclose:store:prod\n",
						forbidOut:   []string{"close:client"},
						wantErrText: "client open failed",
					},
					{
						name:        "FAIL_CLOSE",
						args:        []string{"jobs", "run"},
						env:         "FAIL_CLOSE=1",
						wantStdout:  "jobs:load-meta\njobs:open-store:prod:cli-default\njobs:open-client:prod\naction:jobs-run:live:prod:cli-default:v1\nclose:client:prod\nclose:store:prod\n",
						wantErrText: "store close failed",
					},
				} {
					command := exec.Command(binary, fc.args...)
					command.Dir = dir
					command.Env = append(os.Environ(), fc.env)
					var stdout, stderr bytes.Buffer
					command.Stdout, command.Stderr = &stdout, &stderr
					err := command.Run()
					if err == nil {
						t.Errorf("%s: expected error, got nil", fc.name)
					}
					if stdout.String() != fc.wantStdout {
						t.Errorf("%s: stdout = %q, want %q", fc.name, stdout.String(), fc.wantStdout)
					}
					if !strings.Contains(stderr.String(), fc.wantErrText) {
						t.Errorf("%s: stderr = %q, want %q", fc.name, stderr.String(), fc.wantErrText)
					}
					for _, bad := range fc.forbidOut {
						if strings.Contains(stdout.String(), bad) {
							t.Errorf("%s: unexpected output %q in %q", fc.name, bad, stdout.String())
						}
					}
				}
			})

			// In-process reuse, root constructor context injection, stream capture, cached error, and -race verification.
			{
				testSrc := `package main

import (
	"bytes"
	"strings"
	"testing"

	"example.com/requiresapp/jobs"
)

func TestRequires_InProcessReuseContextAndCachedError(t *testing.T) {
	var out, errBuf bytes.Buffer
	root, err := NewRootWithOptions("app", "", "", "", RootOptions{
		IO: CommandIO{Stdout: &out, Stderr: &errBuf},
		rt: &jobs.Runtime{ID: "ctx-42"},
	})
	if err != nil {
		t.Fatalf("NewRootWithOptions: %v", err)
	}

	// Sequential reuse across different routes resets memoization and cleanups cleanly.
	if err := root.Execute([]string{"api", "health"}); err != nil {
		t.Fatalf("health: %v", err)
	}
	if err := root.Execute([]string{"jobs", "run"}); err != nil {
		t.Fatalf("jobs run 1: %v", err)
	}
	if err := root.Execute([]string{"jobs", "run"}); err != nil {
		t.Fatalf("jobs run 2: %v", err)
	}

	// Help on reused root suppresses business execution.
	if err := root.Execute([]string{"api", "users", "--help"}); err != nil {
		t.Fatalf("help: %v", err)
	}
	if strings.Contains(out.String()+errBuf.String(), "auth:current-user") {
		t.Fatalf("help unexpectedly triggered auth acquisition: out=%q err=%q", out.String(), errBuf.String())
	}

	// Cached error on repeated lazy callable invocation without duplicate acquisition.
	t.Setenv("FAIL_CLIENT", "1")
	err = root.Execute([]string{"jobs", "run", "--check-err"})
	if err == nil || !strings.Contains(err.Error(), "client open failed") {
		t.Fatalf("expected client open failed, got %v", err)
	}
	// Reset worked again after error if FAIL_CLIENT is cleared.
	t.Setenv("FAIL_CLIENT", "0")
	if err := root.Execute([]string{"api", "users", "list"}); err != nil {
		t.Fatalf("post-error reuse failed: %v", err)
	}
}
`
				writeRuntimeFixture(t, filepath.Join(dir, "cmd", "app", "requires_runtime_test.go"), testSrc)
				cmd := exec.Command("go", "test", "-race", "-v", "./cmd/app")
				cmd.Dir = dir
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("go test -race ./cmd/app failed: %v\n%s", err, out)
				}
				if strings.Count(string(out), "jobs:open-store:prod:ctx-42") != 3 {
					t.Fatalf("expected 3 isolated ctx-42 executions in output:\n%s", out)
				}
			}

			if backend == "plus-minus" {
				t.Run("plus_minus_staged_commit", func(t *testing.T) {
					pmCases := []struct {
						args       []string
						wantStdout string
					}{
						{
							args:       []string{"--env=dev", "jobs", "run"},
							wantStdout: "jobs:load-meta\njobs:open-store:dev:cli-default\njobs:open-client:dev\naction:jobs-run:live:dev:cli-default:v1\nclose:client:dev\nclose:store:dev\n",
						},
						{
							args:       []string{"jobs", "run", "--dry-run", "++dry-run"},
							wantStdout: "jobs:load-meta\njobs:open-store:prod:cli-default\njobs:open-client:prod\naction:jobs-run:live:prod:cli-default:v1\nclose:client:prod\nclose:store:prod\n",
						},
						{
							args:       []string{"--env=stage", "jobs", "custom", "--env=hotfix"},
							wantStdout: "jobs:open-store:hotfix:cli-default\naction:jobs-custom:hotfix:hotfix\nclose:store:hotfix\n",
						},
					}
					for _, bin := range []string{binary, go122Binary} {
						for _, pc := range pmCases {
							command := exec.Command(bin, pc.args...)
							command.Dir = dir
							var stdout, stderr bytes.Buffer
							command.Stdout, command.Stderr = &stdout, &stderr
							if err := command.Run(); err != nil {
								t.Fatalf("%s %v failed: %v\nstderr=%s\nstdout=%s", filepath.Base(bin), pc.args, err, stderr.String(), stdout.String())
							}
							if stdout.String() != pc.wantStdout {
								t.Fatalf("%s %v stdout = %q, want %q", filepath.Base(bin), pc.args, stdout.String(), pc.wantStdout)
							}
						}
					}
				})
			}
		})
	}

	// Native .mdc configuration equivalence: strip Requires directives & metadata comments into CommandDeclarations.
	if !*updateGolden {
		t.Run("mdc_native_config_equivalence", func(t *testing.T) {
			mdcDecls := []parsers.CommandDeclaration{
				{Kind: "command", Path: "app api", Text: "Description: API endpoints.\nRequires: \"example.com/requiresapp/auth\".CurrentUser\n", Filename: "commands.mdc", Line: 1},
				{Kind: "command", Path: "app api users", Text: "Description: User management.\nRequires: \"example.com/requiresapp/auth\".RequireAdmin\n", Filename: "commands.mdc", Line: 4},
				{Kind: "command", Path: "app admin", Text: "Description: Admin commands.\nRequires: \"example.com/requiresapp/auth\".RequireAdmin, \"example.com/requiresapp/auth\".AuditTrail (always)\nRequires: \"example.com/requiresapp/auth\".CurrentUser\n", Filename: "commands.mdc", Line: 7},
				{Kind: "command", Path: "app admin ping", Text: "Requires: \"example.com/requiresapp/auth\".CurrentUser\n", Filename: "commands.mdc", Line: 11},
				{Kind: "command", Path: "app jobs", Text: "Description: Background jobs.\nRequires: \"example.com/requiresapp/jobs\".OpenClient, \"example.com/requiresapp/jobs\".OpenStore, \"example.com/requiresapp/jobs\".LoadMeta\n", Filename: "commands.mdc", Line: 13},
				{Kind: "command", Path: "app db", Text: "Description: Database commands.\nRequires: \"example.com/requiresapp/db\".PrimaryDB, \"example.com/requiresapp/db\".ReplicaDB\n", Filename: "commands.mdc", Line: 16},
				{Kind: "command", Path: "app stores", Text: "Description: Multiple packages exporting Open.\nRequires: \"example.com/requiresapp/storea\".Open, \"example.com/requiresapp/storeb\".Open\n", Filename: "commands.mdc", Line: 19},
				{Kind: "command", Path: "app compat", Text: "Requires: \"example.com/requiresapp/auth\".CurrentUser\n", Filename: "commands.mdc", Line: 22},
			}

			mdcInput := fstest.MapFS{}
			for k, v := range input {
				if k == "app.go" {
					s := string(v.Data)
					for _, rm := range []string{
						"// API is a command `app api` -- API endpoints.\n// Requires: auth.CurrentUser\n\n",
						"// Users is a command `app api users` -- User management.\n// Requires: auth.RequireAdmin\n\n",
						"// Admin is a command `app admin` -- Admin commands.\n// Requires: auth.RequireAdmin, auth.AuditTrail (always)\n// Requires: auth.CurrentUser\n\n",
						"// Requires: auth.CurrentUser\n",
						"// Jobs is a command `app jobs` -- Background jobs.\n// Requires: jobs.OpenClient, jobs.OpenStore, jobs.LoadMeta\n\n",
						"// DB is a command `app db` -- Database commands.\n// Requires: db.PrimaryDB, db.ReplicaDB\n\n",
						"// Stores is a command `app stores` -- Multiple packages exporting Open.\n// Requires: storea.Open, storeb.Open\n\n",
					} {
						s = strings.ReplaceAll(s, rm, "")
					}
					mdcInput[k] = &fstest.MapFile{Data: []byte(s)}
				} else {
					mdcInput[k] = v
				}
			}

			writer := NewCollectingFileWriter()
			if err := GenerateWithFS(mdcInput, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{CLIParser: "gnu", CommandDeclarations: mdcDecls}); err != nil {
				t.Fatalf("mdc generation failed: %v", err)
			}
			for _, name := range goldenFiles {
				if expected[name] == nil {
					t.Fatalf("missing expected %s (run with -update first)", name)
				}
				if !bytes.Equal(writer.Files["cmd/app/"+name], expected[name].Data) {
					t.Fatalf("mdc generated %s differs from comment golden:\n%s", name, writer.Files["cmd/app/"+name])
				}
			}
		})
	}

	// Negative generation tests covering #561 diagnostics.
	t.Run("negative_diagnostics", func(t *testing.T) {
		baseAuth := input["auth/auth.go"].Data
		baseDB := input["db/db.go"].Data
		baseMod := input["go.mod"].Data
		cases := []struct {
			name    string
			extra   map[string]string
			appSrc  string
			wantErr string
		}{
			{
				name: "ambiguous_type",
				appSrc: `package app
import "example.com/requiresapp/db"
// Root is a subcommand ` + "`app`" + `
// Requires: db.PrimaryDB, db.ReplicaDB
func Root(c *db.Conn) error { return nil }
`,
				wantErr: "ambiguous",
			},
			{
				name: "ambiguous_type_alias",
				appSrc: `package app
import "example.com/requiresapp/db"
type ConnAlias = db.Conn
// Root is a subcommand ` + "`app`" + `
// Requires: db.PrimaryDB, db.ReplicaDB
func Root(c *ConnAlias) error { return nil }
`,
				wantErr: "ambiguous",
			},
			{
				name: "cycle",
				extra: map[string]string{
					"cyc/cyc.go": "package cyc\ntype A struct{}\ntype B struct{}\nfunc MakeA(b *B) (*A, error) { return nil, nil }\nfunc MakeB(a *A) (*B, error) { return nil, nil }\n",
				},
				appSrc: `package app
import "example.com/requiresapp/cyc"
// Root is a subcommand ` + "`app`" + `
// Requires: cyc.MakeA, cyc.MakeB
func Root() error { return nil }
`,
				wantErr: "cycle",
			},
			{
				name: "unimported_qualifier",
				appSrc: `package app
// Root is a subcommand ` + "`app`" + `
// Requires: auth.CurrentUser
func Root() error { return nil }
`,
				wantErr: "unimported package qualifier",
			},
			{
				name: "negated_requirement",
				appSrc: `package app
// Root is a subcommand ` + "`app`" + `
// Requires: !auth.Check
func Root() error { return nil }
`,
				wantErr: "negative requirement",
			},
			{
				name: "invalid_signature_zero_returns",
				extra: map[string]string{
					"bad/bad.go": "package bad\nfunc Nothing() {}\n",
				},
				appSrc: `package app
import "example.com/requiresapp/bad"
// Root is a subcommand ` + "`app`" + `
// Requires: bad.Nothing
func Root() error { return nil }
`,
				wantErr: "0 return values",
			},
			{
				name: "infallible_callable_on_fallible_provider",
				appSrc: `package app
import "example.com/requiresapp/auth"
// Root is a subcommand ` + "`app`" + `
// Requires: auth.CurrentUser
func Root(u func() *auth.User) error { return nil }
`,
				wantErr: "infallible callable",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				fsys := fstest.MapFS{
					"go.mod":       &fstest.MapFile{Data: baseMod},
					"auth/auth.go": &fstest.MapFile{Data: baseAuth},
					"db/db.go":     &fstest.MapFile{Data: baseDB},
					"app.go":       &fstest.MapFile{Data: []byte(tc.appSrc)},
				}
				for p, src := range tc.extra {
					fsys[p] = &fstest.MapFile{Data: []byte(src)}
				}
				writer := NewCollectingFileWriter()
				err := GenerateWithFS(fsys, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{CLIParser: "gnu"})
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("got err=%v, want %q", err, tc.wantErr)
				}
			})
		}
	})
}

func runGeneratedRuntimeFixtureSuite(
	t *testing.T,
	fixtureBytes []byte,
	txtarRelPath string,
	goldenFiles []string,
	extraChecks func(t *testing.T, backend, dir, binary, go122Binary string),
) {
	t.Helper()
	archive := txtar.Parse(fixtureBytes)
	input, expected := splitInputExpected(archive)
	var invocations []struct {
		Args   []string
		Stdout string
		Status int
	}
	if err := json.Unmarshal(expected["invocations.json"].Data, &invocations); err != nil {
		t.Fatal(err)
	}

	for _, backend := range []string{"gnu", "go-flag", "plus-minus"} {
		t.Run(backend, func(t *testing.T) {
			generate := func() map[string][]byte {
				writer := NewCollectingFileWriter()
				if err := GenerateWithFS(input, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{CLIParser: backend}); err != nil {
					t.Fatal(err)
				}
				return writer.Files
			}
			files := generate()
			if !reflect.DeepEqual(files, generate()) {
				t.Fatal("nondeterministic generation")
			}
			for name, data := range files {
				if strings.Contains(string(data), `"github.com/arran4/go-subcommand"`) {
					t.Fatalf("runtime generator dependency in %s", name)
				}
			}

			if *updateGolden && backend == "gnu" {
				var buf bytes.Buffer
				if comment := strings.TrimSpace(string(archive.Comment)); comment != "" {
					buf.WriteString(comment + "\n")
				}
				for _, f := range archive.Files {
					if strings.HasPrefix(f.Name, "input/") || f.Name == "expected/invocations.json" {
						buf.WriteString(string(txtar.Format(&txtar.Archive{Files: []txtar.File{f}})))
					}
				}
				for _, name := range goldenFiles {
					buf.WriteString(string(txtar.Format(&txtar.Archive{Files: []txtar.File{{
						Name: "expected/" + name,
						Data: files["cmd/app/"+name],
					}}})))
				}
				if err := os.WriteFile(txtarRelPath, buf.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
				t.Logf("updated %s", txtarRelPath)
				return
			}

			if backend == "gnu" {
				for _, name := range goldenFiles {
					golden, ok := expected[name]
					if !ok {
						t.Fatalf("missing expected golden %s", name)
					}
					if !bytes.Equal(files["cmd/app/"+name], golden.Data) {
						t.Fatalf("generated %s differs from golden:\n%s", name, files["cmd/app/"+name])
					}
				}
			}

			dir := t.TempDir()
			for name, file := range input {
				writeRuntimeFixture(t, filepath.Join(dir, name), string(file.Data))
			}
			for name, data := range files {
				writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
			}
			binary := filepath.Join(dir, "app")
			build := exec.Command("go", "build", "-o", binary, "./cmd/app")
			build.Dir = dir
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("local build: %v\n%s", err, out)
			}
			go122Binary := buildGeneratedGo122Binary(t, dir, filepath.Join(dir, "app-go122"), "./cmd/app")

			for _, bin := range []string{binary, go122Binary} {
				for _, invocation := range invocations {
					command := exec.Command(bin, invocation.Args...)
					command.Dir = dir
					command.Env = append(os.Environ(), "COLUMNS=80")
					var stdout, stderr bytes.Buffer
					command.Stdout, command.Stderr = &stdout, &stderr
					err := command.Run()
					status := 0
					if err != nil {
						if exit, ok := err.(*exec.ExitError); ok {
							status = exit.ExitCode()
						} else {
							t.Fatal(err)
						}
					}
					if status != invocation.Status || stdout.String() != invocation.Stdout {
						t.Errorf("%s %v: status=%d stdout=%q stderr=%q; want status=%d stdout=%q",
							filepath.Base(bin), invocation.Args, status, stdout.String(), stderr.String(), invocation.Status, invocation.Stdout)
					}
				}
			}

			if extraChecks != nil {
				extraChecks(t, backend, dir, binary, go122Binary)
			}
		})
	}
}

func TestGenerateIssue561ExplicitInferredArgs(t *testing.T) {
	runGeneratedRuntimeFixtureSuite(
		t,
		issue561ExplicitInferredArgsFixture,
		"templates/testdata/runtime/issue561_explicit_inferred_args.txtar",
		[]string{"root.go", "api.go", "api_health.go", "api_list.go", "api_badge.go"},
		func(t *testing.T, backend, dir, binary, go122Binary string) {
			for _, tc := range []struct {
				name       string
				args       []string
				env        string
				wantStdout string
				forbid     []string
				wantErr    string
			}{
				{
					name:       "FAIL_USER",
					args:       []string{"api", "list"},
					env:        "FAIL_USER=1",
					wantStdout: "auth:current-user:fail\n",
					forbid:     []string{"auth:require-admin", "action:list"},
					wantErr:    "user lookup failed",
				},
				{
					name:       "FAIL_ADMIN",
					args:       []string{"api", "list"},
					env:        "FAIL_ADMIN=1",
					wantStdout: "auth:current-user\nauth:require-admin:admin\n",
					forbid:     []string{"action:list"},
					wantErr:    "admin authorization failed",
				},
			} {
				command := exec.Command(binary, tc.args...)
				command.Dir = dir
				command.Env = append(os.Environ(), tc.env)
				var stdout, stderr bytes.Buffer
				command.Stdout, command.Stderr = &stdout, &stderr
				if err := command.Run(); err == nil {
					t.Errorf("%s: expected error, got nil", tc.name)
				}
				if stdout.String() != tc.wantStdout {
					t.Errorf("%s: stdout=%q want=%q", tc.name, stdout.String(), tc.wantStdout)
				}
				if !strings.Contains(stderr.String(), tc.wantErr) {
					t.Errorf("%s: stderr=%q want=%q", tc.name, stderr.String(), tc.wantErr)
				}
				for _, b := range tc.forbid {
					if strings.Contains(stdout.String(), b) {
						t.Errorf("%s: unexpected %q in stdout %q", tc.name, b, stdout.String())
					}
				}
			}

			// Verify embedded generated tests + -race pass.
			cmd := exec.Command("go", "test", "-race", "./cmd/app")
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("go test -race ./cmd/app failed: %v\n%s", err, out)
			}
		},
	)

	// Negative cycle and missing provider diagnostics for explicit inferred args.
	t.Run("negative_diagnostics", func(t *testing.T) {
		archive := txtar.Parse(issue561ExplicitInferredArgsFixture)
		input, _ := splitInputExpected(archive)
		for _, tc := range []struct {
			name   string
			appSrc string
			extra  map[string]string
			want   string
		}{
			{
				name: "explicit_inferred_cycle",
				extra: map[string]string{
					"cyc/cyc.go": "package cyc\ntype A struct{}\ntype B struct{}\nfunc MakeA(b *B) (*A, error) { return nil, nil }\nfunc MakeB(a *A) (*B, error) { return nil, nil }\n",
				},
				appSrc: `package app
import "example.com/explicitinferred/cyc"
// Root is a subcommand ` + "`app`" + `
// Requires: cyc.MakeA(b), cyc.MakeB(a)
func Root(a *cyc.A, b *cyc.B) error { return nil }
`,
				want: "cycle",
			},
			{
				name: "missing_inferred_provider_for_explicit_guard_arg",
				appSrc: `package app
import "example.com/explicitinferred/auth"
// Root is a subcommand ` + "`app`" + `
// Requires: auth.RequireAdmin(user)
func Root(user *auth.User) error { return nil }
`,
				want: "unbound dependency parameter",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				fsys := fstest.MapFS{
					"go.mod":       input["go.mod"],
					"auth/auth.go": input["auth/auth.go"],
					"app.go":       &fstest.MapFile{Data: []byte(tc.appSrc)},
				}
				for p, s := range tc.extra {
					fsys[p] = &fstest.MapFile{Data: []byte(s)}
				}
				writer := NewCollectingFileWriter()
				err := GenerateWithFS(fsys, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{CLIParser: "gnu"})
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("got err=%v, want %q", err, tc.want)
				}
			})
		}
	})
}

func TestGenerateIssue561LegacyCompat(t *testing.T) {
	runGeneratedRuntimeFixtureSuite(
		t,
		issue561LegacyCompatFixture,
		"templates/testdata/runtime/issue561_legacy_compat.txtar",
		[]string{"root.go", "run.go", "custom.go", "db.go", "db_report.go", "db_swap.go"},
		func(t *testing.T, backend, dir, binary, go122Binary string) {
			cmd := exec.Command("go", "test", "-race", "./cmd/app")
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("go test -race ./cmd/app failed: %v\n%s", err, out)
			}
		},
	)

	t.Run("negative_diagnostics", func(t *testing.T) {
		archive := txtar.Parse(issue561LegacyCompatFixture)
		input, _ := splitInputExpected(archive)
		for _, tc := range []struct {
			name   string
			appSrc string
			want   string
		}{
			{
				name: "legacy_unmatched_param_still_ambiguous",
				appSrc: `package app
import "example.com/legacycompat/db"
// Root is a subcommand ` + "`app`" + `
// Shared provider: primary = "example.com/legacycompat/db".PrimaryDB
// Shared provider: replica = "example.com/legacycompat/db".ReplicaDB
func Root(conn *db.Conn) error { return nil }
`,
				want: "ambiguous",
			},
			{
				name: "unqualified_requires_still_ambiguous",
				appSrc: `package app
import "example.com/legacycompat/db"
// Root is a subcommand ` + "`app`" + `
// Requires: db.PrimaryDB, db.ReplicaDB
func Root(primary, replica *db.Conn) error { return nil }
`,
				want: "ambiguous",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				fsys := fstest.MapFS{
					"go.mod":   input["go.mod"],
					"db/db.go": input["db/db.go"],
					"app.go":   &fstest.MapFile{Data: []byte(tc.appSrc)},
				}
				writer := NewCollectingFileWriter()
				err := GenerateWithFS(fsys, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", GenerateOptions{CLIParser: "gnu"})
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("got err=%v, want %q", err, tc.want)
				}
			})
		}
	})
}

func TestGenerateIssue561MixedCleanup(t *testing.T) {
	runGeneratedRuntimeFixtureSuite(
		t,
		issue561MixedCleanupFixture,
		"templates/testdata/runtime/issue561_mixed_cleanup.txtar",
		[]string{"root.go", "mix.go"},
		func(t *testing.T, backend, dir, binary, go122Binary string) {
			for _, tc := range []struct {
				name       string
				args       []string
				env        []string
				wantStdout string
				wantErr    string
			}{
				{
					name:       "root_fail_action_reverse_cleanup",
					args:       []string{"--fail-action"},
					wantStdout: "acquire:A-root\naction:before-B:root\nacquire:B\naction:fail:shared\nclose:B:shared\nclose:A-root:root\n",
					wantErr:    "action failed",
				},
				{
					name:       "mix_fail_action_reverse_cleanup",
					args:       []string{"mix", "--fail-action"},
					wantStdout: "acquire:A\naction:before-B:sub\nacquire:B\naction:fail:shared\nclose:B:shared\nclose:A:sub\n",
					wantErr:    "action failed",
				},
				{
					name:       "mix_fail_acquire_B_closes_A",
					args:       []string{"mix"},
					env:        []string{"FAIL_B=1"},
					wantStdout: "acquire:A\naction:before-B:sub\nacquire:B:fail\nclose:A:sub\n",
					wantErr:    "acquire B failed",
				},
				{
					name:       "mix_close_B_error_still_closes_A_and_propagates_B_err",
					args:       []string{"mix"},
					env:        []string{"FAIL_CLOSE_B=1", "FAIL_CLOSE_A=1"},
					wantStdout: "acquire:A\naction:before-B:sub\nacquire:B\naction:after-B:sub:shared\nclose:B:shared\nclose:A:sub\n",
					wantErr:    "close B failed",
				},
			} {
				command := exec.Command(binary, tc.args...)
				command.Dir = dir
				command.Env = append(os.Environ(), tc.env...)
				var stdout, stderr bytes.Buffer
				command.Stdout, command.Stderr = &stdout, &stderr
				if err := command.Run(); err == nil {
					t.Errorf("%s: expected error, got nil", tc.name)
				}
				if stdout.String() != tc.wantStdout {
					t.Errorf("%s: stdout = %q, want %q", tc.name, stdout.String(), tc.wantStdout)
				}
				if !strings.Contains(stderr.String(), tc.wantErr) {
					t.Errorf("%s: stderr = %q, want %q", tc.name, stderr.String(), tc.wantErr)
				}
			}

			// Verify repeated reuse/reset and borrowed caller WriteCloser stream rules under -race.
			testSrc := `package main

import (
	"bytes"
	"strings"
	"testing"
)

type trackWriteCloser struct {
	bytes.Buffer
	closed bool
}

func (w *trackWriteCloser) Close() error {
	w.closed = true
	return nil
}

func TestMixedCleanup_ReuseAndBorrowedStream(t *testing.T) {
	borrowed := &trackWriteCloser{}
	var errBuf bytes.Buffer
	root, err := NewRootWithOptions("app", "", "", "", RootOptions{
		IO: CommandIO{Stdout: borrowed, Stderr: &errBuf},
	})
	if err != nil {
		t.Fatalf("NewRootWithOptions: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := root.Execute([]string{"mix", "-o", "-"}); err != nil {
			t.Fatalf("run %d: %v", i+1, err)
		}
		if borrowed.closed {
			t.Fatalf("run %d closed borrowed caller io.WriteCloser", i+1)
		}
		if !strings.Contains(borrowed.String(), "action:after-B:sub:shared") {
			t.Fatalf("run %d borrowed stdout = %q", i+1, borrowed.String())
		}
		borrowed.Reset()
	}
}
`
			writeRuntimeFixture(t, filepath.Join(dir, "cmd", "app", "mixed_runtime_test.go"), testSrc)
			cmd := exec.Command("go", "test", "-race", "-v", "./cmd/app")
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("go test -race ./cmd/app failed: %v\n%s", err, out)
			}
		},
	)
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

//go:embed templates/testdata/runtime/issue553_defaults.txtar
var defaultsIssue553Fixture []byte

func TestGenerateIssue553ParameterDefaults(t *testing.T) {
	input, expected := splitInputExpected(txtar.Parse(defaultsIssue553Fixture))
	var invocations []struct {
		Args       []string
		Status     int
		Stdout     string
		StderrFile string
	}
	if err := json.Unmarshal(expected["invocations.json"].Data, &invocations); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []struct {
		name     string
		separate bool
	}{{"ordinary", false}, {"separated", true}} {
		t.Run(mode.name, func(t *testing.T) {
			generate := func() map[string][]byte {
				writer := NewCollectingFileWriter()
				opts := GenerateOptions{SeparateDispatch: mode.separate, SuppressGoGenerate: true}
				if err := GenerateWithFS(input, writer, ".", "", "commentv1", &parsers.ParseOptions{Recursive: true}, false, false, nil, false, false, "", "", "", opts); err != nil {
					t.Fatal(err)
				}
				return writer.Files
			}
			files := generate()
			if !reflect.DeepEqual(files, generate()) {
				t.Fatal("generation is nondeterministic")
			}
			dir := t.TempDir()
			for name, file := range input {
				writeRuntimeFixture(t, filepath.Join(dir, name), string(file.Data))
			}
			for name, data := range files {
				writeRuntimeFixture(t, filepath.Join(dir, name), string(data))
			}
			binary := buildGeneratedGo122Binary(t, dir, filepath.Join(dir, "defaults"), "./cmd/defaults")
			for _, inv := range invocations {
				cmd := exec.Command(binary, inv.Args...)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "COLUMNS=80")
				var stdout, stderr bytes.Buffer
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				status := 0
				if err := cmd.Run(); err != nil {
					exit, ok := err.(*exec.ExitError)
					if !ok {
						t.Fatal(err)
					}
					status = exit.ExitCode()
				}
				var wantStderr string
				if inv.StderrFile != "" {
					file, ok := expected[inv.StderrFile]
					if !ok {
						t.Fatalf("missing help snapshot %s", inv.StderrFile)
					}
					wantStderr = string(file.Data)
				}
				if status != inv.Status || stdout.String() != inv.Stdout || stderr.String() != wantStderr {
					t.Errorf("%v: status=%d stdout=%q stderr=%q; want status=%d stdout=%q stderr=%q", inv.Args, status, &stdout, &stderr, inv.Status, inv.Stdout, wantStderr)
				}
			}
		})
	}
}

//go:embed templates/testdata/runtime/issue595_strict_positionals.txtar
var strictPositionalsFixture []byte

func TestStrictPositionals(t *testing.T) {
	runGeneratedRuntimeFixtureSuite(t, strictPositionalsFixture,
		"templates/testdata/runtime/issue595_strict_positionals.txtar", nil,
		func(t *testing.T, backend, dir, binary, go122Binary string) {
			test := exec.Command("go", "test", "./cmd/app", "-run", "^TestStrictKind$")
			test.Dir = dir
			test.Env = append(os.Environ(), "GOTOOLCHAIN=local")
			if out, err := test.CombinedOutput(); err != nil {
				t.Fatalf("typed runtime: %v\n%s", err, out)
			}
			for _, bin := range []string{binary, go122Binary} {
				out, err := exec.Command(bin, "discard", "--help").CombinedOutput()
				if err != nil || strings.Contains(string(out), "_") || !strings.Contains(string(out), "Name") {
					t.Fatalf("blank variadic leaked into help: %v: %s", err, out)
				}
			}
		})
}
