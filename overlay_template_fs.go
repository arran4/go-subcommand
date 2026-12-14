package go_subcommand

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing/fstest"

	"golang.org/x/tools/txtar"
)

type templateSource struct {
	value     string
	origin    string
	directory bool
}

type templateOrigin struct {
	layer    int
	location string
}

type templateResolver struct {
	fs      fs.FS
	origins map[string]templateOrigin
}

type templateOverlayOptions struct {
	readFS  fs.FS
	baseDir string
	log     io.Writer
	strict  bool
}

type generationTemplates struct {
	sources []templateSource
	options templateOverlayOptions
	inspect io.Writer
}

func (r templateResolver) writeOrigins(out io.Writer) error {
	names := make([]string, 0, len(r.origins))
	for name := range r.origins {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		origin := r.origins[name]
		if _, err := fmt.Fprintf(out, "%s\t%d\t%q\n", name, origin.layer, origin.location); err != nil {
			return fmt.Errorf("write template origins: %w", err)
		}
	}
	return nil
}

func templateSources(values []string, origin string) []templateSource {
	sources := make([]templateSource, 0, len(values))
	for _, value := range values {
		sources = append(sources, templateSource{value: value, origin: origin})
	}
	return sources
}

func resolveTemplateLayers(base fs.FS, sources []templateSource, options templateOverlayOptions) (templateResolver, error) {
	resolved := templateResolver{fs: base, origins: make(map[string]templateOrigin)}
	files, err := templateFiles(base)
	if err != nil {
		return resolved, fmt.Errorf("enumerate embedded templates: %w", err)
	}
	for _, name := range files {
		resolved.origins[name] = templateOrigin{location: "embedded"}
	}

	for index, source := range sources {
		layerNumber := index + 1
		layer, locations, err := options.readLayer(source)
		if err != nil {
			return resolved, fmt.Errorf("template layer %d (%s): %w", layerNumber, source.label(), err)
		}
		var paths []string
		for name := range locations {
			paths = append(paths, name)
		}
		slices.Sort(paths)
		for _, name := range paths {
			previous, exists := resolved.origins[name]
			location := locations[name]
			if source.origin != "" {
				location = fmt.Sprintf("%s (%s)", location, source.origin)
			}
			verb := "Added"
			switch {
			case previous.layer != 0:
				if options.strict {
					return resolved, fmt.Errorf("template %s from layer %d (%s) shadows layer %d (%s)", name, layerNumber, location, previous.layer, previous.location)
				}
				verb = "Shadowed"
				if options.log != nil {
					_, _ = fmt.Fprintf(options.log, "%s: %s (layer %d, %s, replaces layer %d, %s)\n", verb, name, layerNumber, location, previous.layer, previous.location)
				}
			case exists:
				verb = "Overwritten"
			}
			if options.log != nil && previous.layer == 0 {
				_, _ = fmt.Fprintf(options.log, "%s: %s (layer %d, %s)\n", verb, name, layerNumber, location)
			}
			resolved.origins[name] = templateOrigin{layer: layerNumber, location: location}
		}
		resolved.fs = &overlayFS{base: resolved.fs, overlay: layer, locations: locations}
	}
	return resolved, nil
}

func (s templateSource) label() string {
	if s.origin == "" {
		return s.value
	}
	return s.origin + " " + s.value
}

func (o templateOverlayOptions) sourcePath(name string) string {
	if o.readFS == nil && o.baseDir != "" && !filepath.IsAbs(name) {
		return filepath.Join(o.baseDir, name)
	}
	return name
}

func (o templateOverlayOptions) readFile(name string) ([]byte, error) {
	if o.readFS != nil {
		return fs.ReadFile(o.readFS, filepath.ToSlash(name))
	}
	return os.ReadFile(o.sourcePath(name))
}

func (o templateOverlayOptions) stat(name string) (fs.FileInfo, error) {
	if o.readFS != nil {
		return fs.Stat(o.readFS, filepath.ToSlash(name))
	}
	return os.Stat(o.sourcePath(name))
}

