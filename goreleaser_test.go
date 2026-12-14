package go_subcommand

import (
	"bytes"
	_ "embed"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/txtar"
)

//go:embed templates/testdata/runtime/goreleaser_artifacts.txtar
var goreleaserArtifactsFixture []byte

func TestGoreleaserArtifacts(t *testing.T) {
	archive := txtar.Parse(goreleaserArtifactsFixture)
	writer := NewCollectingFileWriter()
	if err := GoreleaserWithWriter(writer, ".", true, true, true); err != nil {
		t.Fatal(err)
	}
	paths := []string{
		".github/workflows/generate_pr.yml",
		".github/workflows/generate_verification.yml",
		".github/workflows/release.yml",
		".goreleaser.yml",
	}
	if actual := slices.Sorted(maps.Keys(writer.Files)); !slices.Equal(actual, paths) {
		t.Fatalf("artifact paths = %v, want %v", actual, paths)
	}
	if *updateGolden {
		archive.Files = nil
		for _, path := range paths {
			archive.Files = append(archive.Files, txtar.File{Name: "expected/" + path, Data: writer.Files[path]})
		}
		if err := os.WriteFile("templates/testdata/runtime/goreleaser_artifacts.txtar", txtar.Format(archive), 0644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if len(archive.Files) != len(paths) {
		t.Fatalf("expected %d complete artifact templates, got %d", len(paths), len(archive.Files))
	}
	for i, file := range archive.Files {
		path := strings.TrimPrefix(file.Name, "expected/")
		if path != paths[i] || !bytes.Equal(writer.Files[path], file.Data) {
			t.Errorf("generated contents differ for %s", file.Name)
		}
	}
}
