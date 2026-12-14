package go_subcommand

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"go/format"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/arran4/go-subcommand/parsers"
	"golang.org/x/tools/txtar"
)

//go:embed testdata/generated_go_format.tsv
var generatedGoFormatBaseline string

const formatBaselineHeader = "# Scenario/artifact\tGo template\tBytes removed by gofmt\tRemoved lines\tInserted lines\tEdit SHA-256\tFirst edit\n"

func TestGeneratedGoRawFormatting(t *testing.T) {
	t.Setenv("SOURCE_DATE_EPOCH", "")
	goModule := &fstest.MapFile{Data: []byte("module example.com/formatcheck\n\ngo 1.22\n")}
	mixed, _ := splitInputExpected(txtar.Parse(mixedVariadicsFixture))
	structural, _ := splitInputExpected(txtar.Parse(structuralFixture))
	scenarios := []struct {
		name    string
		input   fstest.MapFS
		options GenerateOptions
	}{
		{"simple/gnu", fstest.MapFS{"go.mod": goModule, "app.go": {Data: []byte(outputInventorySource)}}, GenerateOptions{CLIParser: "gnu", SuppressGoGenerate: true}},
		{"nested/go-flag", fstest.MapFS{"go.mod": goModule, "app.go": {Data: []byte(issue513NestedActionAliasSource)}}, GenerateOptions{CLIParser: "go-flag", SuppressGoGenerate: true}},
		{"mixed/gnu", mixed, GenerateOptions{CLIParser: "gnu", SuppressGoGenerate: true}},
		{"mixed/plus-minus/split", mixed, GenerateOptions{CLIParser: "plus-minus", SeparateDispatch: true, SuppressGoGenerate: true}},
		{"structural/go-flag", structural, GenerateOptions{CLIParser: "go-flag", SeparateDispatch: true, SuppressGoGenerate: true}},
	}

	actual := make(map[string]string)
	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			writer := NewCollectingFileWriter()
			observed := make(map[string][]byte)
			observe := generatedGoObserver(func(template, artifact string, raw, formatted []byte) {
				artifact = filepath.ToSlash(artifact)
				observed[artifact] = formatted
				if bytes.Equal(raw, formatted) {
					return
				}
				edits, removed, inserted := formattingEdits(raw, formatted)
				digest := sha256.Sum256(edits)
				first, _, _ := strings.Cut(string(edits), "\n")
				actual[scenario.name+"/"+artifact] = fmt.Sprintf("%s\t%d\t%d\t%d\t%x\t%q", template, len(raw)-len(formatted), removed, inserted, digest, first)
			})
			err := GenerateWithFS(scenario.input, writer, ".", "", "commentv1",
				&parsers.ParseOptions{Recursive: true}, false, false, nil,
				false, false, "format-fixture", "", "", scenario.options, observe)
			if err != nil {
				t.Fatal(err)
			}
			var goFiles int
			for name, data := range writer.Files {
				if strings.HasSuffix(name, ".go") {
					goFiles++
					if !bytes.Equal(data, observed[filepath.ToSlash(name)]) {
						t.Errorf("%s was not observed in its final generated form", name)
					}
				}
			}
			if goFiles == 0 || goFiles != len(observed) {
				t.Fatalf("observed %d artifacts for %d generated Go files", len(observed), goFiles)
			}
		})
	}
	if t.Failed() {
		return
	}
	if os.Getenv("GOSUBC_UPDATE_FORMAT_BASELINE") == "1" {
		var out strings.Builder
		out.WriteString(formatBaselineHeader)
		for _, key := range slices.Sorted(maps.Keys(actual)) {
			fmt.Fprintf(&out, "%s\t%s\n", key, actual[key])
		}
		if err := os.WriteFile("testdata/generated_go_format.tsv", []byte(out.String()), 0644); err != nil {
			t.Fatal(err)
		}
		return
	}

	for _, row := range strings.Split(strings.TrimSpace(generatedGoFormatBaseline), "\n") {
		if strings.HasPrefix(row, "#") {
			continue
		}
		key, previous, ok := strings.Cut(row, "\t")
		if !ok {
			t.Fatalf("invalid raw Go baseline row %q", row)
		}
		if current := actual[key]; previous != current {
			t.Errorf("%s formatting changed\n  baseline: %s\n  current:  %s", key, previous, current)
		}
		delete(actual, key)
	}
	for _, key := range slices.Sorted(maps.Keys(actual)) {
		t.Errorf("new noncanonical raw Go in %s: %s", key, actual[key])
	}
	if t.Failed() {
		t.Log("Review raw formatting changes, then regenerate the baseline explicitly with GOSUBC_UPDATE_FORMAT_BASELINE=1 go test . -run '^TestGeneratedGoRawFormatting$'")
	}
}

// Compute a shortest line edit sequence so unchanged lines do not contribute
// to the fingerprint. Each edit remains in source order within its artifact.
func formattingEdits(raw, formatted []byte) (edits []byte, removed, inserted int) {
	before := bytes.Split(raw, []byte("\n"))
	after := bytes.Split(formatted, []byte("\n"))
	stride := len(after) + 1
	common := make([]int, (len(before)+1)*stride)
	for i := len(before) - 1; i >= 0; i-- {
		for j := len(after) - 1; j >= 0; j-- {
			cell := i*stride + j
			if bytes.Equal(before[i], after[j]) {
				common[cell] = common[cell+stride+1] + 1
			} else {
				common[cell] = max(common[cell+stride], common[cell+1])
			}
		}
	}
	for i, j := 0, 0; i < len(before) || j < len(after); {
		switch {
		case i < len(before) && j < len(after) && bytes.Equal(before[i], after[j]):
			i++
			j++
		case i < len(before) && (j == len(after) || common[(i+1)*stride+j] >= common[i*stride+j+1]):
			edits = append(edits, '-')
			edits = append(edits, before[i]...)
			edits = append(edits, '\n')
			removed++
			i++
		default:
			edits = append(edits, '+')
			edits = append(edits, after[j]...)
			edits = append(edits, '\n')
			inserted++
			j++
		}
	}
	return edits, removed, inserted
}

func TestGeneratedGoTXTARFormatting(t *testing.T) {
	count := 0
	err := fs.WalkDir(TemplatesFS, "templates/testdata", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".txtar") {
			return err
		}
		content, err := fs.ReadFile(TemplatesFS, path)
		if err != nil {
			return err
		}
		for _, file := range txtar.Parse(content).Files {
			isExpectedGo := strings.HasPrefix(file.Name, "expected/") && strings.HasSuffix(file.Name, ".go")
			if file.Name != "output.go" && !isExpectedGo {
				continue
			}
			count++
			formatted, err := format.Source(file.Data)
			if err != nil {
				t.Errorf("%s/%s: generated Go is invalid: %v", path, file.Name, err)
			} else if !bytes.Equal(formatted, file.Data) {
				edits, _, _ := formattingEdits(file.Data, formatted)
				t.Errorf("%s/%s: expected Go is not canonical:\n%s", path, file.Name, edits)
			}
		}
		return nil
	})
	if err != nil || count == 0 {
		t.Fatalf("checked %d TXTAR Go expectations: %v", count, err)
	}
	t.Logf("checked %d generated Go expectations", count)
}
