package go_subcommand

import (
	"bytes"
	_ "embed"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"golang.org/x/tools/txtar"
)

//go:embed templates/testdata/runtime/template_overlays.txtar
var templateOverlayFixture []byte

func TestTemplateCLI(t *testing.T) {
	if testing.Short() {
		t.Skip("requires a built gosubc executable")
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "gosubc")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	build := exec.Command("go", "build", "-o", binary, "./cmd/gosubc")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build gosubc: %v\n%s", err, output)
	}
	run := func(t *testing.T, pass bool, args ...string) (string, string) {
		t.Helper()
		cmd := exec.Command(binary, args...)
		cmd.Dir = dir
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); (err == nil) != pass {
			t.Fatalf("gosubc %v: %v\nstdout:\n%s\nstderr:\n%s", args, err, &stdout, &stderr)
		}
		return stdout.String(), stderr.String()
	}
	read := func(t *testing.T, name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	expected := make(map[string]string)
	var overlays txtar.Archive
	for _, file := range txtar.Parse(templateOverlayFixture).Files {
		if name, found := strings.CutPrefix(file.Name, "input/"); found {
			writeRuntimeFixture(t, filepath.Join(dir, filepath.FromSlash(name)), string(file.Data))
		} else if name, found := strings.CutPrefix(file.Name, "archive/"); found {
			overlays.Files = append(overlays.Files, txtar.File{Name: name, Data: file.Data})
		} else if name, found := strings.CutPrefix(file.Name, "expected/"); found {
			expected[name] = string(file.Data)
		}
	}
	writeRuntimeFixture(t, filepath.Join(dir, "sources.txtar"), string(txtar.Format(&overlays)))

	t.Run("discovery and extraction", func(t *testing.T) {
		list, stderr := run(t, true, "template", "list")
		names := strings.Split(strings.TrimSuffix(list, "\n"), "\n")
		builtIns, err := templateFiles(TemplatesFS)
		if err != nil {
			t.Fatal(err)
		}
		if stderr != "" || !slices.IsSorted(names) || !slices.Equal(names, builtIns) {
			t.Fatalf("invalid template list:\n%s\nstderr:\n%s", list, stderr)
		}
		layout, _ := run(t, true, "template", "layout")
		if !strings.Contains(layout, "Template Layout:") {
			t.Fatalf("legacy layout output: %s", layout)
		}
		run(t, true, "template", "extract", "--out-dir", "extracted")
		run(t, true, "template", "export", "--output", "exported")
		run(t, true, "template", "export", "--as-txtar", "--output", "exported.txtar")
		exported := txtar.Parse(read(t, "exported.txtar"))
		if len(exported.Files) != len(names) {
			t.Fatalf("archive has %d entries for %d template paths", len(exported.Files), len(names))
		}
		run(t, true, "generate", "--inspect-templates", "--replace-template", "exported.txtar")
		for _, logical := range names {
			name := strings.TrimPrefix(logical, "templates/")
			embedded, err := fs.ReadFile(TemplatesFS, logical)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(embedded, read(t, "extracted/"+name)) || !bytes.Equal(embedded, read(t, "exported/"+name)) {
				t.Fatalf("extracted and exported bytes differ from %s", logical)
			}
		}
		const destination = "extracted/cmd/main.go.gotmpl"
		writeRuntimeFixture(t, filepath.Join(dir, destination), "edited")
		_, failure := run(t, false, "template", "extract", "--out-dir", "extracted")
		if !strings.Contains(failure, "already exists") || string(read(t, destination)) != "edited" {
			t.Fatalf("extract did not preserve the edited template:\n%s", failure)
		}
		run(t, true, "template", "extract", "--out-dir", "extracted", "--force")
		if !bytes.Equal(read(t, destination), read(t, "exported/cmd/main.go.gotmpl")) {
			t.Fatal("forced extract did not restore the embedded template")
		}
	})

	t.Run("ordered generation and inspection", func(t *testing.T) {
		layers := []string{"--config", "template.mdc", "--template-dir", "dir", "--replace-template=custom/note.gotmpl=file.gotmpl", "--replace-template", "sources.txtar"}
		inspection, diagnostics := run(t, true, append([]string{"generate", "--inspect-templates", "--clean"}, layers...)...)
		if want := expected["diagnostics.txt"]; diagnostics != want {
			t.Fatalf("overlay diagnostics:\n%s\nwant:\n%s", diagnostics, want)
		}
		origins := strings.Split(strings.TrimSuffix(inspection, "\n"), "\n")
		if !slices.IsSorted(origins) || !slices.Contains(origins, "templates/custom/note.gotmpl\t5\t\"sources.txtar:custom/note.gotmpl (--replace-template)\"") {
			t.Fatalf("invalid inspected origins:\n%s", inspection)
		}
		if _, err := os.Stat(filepath.Join(dir, "cmd")); !os.IsNotExist(err) {
			t.Fatalf("inspection wrote a command tree or could not inspect it: %v", err)
		}
		_, strictError := run(t, false, append([]string{"gen", "--inspect-templates", "--strict-templates"}, layers...)...)
		if !strings.Contains(strictError, "shadows layer 2") {
			t.Fatalf("strict diagnostics did not reject a repeated logical path:\n%s", strictError)
		}
		_, err := run(t, false, "generate", "--inspect-templates", "--template-dir", "sources.txtar")
		if !strings.Contains(err, "is not a template directory") {
			t.Fatalf("directory spelling accepted an archive:\n%s", err)
		}

		args := []string{"generate", "--clean", "--timestamp=false", "--project-provenance=false"}
		if stdout, diagnostics := run(t, true, append(slices.Clone(args), layers...)...); stdout != "" || diagnostics != expected["diagnostics.txt"] {
			t.Fatalf("generation output mixed with diagnostics:\nstdout:\n%s\nstderr:\n%s", stdout, diagnostics)
		}
		cmd := exec.Command("go", "run", "./cmd/app", "hello")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOWORK=off")
		program, errRun := cmd.CombinedOutput()
		if errRun != nil || string(program) != expected["hello.stdout"] {
			t.Fatalf("generated application: %v\n%s", errRun, program)
		}
		snapshot := func() map[string]string {
			files := make(map[string]string)
			err := fs.WalkDir(os.DirFS(dir), "cmd", func(path string, entry fs.DirEntry, err error) error {
				if err == nil && !entry.IsDir() {
					files[path] = string(read(t, path))
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			return files
		}
		previous := snapshot()
		for _, invalid := range []struct{ file, want string }{
			{"broken.gotmpl", "broken.gotmpl"},
			{"invalid-go.gotmpl", "failed to format generated code"},
		} {
			_, stderr := run(t, false, append(slices.Clone(args), "--replace-template", "cmd/main.go.gotmpl="+invalid.file)...)
			if !strings.Contains(stderr, invalid.want) || !maps.Equal(previous, snapshot()) {
				t.Fatalf("invalid template changed existing output or hid its error:\n%s", stderr)
			}
		}
		reverse := []string{"--config", "template.mdc", "--replace-template", "sources.txtar", "--template-dir", "dir"}
		run(t, true, append(slices.Clone(args), reverse...)...)
		directoryMain := read(t, "cmd/app/main.go")
		if !bytes.Contains(directoryMain, []byte(`const note = "from directory"`)) {
			t.Fatal("the final directory did not take precedence over the preceding archive")
		}
		reverse[len(reverse)-2] = "--replace-template"
		run(t, true, append(slices.Clone(args), reverse...)...)
		if !bytes.Equal(directoryMain, read(t, "cmd/app/main.go")) {
			t.Fatal("the legacy directory spelling produced different output")
		}
		run(t, true, args...)
		if bytes.Contains(read(t, "cmd/app/main.go"), []byte("const note")) {
			t.Fatal("removing overlays did not restore the embedded main")
		}
	})
}

func TestCollectExportedTemplateFiles(t *testing.T) {
	files, err := collectExportedTemplateFiles(fstest.MapFS{
		"templates/cmd/main.go.gotmpl":   &fstest.MapFile{Data: []byte("main")},
		"templates/common/common.gotmpl": &fstest.MapFile{Data: []byte("common")},
		"templates/testdata/probe.txtar": &fstest.MapFile{Data: []byte("-- example.gotmpl --\nfixture\n")},
	})
	if err != nil {
		t.Fatalf("collect exported template files: %v", err)
	}
	if len(files) != 2 {
		t.Fatalf("collected %d template files, want 2", len(files))
	}
	if files[0].name != "cmd/main.go.gotmpl" || string(files[0].data) != "main" {
		t.Fatalf("first collected file = %#v, want cmd/main.go.gotmpl", files[0])
	}
	if files[1].name != "common/common.gotmpl" || string(files[1].data) != "common" {
		t.Fatalf("second collected file = %#v, want common/common.gotmpl", files[1])
	}
}

func TestExportDirPreflightsExistingFilesAndPreservesUnrelatedContent(t *testing.T) {
	output := filepath.Join(t.TempDir(), "templates")
	if err := os.MkdirAll(filepath.Join(output, "nested"), 0755); err != nil {
		t.Fatalf("create partial destination: %v", err)
	}
	writeTemplateExportTestFile(t, filepath.Join(output, "nested", "second.gotmpl"), "user second")
	writeTemplateExportTestFile(t, filepath.Join(output, "notes.txt"), "keep me")
	files := []exportedTemplateFile{
		{name: "first.gotmpl", data: []byte("first")},
		{name: "nested/second.gotmpl", data: []byte("second")},
	}

	if err := exportDir(output, files, false); err == nil {
		t.Fatal("exportDir unexpectedly overwrote an existing template")
	}
	if _, err := os.Stat(filepath.Join(output, "first.gotmpl")); !os.IsNotExist(err) {
		t.Fatalf("preflight wrote first.gotmpl before reporting the existing file: %v", err)
	}
	if got := readTemplateExportTestFile(t, filepath.Join(output, "nested", "second.gotmpl")); got != "user second" {
		t.Fatalf("existing template changed after rejected export: %q", got)
	}
	if got := readTemplateExportTestFile(t, filepath.Join(output, "notes.txt")); got != "keep me" {
		t.Fatalf("unrelated file changed after rejected export: %q", got)
	}

	if err := exportDir(output, files, true); err != nil {
		t.Fatalf("forced exportDir: %v", err)
	}
	if got := readTemplateExportTestFile(t, filepath.Join(output, "first.gotmpl")); got != "first" {
		t.Fatalf("first.gotmpl = %q, want first", got)
	}
	if got := readTemplateExportTestFile(t, filepath.Join(output, "nested", "second.gotmpl")); got != "second" {
		t.Fatalf("second.gotmpl = %q, want second", got)
	}
	if got := readTemplateExportTestFile(t, filepath.Join(output, "notes.txt")); got != "keep me" {
		t.Fatalf("forced export changed unrelated file: %q", got)
	}
}

func TestExportTxtarRefusesExistingFileUnlessForced(t *testing.T) {
	output := filepath.Join(t.TempDir(), "templates.txtar")
	writeTemplateExportTestFile(t, output, "user archive")
	files := []exportedTemplateFile{{name: "cmd/main.go.gotmpl", data: []byte("main")}}

	if err := exportTxtar(output, files, false); err == nil {
		t.Fatal("exportTxtar unexpectedly overwrote an existing archive")
	}
	if got := readTemplateExportTestFile(t, output); got != "user archive" {
		t.Fatalf("existing archive changed after rejected export: %q", got)
	}

	if err := exportTxtar(output, files, true); err != nil {
		t.Fatalf("forced exportTxtar: %v", err)
	}
	archive := txtar.Parse([]byte(readTemplateExportTestFile(t, output)))
	if len(archive.Files) != 1 || archive.Files[0].Name != "cmd/main.go.gotmpl" || string(archive.Files[0].Data) != "main\n" {
		t.Fatalf("forced archive = %#v, want one exported template", archive.Files)
	}
}

func TestTemplateExportRefusesSymlinkTargets(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs additional Windows privileges")
	}

	base := t.TempDir()
	outside := filepath.Join(base, "outside.gotmpl")
	writeTemplateExportTestFile(t, outside, "outside")
	output := filepath.Join(base, "templates")
	if err := os.MkdirAll(output, 0755); err != nil {
		t.Fatalf("create destination: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(output, "main.gotmpl")); err != nil {
		t.Fatalf("create target symlink: %v", err)
	}

	err := exportDir(output, []exportedTemplateFile{{name: "main.gotmpl", data: []byte("replacement")}}, true)
	if err == nil {
		t.Fatal("exportDir unexpectedly followed a template symlink")
	}
	if got := readTemplateExportTestFile(t, outside); got != "outside" {
		t.Fatalf("symlink export changed outside file: %q", got)
	}
}

func writeTemplateExportTestFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(content), 0644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func readTemplateExportTestFile(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(name)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(content)
}