func (o templateOverlayOptions) readLayer(source templateSource) (fstest.MapFS, map[string]string, error) {
	layer := fstest.MapFS{}
	locations := make(map[string]string)
	add := func(name, from string, data []byte) error {
		logical, err := logicalTemplatePath(name)
		if err != nil {
			return fmt.Errorf("%s: %w", from, err)
		}
		if existing, ok := locations[logical]; ok {
			return fmt.Errorf("duplicate template %s in %s and %s", logical, existing, from)
		}
		layer[logical] = &fstest.MapFile{Data: data}
		locations[logical] = from
		return nil
	}

	if alias, file, ok := strings.Cut(source.value, "="); ok && !source.directory {
		name := templateAlias(alias)
		if _, err := logicalTemplatePath(name); err != nil {
			return nil, nil, err
		}
		content, err := o.readFile(file)
		if err != nil {
			return nil, nil, fmt.Errorf("read replacement file %s: %w", file, err)
		}
		return layer, locations, add(name, file, content)
	}

	info, err := o.stat(source.value)
	if err != nil {
		return nil, nil, fmt.Errorf("inspect source %s: %w", source.value, err)
	}
	if info.IsDir() {
		err := o.walkDirectory(source.value, add)
		return layer, locations, err
	}
	if source.directory {
		return nil, nil, fmt.Errorf("%s is not a template directory", source.value)
	}
	content, err := o.readFile(source.value)
	if err != nil {
		return nil, nil, fmt.Errorf("read template archive %s: %w", source.value, err)
	}
	archive := txtar.Parse(content)
	if len(archive.Files) == 0 {
		return nil, nil, fmt.Errorf("template archive %s has no entries", source.value)
	}
	for _, item := range archive.Files {
		location := source.value + ":" + item.Name
		if err := add(item.Name, location, item.Data); err != nil {
			return nil, nil, err
		}
	}
	for name := range locations {
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if from, exists := locations[parent]; exists {
				return nil, nil, fmt.Errorf("template %s from %s is also a directory for %s", parent, from, name)
			}
		}
	}
	return layer, locations, nil
}

func (o templateOverlayOptions) walkDirectory(dir string, add func(string, string, []byte) error) error {
	root := o.sourcePath(dir)
	read := os.ReadFile
	walk := filepath.WalkDir
	if o.readFS != nil {
		root = filepath.ToSlash(root)
		read = func(name string) ([]byte, error) { return fs.ReadFile(o.readFS, name) }
		walk = func(root string, visit fs.WalkDirFunc) error { return fs.WalkDir(o.readFS, root, visit) }
	} else {
		resolved, err := filepath.EvalSymlinks(root)
		if err != nil {
			return fmt.Errorf("resolve template directory %s: %w", dir, err)
		}
		root = resolved
	}
	return walk(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		if !strings.HasSuffix(relative, ".gotmpl") {
			return nil
		}
		content, err := read(name)
		if err != nil {
			return fmt.Errorf("read template %s: %w", name, err)
		}
		return add(filepath.ToSlash(relative), filepath.ToSlash(filepath.Join(dir, relative)), content)
	})
}

func logicalTemplatePath(name string) (string, error) {
	if !fs.ValidPath(name) || strings.ContainsAny(name, "\\:\x00\r\n\t") || !strings.HasSuffix(name, ".gotmpl") {
		return "", fmt.Errorf("invalid logical template path %q: expected a relative .gotmpl path", name)
	}
	name = "templates/" + strings.TrimPrefix(name, "templates/")
	if name == "templates/cmd/templates/man.gotmpl" {
		// The original man alias worked through template basename matching.
		return "templates/man/man.gotmpl", nil
	}
	return name, nil
}

func templateAlias(alias string) string {
	switch alias {
	case "usage":
		return "cmd/templates/usage.txt.gotmpl"
	case "man":
		return "man/man.gotmpl"
	case "cmd":
		return "cmd/cmd.go.gotmpl"
	case "root":
		return "cmd/root.go.gotmpl"
	case "templates":
		return "cmd/templates/templates.go.gotmpl"
	default:
		return alias
	}
}

func templateFiles(fsys fs.FS) ([]string, error) {
	var names []string
	err := fs.WalkDir(fsys, "templates", func(name string, entry fs.DirEntry, err error) error {
		if name == "templates" && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !entry.IsDir() && path.Ext(name) == ".gotmpl" {
			names = append(names, name)
		}
		return nil
	})
	return names, err
}

type overlayFS struct {
	base      fs.FS
	overlay   fs.FS
	locations map[string]string
}

func (o *overlayFS) Open(name string) (fs.File, error) {
	file, err := o.overlay.Open(name)
	if !errors.Is(err, fs.ErrNotExist) {
		return file, err
	}
	return o.base.Open(name)
}

func (o *overlayFS) ReadDir(name string) ([]fs.DirEntry, error) {
	top, err := fs.ReadDir(o.overlay, name)
	if errors.Is(err, fs.ErrNotExist) {
		return fs.ReadDir(o.base, name)
	}
	if err != nil {
		return nil, err
	}

	bottom, err := fs.ReadDir(o.base, name)
	if errors.Is(err, fs.ErrNotExist) {
		return top, nil
	}
	if err != nil {
		return nil, err
	}

	seen := make(map[string]bool, len(top))
	for _, entry := range top {
		seen[entry.Name()] = true
	}
	for _, entry := range bottom {
		if !seen[entry.Name()] {
			top = append(top, entry)
		}
	}
	sort.Slice(top, func(a, b int) bool { return top[a].Name() < top[b].Name() })
	return top, nil
}
