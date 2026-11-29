package go_subcommand

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/arran4/go-subcommand/model"
)

// prepareDispatch assigns stable exported names from canonical paths, excluding
// the executable name. The root action is Root. Aliases retain their action's
// canonical path, including aliases that route to the root action.
func prepareDispatch(c *model.Command) error {
	seen := map[string]string{}
	assign := func(path, signature string, refs []model.TypeImportRef) (string, error) {
		parts := strings.Fields(path)
		name := "Root"
		if len(parts) > 1 {
			name = model.DispatchMethodName(strings.Join(parts[1:], " "))
		}
		if !token.IsIdentifier(name) || !ast.IsExported(name) {
			return "", fmt.Errorf("command %q: invalid dispatcher method %q", path, name)
		}
		if previous, ok := seen[name]; ok && previous != path {
			return "", fmt.Errorf("dispatcher method %s collides for commands %q and %q", name, previous, path)
		}
		seen[name] = path
		if signature == "" {
			return "", fmt.Errorf("command %q: parser does not supply the Go action signature required for separated generation", path)
		}
		expr, err := parser.ParseExpr(signature)
		if err != nil {
			return "", fmt.Errorf("command %q: invalid action signature: %w", path, err)
		}
		var inaccessible string
		ast.Inspect(expr, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && !ast.IsExported(sel.Sel.Name) {
				inaccessible = sel.Sel.Name
			}
			switch v := n.(type) {
			case *ast.StructType:
				for _, f := range v.Fields.List {
					for _, name := range f.Names {
						if !ast.IsExported(name.Name) {
							inaccessible = name.Name
						}
					}
				}
			case *ast.InterfaceType:
				for _, f := range v.Methods.List {
					for _, name := range f.Names {
						if !ast.IsExported(name.Name) {
							inaccessible = name.Name
						}
					}
				}
			}
			return true
		})
		for _, ref := range refs {
			if ref.PackageName == "main" {
				inaccessible = "type in package main"
			}
		}
		if inaccessible != "" {
			return "", fmt.Errorf("command %q: inaccessible dispatcher signature type %s; use exported types in an importable package", path, inaccessible)
		}
		return name, nil
	}
	var err error
	if c.FunctionName != "" {
		if c.CommandPackageName == "main" && c.ImportPath != c.PackagePath+"/cmd/"+c.MainCmdName {
			return fmt.Errorf("command %q: action in package main must be defined in the generated executable package; use an importable action package", c.MainCmdName)
		}
		if c.ActionSignatureError != "" {
			return fmt.Errorf("command %q: %s", c.MainCmdName, c.ActionSignatureError)
		}
		c.DispatchMethod, err = assign(c.ActionCanonicalPath, c.ActionSignature, c.ActionTypeImports)
		if err != nil {
			return err
		}
	}
	var walk func([]*model.SubCommand) error
	walk = func(children []*model.SubCommand) error {
		for _, sc := range children {
			if sc.SubCommandStructName == "ErrDispatcherMethodNotImplemented" {
				return fmt.Errorf("command %q: generated command type conflicts with ErrDispatcherMethodNotImplemented", sc.ProgName())
			}
			if sc.SubCommandFunctionName != "" {
				if sc.SubCommandPackageName == "main" && sc.ImportPath != c.PackagePath+"/cmd/"+c.MainCmdName {
					return fmt.Errorf("command %q: action in package main must be defined in the generated executable package; use an importable action package", sc.ProgName())
				}
				if sc.ActionSignatureError != "" {
					return fmt.Errorf("command %q: %s", sc.ProgName(), sc.ActionSignatureError)
				}
				sc.DispatchMethod, err = assign(sc.ActionCanonicalPath, sc.ActionSignature, sc.ActionTypeImports)
				if err != nil {
					return err
				}
			}
			if err := walk(sc.SubCommands); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(c.SubCommands)
}

func dispatchSignature(value any) string {
	var signature string
	var refs []model.TypeImportRef
	var imports fileImports
	switch v := value.(type) {
	case *model.Command:
		signature, refs, imports = v.ActionSignature, v.ActionTypeImports, commandImports(v, v.ImportPath)
	case *model.SubCommand:
		signature, refs, imports = v.ActionSignature, v.ActionTypeImports, subCommandImports(v, v.ImportPath)
	}
	return strings.TrimPrefix(rewriteTypeExprQualifiers(signature, refs, "", "", importIdentifiers(imports)), "func")
}

type forwardingAction struct {
	Method, Signature, Call string
	Returns                 bool
}
type forwardingAdapter struct {
	Imports fileImports
	Actions []forwardingAction
}

func dispatcherAdapter(c *model.Command) (*forwardingAdapter, error) {
	type action struct {
		method, signature, path, pkg, fn string
		refs                             []model.TypeImportRef
	}
	var actions []action
	if c.FunctionName != "" {
		actions = append(actions, action{c.DispatchMethod, c.ActionSignature, c.ImportPath, c.CommandPackageName, c.FunctionName, c.ActionTypeImports})
	}
	var walk func([]*model.SubCommand)
	walk = func(children []*model.SubCommand) {
		for _, sc := range children {
			if sc.SubCommandFunctionName != "" {
				actions = append(actions, action{sc.DispatchMethod, sc.ActionSignature, sc.ImportPath, sc.SubCommandPackageName, sc.SubCommandFunctionName, sc.ActionTypeImports})
			}
			walk(sc.SubCommands)
		}
	}
	walk(c.SubCommands)
	var imports []templateImport
	for _, a := range actions {
		if a.path != "" && a.pkg != "main" {
			imports = append(imports, templateImport{Path: a.path, Alias: a.pkg})
		}
		addTypeImportRefs(&imports, "", "", a.refs, "")
	}
	for i, imp := range imports {
		preferred := imp.Alias
		if preferred == "" {
			preferred = path.Base(imp.Path)
		}
		if preferred == "defaultDispatcher" {
			imports[i].Alias = "dispatcherActions"
		}
	}
	result := &forwardingAdapter{Imports: deduplicateAndSortImports(imports)}
	identifiers := importIdentifiers(result.Imports)
	seen := map[string]bool{}
	for _, a := range actions {
		if seen[a.method] {
			continue
		}
		seen[a.method] = true
		sig := rewriteTypeExprQualifiers(a.signature, a.refs, "", "", identifiers)
		expr, err := parser.ParseExpr(sig)
		if err != nil {
			return nil, err
		}
		ft, ok := expr.(*ast.FuncType)
		if !ok {
			return nil, fmt.Errorf("invalid action signature %q", sig)
		}
		var args []string
		usedNames := map[string]bool{}
		for _, identifier := range identifiers {
			usedNames[identifier] = true
		}
		if ft.Params != nil {
			for i, field := range ft.Params.List {
				name := uniqueImportIdentifier(fmt.Sprintf("arg%d", i), usedNames)
				usedNames[name] = true
				field.Names = []*ast.Ident{ast.NewIdent(name)}
				if _, ok := field.Type.(*ast.Ellipsis); ok {
					name += "..."
				}
				args = append(args, name)
			}
		}
		var buf bytes.Buffer
		if err := format.Node(&buf, token.NewFileSet(), ft); err != nil {
			return nil, err
		}
		call := a.fn
		if a.pkg != "main" && a.path != "" {
			call = identifiers[a.path] + "." + call
		}
		call += "(" + strings.Join(args, ", ") + ")"
		result.Actions = append(result.Actions, forwardingAction{a.method, strings.TrimPrefix(buf.String(), "func"), call, ft.Results != nil && len(ft.Results.List) > 0})
	}
	return result, nil
}

// planDispatcherLayoutMigration removes only generator-owned Go files when a
// command switches layout or dispatcher package. Handwritten files are retained;
// the existing --force policy still controls whether extra files are allowed.
func planDispatcherLayoutMigration(writer FileWriter, collector *CollectingFileWriter, dir string, separated bool) error {
	entries, err := writer.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	migrating := false
	if data, err := writer.ReadFile(filepath.Join(dir, "root.go")); err == nil && isOwnedGeneratedGo(data) && separated {
		migrating = true
	}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "templates" {
			continue
		}
		rootPath := filepath.Join(dir, entry.Name(), "root.go")
		if data, err := writer.ReadFile(rootPath); err == nil && isOwnedGeneratedGo(data) {
			if _, ok := collector.Files[rootPath]; !ok {
				migrating = true
			}
		}
	}
	if !migrating {
		return nil
	}
	var walk func(string) error
	walk = func(current string) error {
		entries, err := writer.ReadDir(current)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := filepath.Join(current, entry.Name())
			if entry.IsDir() {
				if entry.Name() != "templates" {
					if err := walk(name); err != nil {
						return err
					}
				}
				continue
			}
			if _, ok := collector.Files[name]; ok || !strings.HasSuffix(name, ".go") {
				continue
			}
			data, err := writer.ReadFile(name)
			if err != nil {
				return err
			}
			if isOwnedGeneratedGo(data) {
				collector.Deletes[name] = true
			}
		}
		return nil
	}
	if err := walk(dir); err != nil {
		return err
	}
	if len(collector.Deletes) > 0 {
		if _, ok := writer.(FileRemover); !ok {
			return fmt.Errorf("switching dispatcher layout requires a FileWriter implementing FileRemover")
		}
	}
	return nil
}

func dispatchActionName(value any) string {
	switch v := value.(type) {
	case *model.Command:
		return strings.ToLower(v.MainCmdName)
	case *model.SubCommand:
		return strings.ToLower(v.SubCommandName)
	}
	return "command"
}

// Dispatch-local names cannot hide imported parser/provider/type packages.
func dispatchLocalName(value any, preferred string) string {
	var imports fileImports
	switch v := value.(type) {
	case *model.Command:
		imports = commandImports(v, v.ImportPath)
	case *model.SubCommand:
		imports = subCommandImports(v, v.ImportPath)
	}
	used := map[string]bool{}
	for _, name := range importIdentifiers(imports) {
		used[name] = true
	}
	return uniqueImportIdentifier(preferred, used)
}

func isOwnedGeneratedGo(data []byte) bool {
	for _, prefix := range []string{
		"// Code generated by github.com/arran4/go-subcommand/cmd/gosubc",
		"// Generated by github.com/arran4/go-subcommand/cmd/gosubc",
	} {
		if !bytes.HasPrefix(data, []byte(prefix)) {
			continue
		}
		tail := data[len(prefix):]
		if len(tail) == 0 || strings.ContainsRune(". \t\r\n([", rune(tail[0])) {
			return true
		}
	}
	return false
}
