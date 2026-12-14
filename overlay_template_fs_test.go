package go_subcommand

import (
	"bytes"
	_ "embed"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

//go:embed testdata/overlay_templates.txtar
var overlayTxtarData []byte

func TestBuildOverlayFS_Alias(t *testing.T) {
	inMemFS := fstest.MapFS{
		"my_usage.gotmpl": &fstest.MapFile{Data: []byte("CUSTOM USAGE ALIAS")},
	}

	overlay, err := resolveTemplateLayers(TemplatesFS, templateSources([]string{"usage=my_usage.gotmpl"}, ""), templateOverlayOptions{readFS: inMemFS})
	if err != nil {
		t.Fatalf("resolveTemplateLayers failed: %v", err)
	}

	data, err := fs.ReadFile(overlay.fs, "templates/cmd/templates/usage.txt.gotmpl")
	if err != nil {
		t.Fatalf("ReadFile from overlay failed: %v", err)
	}
	if string(data) != "CUSTOM USAGE ALIAS" {
		t.Errorf("expected customized usage, got %s", string(data))
	}
}

func TestBuildOverlayFS_Folder(t *testing.T) {
	inMemFS := fstest.MapFS{
		"custom_dir/cmd/templates/usage.txt.gotmpl": &fstest.MapFile{Data: []byte("FOLDER USAGE OVERLAY")},
	}

	overlay, err := resolveTemplateLayers(TemplatesFS, templateSources([]string{"custom_dir"}, ""), templateOverlayOptions{readFS: inMemFS})
	if err != nil {
		t.Fatalf("resolveTemplateLayers failed: %v", err)
	}

	data, err := fs.ReadFile(overlay.fs, "templates/cmd/templates/usage.txt.gotmpl")
	if err != nil {
		t.Fatalf("ReadFile from overlay failed: %v", err)
	}
	if string(data) != "FOLDER USAGE OVERLAY" {
		t.Errorf("expected customized usage, got %q", string(data))
	}
}

func TestBuildOverlayFS_Txtar(t *testing.T) {
	inMemFS := fstest.MapFS{
		"templates.txtar": &fstest.MapFile{Data: overlayTxtarData},
	}

	overlay, err := resolveTemplateLayers(TemplatesFS, templateSources([]string{"templates.txtar"}, ""), templateOverlayOptions{readFS: inMemFS})
	if err != nil {
		t.Fatalf("resolveTemplateLayers failed: %v", err)
	}

	data, err := fs.ReadFile(overlay.fs, "templates/cmd/templates/usage.txt.gotmpl")
	if err != nil {
		t.Fatalf("ReadFile from overlay failed: %v", err)
	}
	if want := "CUSTOM USAGE TEMPLATE OVERLAY: {{.FullUsageString}}\n"; string(data) != want {
		t.Errorf("expected %q, got %q", want, string(data))
	}

	data, err = fs.ReadFile(overlay.fs, "templates/man/man.gotmpl")
	if err != nil {
		t.Fatalf("ReadFile man template from overlay failed: %v", err)
	}
	if want := "CUSTOM MAN TEMPLATE OVERLAY\n"; string(data) != want {
		t.Errorf("expected %q, got %q", want, string(data))
	}
}

func TestBuildOverlayFS_Composition(t *testing.T) {
	baseFS := fstest.MapFS{
		"templates/common.gotmpl": &fstest.MapFile{
			Data: []byte(`{{define "common_a"}}base_a{{end}} {{define "common_b"}}base_b{{end}}`),
		},
	}

	readFS := fstest.MapFS{
		"replacement1.txtar": &fstest.MapFile{
			Data: []byte("-- common.gotmpl --\n{{define \"common_a\"}}first_a{{end}} {{define \"common_c\"}}first_c{{end}}\n"),
		},
		"replacement2.txtar": &fstest.MapFile{
			Data: []byte("-- common.gotmpl --\n{{define \"common_a\"}}second_a{{end}} {{define \"common_d\"}}second_d{{end}}\n"),
		},
	}

	overlay, err := resolveTemplateLayers(baseFS, templateSources([]string{"replacement1.txtar", "replacement2.txtar"}, ""), templateOverlayOptions{readFS: readFS})
	if err != nil {
		t.Fatalf("resolveTemplateLayers failed: %v", err)
	}

	tmpl, err := ParseTemplates(overlay.fs)
	if err != nil {
		t.Fatalf("ParseTemplates failed: %v", err)
	}

	tests := []struct {
		name     string
		template string
		want     string
	}{
		{"override_latest_wins", "common_a", "second_a"},
		{"base_preserved", "common_b", "base_b"},
		{"middle_preserved", "common_c", "first_c"},
		{"top_preserved", "common_d", "second_d"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := tmpl.ExecuteTemplate(&buf, tt.template, nil); err != nil {
				t.Fatalf("failed to execute template %q: %v", tt.template, err)
			}
			if got := buf.String(); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

type templateFaultFS struct {
	fs.FS
	openDenied    string
	readDirDenied string
}

func (fsys templateFaultFS) Open(name string) (fs.File, error) {
	if name == fsys.openDenied {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
	}
	return fsys.FS.Open(name)
}

func (fsys templateFaultFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if name == fsys.readDirDenied {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrPermission}
	}
	return fs.ReadDir(fsys.FS, name)
}

func TestTemplateOverlayErrors(t *testing.T) {
	input := fstest.MapFS{
		"first.gotmpl": {Data: []byte("first")},
		"one.txtar":    {Data: []byte("-- ../escaped.gotmpl --\ntraversal\n")},
		"two.txtar":    {Data: []byte("-- cmd/main.go.gotmpl --\nfirst\n-- templates/cmd/main.go.gotmpl --\nsecond\n")},
		"three.txtar":  {Data: []byte("-- C:/unsafe.gotmpl --\nabsolute\n")},
		"folder/helper.gotmpl": {
			Data: []byte("helper"),
		},
	}
	for _, tc := range []struct {
		name   string
		source templateSource
		want   string
	}{
		{"archive-traversal", templateSource{value: "one.txtar"}, "invalid logical template path"},
		{"duplicate-path", templateSource{value: "two.txtar"}, "duplicate template templates/cmd/main.go.gotmpl"},
		{"windows-absolute", templateSource{value: "three.txtar"}, "invalid logical template path"},
		{"unsafe-alias", templateSource{value: "../foo.gotmpl=first.gotmpl"}, "invalid logical template path"},
		{"directory-only", templateSource{value: "one.txtar", directory: true}, "is not a template directory"},
		{"missing", templateSource{value: "missing"}, "inspect source missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resolveTemplateLayers(TemplatesFS, []templateSource{tc.source}, templateOverlayOptions{readFS: input})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}

	for _, tc := range []struct {
		name   string
		source string
		fault  templateFaultFS
	}{
		{"aliased file", "usage=first.gotmpl", templateFaultFS{FS: input, openDenied: "first.gotmpl"}},
		{"directory enumeration", "folder", templateFaultFS{FS: input, readDirDenied: "folder"}},
		{"directory file", "folder", templateFaultFS{FS: input, openDenied: "folder/helper.gotmpl"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resolveTemplateLayers(TemplatesFS, templateSources([]string{tc.source}, ""), templateOverlayOptions{readFS: tc.fault})
			if !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("error = %v, want underlying permission error", err)
			}
		})
	}
}

func TestTemplateFSFallsBackOnlyOnMissingPaths(t *testing.T) {
	base := fstest.MapFS{"templates/base.gotmpl": {Data: []byte("base")}}
	top := fstest.MapFS{"templates/top.gotmpl": {Data: []byte("top")}}
	layer := &overlayFS{base: base, overlay: templateFaultFS{FS: top, openDenied: "templates/base.gotmpl"}}
	if _, err := fs.ReadFile(layer, "templates/base.gotmpl"); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("read error = %v, want permission error from overlay", err)
	}
	layer.overlay = top
	if data, err := fs.ReadFile(layer, "templates/base.gotmpl"); err != nil || string(data) != "base" {
		t.Fatalf("missing overlay: got %q, %v", data, err)
	}
	layer.overlay = templateFaultFS{FS: top, readDirDenied: "templates"}
	if _, err := fs.ReadDir(layer, "templates"); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("directory error = %v, want permission error from overlay", err)
	}
	layer.base, layer.overlay = templateFaultFS{FS: base, readDirDenied: "templates"}, top
	if _, err := fs.ReadDir(layer, "templates"); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("directory error = %v, want permission error from embedded layer", err)
	}
}
