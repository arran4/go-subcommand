package commentv1

import (
	"bufio"
	"bytes"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"log"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/arran4/go-subcommand/model"
	"github.com/arran4/go-subcommand/parsers"
	"golang.org/x/mod/modfile"
)

type SubCommandTree struct {
	SubCommands map[string]*SubCommandTree
	*model.SubCommand
}

func (sct *SubCommandTree) Insert(importPath, packageName string, sequence []string, s *model.SubCommand) {
	if len(sequence) == 0 {
		s.ImportPath = importPath
		s.SubCommandPackageName = packageName
		sct.SubCommand = s
		return
	}
	subCommandName := sequence[0]
	subCommandTree, ok := sct.SubCommands[subCommandName]
	if !ok {
		subCommandTree = NewSubCommandTree(nil)
		sct.SubCommands[subCommandName] = subCommandTree
	}
	subCommandTree.Insert(importPath, packageName, sequence[1:], s)
}

func (sct *SubCommandTree) Find(sequence []string) *SubCommandTree {
	curr := sct
	for _, seg := range sequence {
		if curr == nil {
			return nil
		}
		curr = curr.SubCommands[seg]
	}
	return curr
}

type CommandTree struct {
	Metadata    *model.CommandMetadata
	ManSections []model.ManSection
	CommandName string
	*SubCommandTree
	FunctionName         string
	CommandPackageName   string
	DefinitionFile       string
	DocStart             token.Pos
	DocEnd               token.Pos
	Parameters           []*model.FunctionParameter
	DiscardTail          bool
	ReturnsError         bool
	ReturnCount          int
	ActionSignatureError string
	ActionSignature      string
	ActionTypeImports    []model.TypeImportRef
	Description          string
	ExtendedHelp         string
	Aliases              []string
	DefaultRoute         string
	NoCommand            model.NoCommandPolicy
	CLIParser            string
	ImportPath           string
	Initializers         []*model.InitializerConfig
	SharedProviders      []*model.SharedProviderConfig
	Requirements         []*model.RequirementConfig
}

type CommandsTree struct {
	Declarations       []parsers.CommandDeclaration
	DeclarationImports map[int][]*ast.ImportSpec
	Commands           map[string]*CommandTree
	PackagePath        string
	index              *moduleIndex
	deferMapValidation bool
}

func (cst *CommandsTree) Insert(importPath, packageName, cmdName string, subcommandSequence []string, s *model.SubCommand) {
	ct, ok := cst.Commands[cmdName]
	if !ok {
		ct = &CommandTree{
			CommandName:    cmdName,
			SubCommandTree: NewSubCommandTree(nil),
		}
		cst.Commands[cmdName] = ct
	}
	ct.Insert(importPath, packageName, subcommandSequence, s)
}

func NewSubCommandTree(subCommand *model.SubCommand) *SubCommandTree {
	return &SubCommandTree{
		SubCommands: map[string]*SubCommandTree{},
		SubCommand:  subCommand,
	}
}

func init() {
	parsers.Register("commentv1", &CommentParser{})
}

type CommentParser struct{}

// ParseGoFiles parses the Go files in the provided filesystem to build the command model.
// It expects a go.mod file at the root of the filesystem (or root directory).
func ParseGoFiles(fsys fs.FS, root string) (*model.DataModel, error) {
	return (&CommentParser{}).Parse(fsys, root, nil)
}

func (p *CommentParser) Parse(fsys fs.FS, root string, options *parsers.ParseOptions) (*model.DataModel, error) {
	fset := token.NewFileSet()

	// Read go.mod from FS
	goModBytes, err := fs.ReadFile(fsys, filepath.Join(root, "go.mod"))
	if err != nil {
		return nil, fmt.Errorf("go.mod not found in the root of the repository: %w", err)
	}

	modPath := modfile.ModulePath(goModBytes)

	buildContext := sourceBuildContext(fsys, options)

	rootCommands := &CommandsTree{
		Commands:           map[string]*CommandTree{},
		PackagePath:        modPath,
		DeclarationImports: map[int][]*ast.ImportSpec{},
		index:              newModuleIndex(fsys, root, modPath, buildContext, fset),
		deferMapValidation: true,
	}

	searchPaths := []string{root}
	recursive := true
	if options != nil {
		if len(options.SearchPaths) > 0 {
			searchPaths = options.SearchPaths
		}
		recursive = options.Recursive
	}

	for _, startDir := range searchPaths {
		if startDir == "" {
			startDir = "."
		}
		// Walk the FS
		err = fs.WalkDir(fsys, startDir, func(pathStr string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "examples" || d.Name() == "testdata" || d.Name() == ".git" {
					return fs.SkipDir
				}
				// Skip directories that are submodules (have go.mod, unless it's the root)
				if pathStr != root {
					if _, err := fs.Stat(fsys, filepath.Join(pathStr, "go.mod")); err == nil {
						return fs.SkipDir
					}
				}
				if !recursive && pathStr != startDir {
					return fs.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(pathStr, ".go") {
				return nil
			}
			if strings.HasSuffix(pathStr, "_test.go") {
				return nil
			}
			matches, err := buildContext.MatchFile(filepath.Dir(pathStr), filepath.Base(pathStr))
			if err != nil {
				return fmt.Errorf("evaluate build constraints for %s: %w", pathStr, err)
			}
			if !matches {
				return nil
			}

			// Calculate import path
			rel, err := filepath.Rel(root, pathStr)
			if err != nil {
				rel = pathStr // Fallback
			}
			dir := filepath.Dir(rel)
			if dir == "." {
				dir = ""
			}
			importPath := path.Join(modPath, dir)

			f, err := fsys.Open(pathStr)
			if err != nil {
				return err
			}
			defer func() {
				_ = f.Close()
			}()

			if err := ParseGoFile(fset, pathStr, importPath, f, rootCommands); err != nil {
				return err
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	d := &model.DataModel{
		FileSet:     fset,
		PackageName: "main",
	}
	if options != nil {
		rootCommands.Declarations = append(rootCommands.Declarations, options.CommandDeclarations...)
	}
	if err := applyDeclarations(rootCommands); err != nil {
		return nil, err
	}

	var commands []*model.Command
	var cmdNames []string
	for cmdName := range rootCommands.Commands {
		cmdNames = append(cmdNames, cmdName)
	}
	sort.Strings(cmdNames)
	for _, cmdName := range cmdNames {
		cmdTree := rootCommands.Commands[cmdName]

		// 1. If root command has aliases that specify subcommand paths (e.g. "tools docs simple"),
		// insert them into the subcommand tree so the nested path resolves to the root action:
		for _, alias := range cmdTree.Aliases {
			segments := strings.Fields(alias)
			if len(segments) > 0 && cmdTree.FunctionName != "" {
				existingNode := cmdTree.Find(segments)
				if existingNode != nil && existingNode.SubCommand != nil && existingNode.Metadata != nil {
					return nil, fmt.Errorf("%s:%d: command metadata %q addresses a root action alias rather than a canonical command", existingNode.Metadata.Filename, existingNode.Metadata.Line, existingNode.Metadata.Path)
				}
				if existingNode != nil && existingNode.SubCommand != nil && existingNode.SubCommandFunctionName != "" && existingNode.SubCommandFunctionName != cmdTree.FunctionName {
					// Conflicting subcommand already exists! Do not overwrite,
					// allow model.Validate() to report the collision.
					continue
				}
				leafName := segments[len(segments)-1]
				clonedParams := make([]*model.FunctionParameter, len(cmdTree.Parameters))
				for i, p := range cmdTree.Parameters {
					cp := *p
					if cp.HasConstructor() {
						cp.Inherited = true
					}
					clonedParams[i] = &cp
				}
				subCmd := &model.SubCommand{
					SubCommandFunctionName: cmdTree.FunctionName,
					SubCommandDescription:  cmdTree.Description,
					SubCommandExtendedHelp: cmdTree.ExtendedHelp,
					CLIParser:              cmdTree.CLIParser,
					SubCommandName:         leafName,
					DefinitionFile:         cmdTree.DefinitionFile,
					DocStart:               cmdTree.DocStart,
					DocEnd:                 cmdTree.DocEnd,
					Parameters:             clonedParams,
					DiscardTail:            cmdTree.DiscardTail,
					ReturnsError:           cmdTree.ReturnsError,
					ReturnCount:            cmdTree.ReturnCount,
					ActionSignature:        cmdTree.ActionSignature,
					ActionSignatureError:   cmdTree.ActionSignatureError,
					ActionTypeImports:      cmdTree.ActionTypeImports,
					ActionCanonicalPath:    cmdName,
				}
				cmdTree.Insert(cmdTree.ImportPath, cmdTree.CommandPackageName, segments, subCmd)
			}
		}

		// 2. If cmdTree has no DefaultRoute, check if any subcommand is marked IsDefault or has DefaultRoute:
		if cmdTree.DefaultRoute == "" {
			var findDefault func(sct *SubCommandTree, seq []string) string
			findDefault = func(sct *SubCommandTree, seq []string) string {
				if sct.SubCommand != nil && (sct.IsDefault || sct.DefaultRoute != "") {
					if sct.DefaultRoute != "" {
						return sct.DefaultRoute
					}
					return strings.Join(seq, " ")
				}
				var names []string
				for n := range sct.SubCommands {
					names = append(names, n)
				}
				sort.Strings(names)
				for _, n := range names {
					if res := findDefault(sct.SubCommands[n], append(seq, n)); res != "" {
						return res
					}
				}
				return ""
			}
			cmdTree.DefaultRoute = findDefault(cmdTree.SubCommandTree, nil)
		}

		cmd := &model.Command{
			Metadata:             cmdTree.Metadata,
			ManSections:          cmdTree.ManSections,
			Initializers:         cmdTree.Initializers,
			SharedProviders:      cmdTree.SharedProviders,
			Requirements:         cmdTree.Requirements,
			DataModel:            d,
			MainCmdName:          cmdName,
			PackagePath:          rootCommands.PackagePath,
			ImportPath:           cmdTree.ImportPath,
			FunctionName:         cmdTree.FunctionName,
			CommandPackageName:   cmdTree.CommandPackageName,
			DefinitionFile:       cmdTree.DefinitionFile,
			DocStart:             cmdTree.DocStart,
			DocEnd:               cmdTree.DocEnd,
			Parameters:           cmdTree.Parameters,
			DiscardTail:          cmdTree.DiscardTail,
			ReturnsError:         cmdTree.ReturnsError,
			ReturnCount:          cmdTree.ReturnCount,
			ActionSignature:      cmdTree.ActionSignature,
			ActionSignatureError: cmdTree.ActionSignatureError,
			ActionTypeImports:    cmdTree.ActionTypeImports,
			ActionCanonicalPath:  cmdName,
			Description:          cmdTree.Description,
			ExtendedHelp:         cmdTree.ExtendedHelp,
			Aliases:              cmdTree.Aliases,
			DefaultRoute:         cmdTree.DefaultRoute,
			NoCommand:            cmdTree.NoCommand,
			CLIParser:            cmdTree.CLIParser,
		}

		allocator := parsers.NewNameAllocator()
		for _, p := range cmd.Parameters {
			allocator.Reserve(p.Name)
		}
		subCommands := collectSubCommands(cmd, "", cmdTree.SubCommandTree, nil, allocator)
		cmd.SubCommands = subCommands
		commands = append(commands, cmd)

		cmd.ResolveInheritance()
		if err := resolveMixedInheritance(cmd); err != nil {
			return nil, err
		}
		if err := enrichMixedLocalProviders(rootCommands.index, cmd); err != nil {
			return nil, err
		}
		if err := cmd.ResolveSharedProviders(); err != nil {
			return nil, err
		}
	}
	d.Commands = commands
	return d, nil
}

// sourceBuildContext adapts go/build's established constraint evaluator to an
// fs.FS. This keeps in-memory parser tests hermetic while applying the same
// GOOS, GOARCH, filename suffix, //go:build, and legacy // +build semantics
// that Go source selection uses.
func sourceBuildContext(fsys fs.FS, options *parsers.ParseOptions) build.Context {
	context := build.Default
	if options != nil {
		if options.GOOS != "" {
			context.GOOS = options.GOOS
		}
		if options.GOARCH != "" {
			context.GOARCH = options.GOARCH
		}
		if len(options.BuildTags) > 0 {
			context.BuildTags = append([]string(nil), options.BuildTags...)
		}
	}
	context.OpenFile = func(name string) (io.ReadCloser, error) {
		clean := filepath.ToSlash(filepath.Clean(name))
		if clean == "." {
			return nil, fs.ErrNotExist
		}
		return fsys.Open(clean)
	}
	return context
}

func collectSubCommands(cmd *model.Command, name string, sct *SubCommandTree, parent *model.SubCommand, allocator *parsers.NameAllocator) []*model.SubCommand {
	var subCommands []*model.SubCommand
	var subCommandNames []string
	for name := range sct.SubCommands {
		subCommandNames = append(subCommandNames, name)
	}
	sort.Strings(subCommandNames)
	if sct.SubCommand != nil {
		sct.Command = cmd
		sct.Parent = parent
		// Allocate unique struct name
		allocateName := sct.SubCommandName
		if parent != nil {
			allocateName = parent.SubCommandStructName + " " + allocateName
		}
		sct.SubCommandStructName = allocator.Allocate(allocateName)
		sct.ConstructorMethodName = allocator.Allocate("New" + sct.SubCommandStructName)

		subCommands = append(subCommands, sct.SubCommand)
		for _, name := range subCommandNames {
			subTree := sct.SubCommands[name]
			sct.SubCommand.SubCommands = append(sct.SubCommand.SubCommands, collectSubCommands(cmd, name, subTree, sct.SubCommand, allocator)...)
		}
	} else {
		if name == "" {
			for _, name := range subCommandNames {
				subTree := sct.SubCommands[name]
				subCommands = append(subCommands, collectSubCommands(cmd, name, subTree, parent, allocator)...)
			}
		} else {
			// Missing intermediate node -> Synthetic command
			allocateName := name
			if parent != nil {
				allocateName = parent.SubCommandStructName + " " + allocateName
			}
			allocatedStructName := allocator.Allocate(allocateName)
			syntheticCmd := &model.SubCommand{
				Command:                cmd,
				Parent:                 parent,
				SubCommandName:         name,
				SubCommandStructName:   allocatedStructName,
				ConstructorMethodName:  allocator.Allocate("New" + allocatedStructName),
				SubCommandFunctionName: "", // Empty to indicate synthetic
			}
			subCommands = append(subCommands, syntheticCmd)
			for _, childName := range subCommandNames {
				subTree := sct.SubCommands[childName]
				syntheticCmd.SubCommands = append(syntheticCmd.SubCommands, collectSubCommands(cmd, childName, subTree, syntheticCmd, allocator)...)
			}
		}
	}
	return subCommands
}

// The Go parser does not normally attach comments to parameter fields. Use the
// field boundaries and physical source lines for those comments.
func parameterComments(file *token.File, src []byte, comments []*ast.CommentGroup, params *ast.FieldList, index int) (inline, preceding ParsedParam) {
	field := params.List[index]
	line := func(pos token.Pos) int { return file.PositionFor(pos, false).Line }
	firstLine, lastLine := line(field.Pos()), line(field.End())
	lower, upper := params.Opening+1, params.Closing
	if index > 0 {
		lower = params.List[index-1].End()
	}
	if index+1 < len(params.List) {
		upper = params.List[index+1].Pos()
	}

	inlineText, precedingText := field.Comment.Text(), field.Doc.Text()
	for _, comment := range comments {
		if comment.Pos() < lower {
			continue
		}
		if comment.End() > upper {
			break
		}
		startLine := line(comment.Pos())
		if comment.Pos() >= field.Pos() {
			if inlineText == "" && (startLine == firstLine || startLine == lastLine) {
				inlineText = comment.Text()
			}
			continue
		}
		// A comment before this field can still trail the previous field,
		// including a block comment followed by another field on the same line.
		if index > 0 && startLine == line(lower) {
			continue
		}
		if startLine == firstLine && inlineText == "" {
			inlineText = comment.Text()
		}
		if precedingText == "" && line(comment.End()) == firstLine-1 {
			prefix := src[file.Offset(file.LineStart(startLine)):file.Offset(comment.Pos())]
			if len(bytes.TrimSpace(prefix)) == 0 {
				precedingText = comment.Text()
			}
		}
	}
	return parseParamDetails(inlineText), parseParamDetails(precedingText)
}

func ParseGoFile(fset *token.FileSet, filename, importPath string, file io.Reader, cmdTree *CommandsTree) error {
	src, err := io.ReadAll(file)
	if err != nil {
		return err
	}
	f, err := parser.ParseFile(fset, filename, src, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		return err
	}
	if err := collectGoMetadata(fset, f, importPath, cmdTree); err != nil {
		return err
	}

	pkgFuncs := make(map[string]*ast.FuncDecl)
	for _, decl := range f.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil {
			pkgFuncs[fn.Name.Name] = fn
		}
	}
	for _, s := range f.Decls {
		switch s := s.(type) {
		case *ast.FuncDecl:
			if s.Recv != nil {
				continue
			}
			cmdName, subCommandSequence, description, extendedHelp, aliases, parsedParams, ok := ParseSubCommandComments(s.Doc.Text())
			cliParser := parseCliParserDirective(s.Doc.Text())
			defaultRoute, isDefault := parseDefaultDirective(s.Doc.Text())
			if !ok {
				continue
			}
			for index, line := range strings.Split(s.Doc.Text(), "\n") {
				key, _, colon := strings.Cut(line, ":")
				if colon && strings.EqualFold(strings.TrimSpace(key), "No command") {
					position := fset.Position(s.Doc.Pos())
					return fmt.Errorf("%s:%d: No command policy belongs in functionless root metadata and conflicts with an executable action", filename, position.Line+index)
				}
				switch strings.ToLower(strings.TrimSpace(key)) {
				case "version formatter", "error formatter", "exit status", "validate flags":
					if colon {
						position := fset.Position(s.Doc.Pos())
						return fmt.Errorf("%s:%d: %s belongs in functionless root metadata", filename, position.Line+index, strings.TrimSpace(key))
					}
				}

			}

			if cmdName == "" && len(subCommandSequence) == 0 {
				cmdName = parsers.ToKebabCase(s.Name.Name)
			}

			if len(subCommandSequence) > 0 && description == "" {
				fullCmdName := cmdName + " " + strings.Join(subCommandSequence, " ")
				log.Printf("Warning: Subcommand '%s' (function %s) is missing a short description.", fullCmdName, s.Name.Name)
			}

			currentCmdName := cmdName
			if len(subCommandSequence) > 0 {
				currentCmdName = subCommandSequence[len(subCommandSequence)-1]
			}

			var params []*model.FunctionParameter
			discardTail := false
			usedFlagParams := make(map[string]bool)
			allFuncParamNames := make(map[string]bool)
			if s.Type.Params != nil {
				for _, p := range s.Type.Params.List {
					for _, name := range p.Names {
						allFuncParamNames[name.Name] = true
					}
				}
				for i, p := range s.Type.Params.List {
					inline, preceding := parameterComments(fset.File(p.Pos()), src, f.Comments, s.Type.Params, i)
					for _, name := range p.Names {
						typeName := ""
						isVarArg := false
						expr := p.Type
						if ellipsis, ok := expr.(*ast.Ellipsis); ok {
							isVarArg = true
							expr = ellipsis.Elt
						}
						// A blank variadic is deliberately ignored by the Go action, so
						// it needs neither generated storage nor a CLI declaration.
						if isVarArg && name.Name == "_" {
							discardTail = true
							continue
						}

						var err error
						typeName, err = formatType(expr)
						if err != nil {
							return fmt.Errorf("error processing parameter %s in function %s: %w", name.Name, s.Name.Name, err)
						}

						typeImportPath := ""
						typePackageName := ""
						typeAlias := ""
						typeActualName := ""

						// Try to extract selector parts
						extractSelector := expr
						for {
							if star, ok := extractSelector.(*ast.StarExpr); ok {
								extractSelector = star.X
							} else if arr, ok := extractSelector.(*ast.ArrayType); ok {
								extractSelector = arr.Elt
							} else {
								break
							}
						}

						if sel, ok := extractSelector.(*ast.SelectorExpr); ok {
							typeActualName = sel.Sel.Name
							if ident, ok := sel.X.(*ast.Ident); ok {
								typeAlias = ident.Name
							}
						} else if ident, ok := extractSelector.(*ast.Ident); ok {
							typeActualName = ident.Name
							if !isBuiltinGoType(ident.Name) && importPath != "" && f != nil && f.Name != nil {
								typeImportPath = importPath
								typePackageName = f.Name.Name
							}
						}

						// Resolve alias against file imports
						if typeAlias != "" {
							for _, imp := range f.Imports {
								impPath := strings.Trim(imp.Path.Value, `"`)
								if imp.Name != nil && imp.Name.Name == typeAlias {
									typeImportPath = impPath
									typePackageName = path.Base(impPath)
									break
								}
								if imp.Name == nil && path.Base(impPath) == typeAlias {
									typeImportPath = impPath
									typePackageName = typeAlias
									break
								}
							}
						}

						idx := cmdTree.index
						if idx == nil {
							idx = &moduleIndex{fset: fset}
						}
						rt := idx.resolveTypeExprWithOptions(expr, importPath, f.Name.Name, f.Imports, true)
						if typeImportPath == "" && rt.PrimaryImportPath != "" {
							typeImportPath = rt.PrimaryImportPath
							typePackageName = rt.PrimaryPackageName
							if typeActualName == "" {
								typeActualName = rt.PrimaryTypeName
							}
						}
						if (rt.IsCallable || strings.Contains(typeName, "map[")) && rt.GeneratedType != "" {
							typeName = rt.GeneratedType
						}

						fp := &model.FunctionParameter{
							Name:                  name.Name,
							Type:                  typeName,
							IsVarArg:              isVarArg,
							MixedTail:             isVarArg && rt.CanonicalKey == "interface{}" && (typeName == "any" || typeName == "interface{}"),
							DeclaredIn:            currentCmdName,
							TypeImportPath:        typeImportPath,
							TypePackageName:       typePackageName,
							TypeName:              typeActualName,
							CanonicalTypeKey:      rt.CanonicalKey,
							TypeImports:           rt.TypeImports,
							CallableReturnTypeKey: rt.CallableReturnTypeKey,
							CallableReturnsError:  rt.CallableReturnsError,
							IsCallableInfallible:  rt.IsCallable && !rt.CallableReturnsError,
						}
						// Extract details from different sources with priority
						// Priority:
						// 1. Flags: block in main documentation (Top)
						// 2. Inline comment (same line) (2nd)
						// 3. Preceding comment (line before) (3rd)

						var candidates []ParsedParam

						// 1. Flags block. Prefer an exact parameter-name match. When the
						// comment intentionally uses a different name (for example
						// `dir` for a child argument named `d`), pair unmatched entries
						// with parameters in their documented declaration order.
						flagBlockName := name.Name
						parsed, ok := parsedParams[flagBlockName]
						if !ok {
							var names []string
							for candidateName := range parsedParams {
								if !usedFlagParams[candidateName] && !allFuncParamNames[candidateName] && parsedParams[candidateName].AsType == "" {
									names = append(names, candidateName)
								}
							}
							sort.SliceStable(names, func(i, j int) bool {
								left, right := parsedParams[names[i]], parsedParams[names[j]]
								if left.Order == right.Order {
									return names[i] < names[j]
								}
								return left.Order < right.Order
							})
							if len(names) > 0 {
								flagBlockName = names[0]
								parsed, ok = parsedParams[flagBlockName]
							}
						}
						if ok {
							usedFlagParams[flagBlockName] = true
							candidates = append(candidates, parsed)
						} else {
							candidates = append(candidates, ParsedParam{})
						}

						candidates = append(candidates, inline, preceding)

						// Merge Logic Priority:
						// 1. Flags: block (Top)
						// 2. Inline comment (2nd)
						// 3. Preceding comment (3rd)
						// Fields are filled from lowest priority up, overwriting if present.

						inherited := false
						generatorQuoted := false

						// Start with Preceding (3rd)
						if len(candidates) > 2 {
							c := candidates[2]
							if len(c.Flags) > 0 {
								fp.FlagAliases = c.Flags
							}
							if c.HasDefaultValue {
								fp.Default = c.Default
								fp.HasDefaultValue = true
							}
							if c.Description != "" {
								fp.Description = c.Description
							}
							if c.IsPositional {
								fp.IsPositional = true
								fp.PositionalArgIndex = c.PositionalArgIndex
							}
							if c.IsVarArg {
								fp.IsVarArg = true
								fp.VarArgMin = c.VarArgMin
								fp.VarArgMax = c.VarArgMax
							}
							if c.Inherited {
								inherited = true
							}
							if c.Required {
								fp.Required = true
							}
							if c.Optional {
								fp.Optional = true
							}
							if len(c.ShortFlags) > 0 {
								fp.ShortAliases = c.ShortFlags
							}
							if len(c.LongFlags) > 0 {
								fp.LongAliases = c.LongFlags
							}
							if c.PlusBare.Mode != "" || c.PlusBare.Func != nil {
								fp.PlusBare = c.PlusBare
							}
							if c.PlusValue.Mode != "" || c.PlusValue.Func != nil {
								fp.PlusValue = c.PlusValue
							}
							if c.LegacyBoolValues {
								fp.LegacyBoolValues = true
							}
							if c.OptionalValue {
								fp.OptionalValue = true
							}
							if c.UnmatchedArgv {
								fp.IsUnmatchedArgv = true
							}
							if c.Generator.Type != "" {
								fp.Generator = c.Generator
								generatorQuoted = c.GeneratorQuoted
							}
							if c.Parser.Type != "" {
								fp.Parser = c.Parser
							}
						}

						// Merge Inline (2nd)
						if len(candidates) > 1 {
							c := candidates[1]
							if len(c.Flags) > 0 {
								fp.FlagAliases = c.Flags
							}
							if c.HasDefaultValue {
								fp.Default = c.Default
								fp.HasDefaultValue = true
							}
							if c.Description != "" {
								fp.Description = c.Description
							}
							if c.IsPositional {
								fp.IsPositional = true
								fp.PositionalArgIndex = c.PositionalArgIndex
							}
							if c.IsVarArg {
								fp.IsVarArg = true
								fp.VarArgMin = c.VarArgMin
								fp.VarArgMax = c.VarArgMax
							}
							if c.Inherited {
								inherited = true
							}
							if c.Required {
								fp.Required = true
							}
							if c.Optional {
								fp.Optional = true
							}
							if len(c.ShortFlags) > 0 {
								fp.ShortAliases = c.ShortFlags
							}
							if len(c.LongFlags) > 0 {
								fp.LongAliases = c.LongFlags
							}
							if c.PlusBare.Mode != "" || c.PlusBare.Func != nil {
								fp.PlusBare = c.PlusBare
							}
							if c.PlusValue.Mode != "" || c.PlusValue.Func != nil {
								fp.PlusValue = c.PlusValue
							}
							if c.LegacyBoolValues {
								fp.LegacyBoolValues = true
							}
							if c.OptionalValue {
								fp.OptionalValue = true
							}
							if c.UnmatchedArgv {
								fp.IsUnmatchedArgv = true
							}
							if c.Generator.Type != "" {
								fp.Generator = c.Generator
								generatorQuoted = c.GeneratorQuoted
							}
							if c.Parser.Type != "" {
								fp.Parser = c.Parser
							}
						}

						// Merge Flags Block (Top)
						if len(candidates) > 0 {
							c := candidates[0]
							if len(c.Flags) > 0 {
								fp.FlagAliases = c.Flags
							}
							if c.HasDefaultValue {
								fp.Default = c.Default
								fp.HasDefaultValue = true
							}
							if c.Description != "" {
								fp.Description = c.Description
							}
							if c.IsPositional {
								fp.IsPositional = true
								fp.PositionalArgIndex = c.PositionalArgIndex
							}
							if c.IsVarArg {
								fp.IsVarArg = true
								fp.VarArgMin = c.VarArgMin
								fp.VarArgMax = c.VarArgMax
							}
							if c.Inherited {
								inherited = true
							}
							if c.Required {
								fp.Required = true
							}
							if c.Optional {
								fp.Optional = true
							}
							if len(c.ShortFlags) > 0 {
								fp.ShortAliases = c.ShortFlags
							}
							if len(c.LongFlags) > 0 {
								fp.LongAliases = c.LongFlags
							}
							if c.PlusBare.Mode != "" || c.PlusBare.Func != nil {
								fp.PlusBare = c.PlusBare
							}
							if c.PlusValue.Mode != "" || c.PlusValue.Func != nil {
								fp.PlusValue = c.PlusValue
							}
							if c.LegacyBoolValues {
								fp.LegacyBoolValues = true
							}
							if c.OptionalValue {
								fp.OptionalValue = true
							}
							if c.UnmatchedArgv {
								fp.IsUnmatchedArgv = true
							}
							if c.Generator.Type != "" {
								fp.Generator = c.Generator
								generatorQuoted = c.GeneratorQuoted
							}
							if c.Parser.Type != "" {
								fp.Parser = c.Parser
							}
						}

						if inherited {
							fp.Inherited = true
							if flagBlockName != name.Name {
								fp.InheritedFrom = flagBlockName
							}
							parentCmdName := cmdName
							if len(subCommandSequence) > 1 {
								parentCmdName = subCommandSequence[len(subCommandSequence)-2]
							} else if len(subCommandSequence) == 0 {
								// No parent
								parentCmdName = ""
							}
							if parentCmdName != "" {
								fp.DeclaredIn = parentCmdName
							}
						}

						// Generated commands live in a different package. A parser or
						// generator declared beside the command must therefore be imported
						// when the command package is not main.
						if fp.Parser.Func != nil && fp.Parser.Func.ImportPath == "" && f.Name.Name != "main" {
							fp.Parser.Func.ImportPath = importPath
							fp.Parser.Func.PackagePath = importPath
							fp.Parser.Func.CommandPackageName = f.Name.Name
						}
						if fp.Generator.Func != nil && !generatorQuoted {
							if fp.Generator.Func.ImportPath != "" && fp.Generator.Func.CommandPackageName == fp.Generator.Func.ImportPath && f != nil {
								if impPath, pkgReal, ok := idx.resolveImportQualifier(fp.Generator.Func.ImportPath, f.Imports); ok {
									fp.Generator.Func.ImportPath = impPath
									fp.Generator.Func.PackagePath = impPath
									fp.Generator.Func.CommandPackageName = pkgReal
								} else if cmdTree.index != nil {
									return fmt.Errorf("%s:%d: parameter %s: provider %s.%s references unimported package qualifier %q", filename, fset.Position(p.Pos()).Line, fp.Name, fp.Generator.Func.ImportPath, fp.Generator.Func.FunctionName, fp.Generator.Func.ImportPath)
								}
							} else if fp.Generator.Func.ImportPath == "" && f != nil && f.Name != nil && f.Name.Name != "main" {
								fp.Generator.Func.ImportPath = importPath
								fp.Generator.Func.PackagePath = importPath
								fp.Generator.Func.CommandPackageName = f.Name.Name
							}
						}
						if fp.PlusBare.Func != nil && fp.PlusBare.Func.ImportPath == "" && f.Name.Name != "main" {
							fp.PlusBare.Func.ImportPath = importPath
							fp.PlusBare.Func.PackagePath = importPath
							fp.PlusBare.Func.CommandPackageName = f.Name.Name
						}
						if fp.PlusValue.Func != nil && fp.PlusValue.Func.ImportPath == "" && f.Name.Name != "main" {
							fp.PlusValue.Func.ImportPath = importPath
							fp.PlusValue.Func.PackagePath = importPath
							fp.PlusValue.Func.CommandPackageName = f.Name.Name
						}
						fp.DefaultExpr = resolveDefaultExpressionImport(fp.Default, f.Imports, importPath, f.Name.Name)

						fp.HasExplicitCLISpec = len(fp.FlagAliases) > 0 || len(fp.ShortAliases) > 0 || len(fp.LongAliases) > 0 ||
							fp.IsPositional || fp.IsVarArg || fp.HasDefaultValue || fp.Required || fp.Optional ||
							fp.OptionalValue || fp.LegacyBoolValues || fp.IsUnmatchedArgv || fp.IsFlagPresence() ||
							fp.Parser.Type != "" || fp.PlusBare.Mode != "" || fp.PlusBare.Func != nil ||
							fp.PlusValue.Mode != "" || fp.PlusValue.Func != nil ||
							fp.Generator.Type == model.SourceTypeConstructor

						if !cmdTree.deferMapValidation && strings.Contains(fp.Type, "map[") && !fp.IsFlagPresence() && !fp.HasGenerator() && !fp.HasConstructor() && !fp.HasCustomParser() {
							return fmt.Errorf("parameter %s: unsupported type %s without (flag presence)", fp.Name, fp.Type)
						}
						for _, candidate := range candidates {
							if candidate.FlagPresence {
								if fp.Generator.Type != model.SourceTypeFlagPresence || fp.Generator.Func != nil {
									return fmt.Errorf("parameter %s: flag presence cannot be combined with a provider", fp.Name)
								}
							}
						}
						if len(fp.FlagAliases) == 0 && !fp.IsFlagPresence() && !fp.IsUnmatchedArgv {
							kebab := parsers.ToKebabCase(name.Name)
							if kebab != name.Name {
								fp.FlagAliases = []string{kebab}
							}
						}
						if len(fp.ShortAliases) == 0 && len(fp.LongAliases) == 0 && !fp.IsFlagPresence() && !fp.IsUnmatchedArgv {
							if len(name.Name) == 1 {
								fp.ShortAliases = []string{name.Name}
							} else {
								kebab := parsers.ToKebabCase(name.Name)
								fp.LongAliases = []string{kebab}
							}
						}
						if fp.IsUnmatchedArgv {
							fp.FlagAliases = nil
							fp.ShortAliases = nil
							fp.LongAliases = nil
						}

						// If detected as VarArg in signature, force IsPositional to true
						if fp.IsVarArg {
							fp.IsPositional = true
						}

						params = append(params, fp)
					}
				}
			}

			params, err := appendMixedFlags(cmdTree.index, f, importPath, currentCmdName, cmdTree.PackagePath, params, parsedParams)
			if err != nil {
				return fmt.Errorf("%s:%d: function %s: %w", filename, fset.Position(s.Pos()).Line, s.Name.Name, err)
			}

			hasDescription := false
			var missingDescription []string
			for _, p := range params {
				if p.Description != "" {
					hasDescription = true
				} else {
					// If declared in parent, we expect description to be inherited later
					if p.DeclaredIn == currentCmdName {
						missingDescription = append(missingDescription, p.Name)
					}
				}
			}
			if hasDescription && len(missingDescription) > 0 {
				log.Printf("Warning: In command '%s' (function %s), the following parameters are missing descriptions while others have them: %s", cmdName, s.Name.Name, strings.Join(missingDescription, ", "))
			}

			returnCount := s.Type.Results.NumFields()
			returnsError := false
			if returnCount == 1 {
				ident, ok := ast.Unparen(s.Type.Results.List[0].Type).(*ast.Ident)
				returnsError = ok && ident.Name == "error"
			}
			if returnCount > 1 || (returnCount == 1 && !returnsError) {
				return fmt.Errorf("function %s: annotated CLI actions must return no result or a single error", s.Name.Name)
			}

			signature, signatureErr := cmdTree.index.resolveActionSignature(s.Type, importPath, f.Name.Name, f.Imports)
			signatureError := ""
			if signatureErr != nil {
				signatureError = signatureErr.Error()
			}

			docStartLine := 1
			if s.Doc != nil && fset != nil {
				docStartLine = fset.Position(s.Doc.Pos()).Line
			}
			inits, shared, reqs, err := parseDirectivesFromDoc(s.Doc.Text(), filename, docStartLine, importPath, f.Name.Name, f.Imports, cmdTree.index, pkgFuncs, f)
			if err != nil {
				return err
			}

			if len(subCommandSequence) == 0 {
				ct, ok := cmdTree.Commands[cmdName]
				if !ok {
					ct = &CommandTree{
						CommandName:    cmdName,
						SubCommandTree: NewSubCommandTree(nil),
					}
					cmdTree.Commands[cmdName] = ct
				}
				ct.ImportPath = importPath
				ct.FunctionName = s.Name.Name
				ct.CommandPackageName = f.Name.Name
				ct.DefinitionFile = filename
				ct.DocStart = s.Doc.Pos()
				ct.DocEnd = s.Doc.End()
				ct.Parameters = params
				ct.DiscardTail = discardTail
				ct.ReturnsError = returnsError
				ct.ReturnCount = returnCount
				ct.ActionSignature = signature.GeneratedType
				ct.ActionSignatureError = signatureError
				ct.ActionTypeImports = signature.TypeImports
				ct.Description = description
				ct.ExtendedHelp = extendedHelp
				ct.Aliases = aliases
				ct.Initializers = append(ct.Initializers, inits...)
				ct.SharedProviders = append(ct.SharedProviders, shared...)
				ct.Requirements = append(ct.Requirements, reqs...)
				if defaultRoute != "" {
					ct.DefaultRoute = defaultRoute
				}
				ct.CLIParser = cliParser
				continue
			}

			subCommandName := subCommandSequence[len(subCommandSequence)-1]
			cmdTree.Insert(importPath, f.Name.Name, cmdName, subCommandSequence, &model.SubCommand{
				SubCommandFunctionName: s.Name.Name,
				SubCommandDescription:  description,
				SubCommandExtendedHelp: extendedHelp,
				CLIParser:              cliParser,
				SubCommandName:         subCommandName,
				Aliases:                aliases,
				DefaultRoute:           defaultRoute,
				IsDefault:              isDefault,
				// SubCommandStructName is assigned during collection
				DefinitionFile:       filename,
				DocStart:             s.Doc.Pos(),
				DocEnd:               s.Doc.End(),
				Parameters:           params,
				DiscardTail:          discardTail,
				ReturnsError:         returnsError,
				ReturnCount:          returnCount,
				ActionSignature:      signature.GeneratedType,
				ActionSignatureError: signatureError,
				ActionTypeImports:    signature.TypeImports,
				ActionCanonicalPath:  strings.Join(append([]string{cmdName}, subCommandSequence...), " "),
				Initializers:         inits,
				SharedProviders:      shared,
				Requirements:         reqs,
			})
		}
	}
	return nil
}

// resolveDefaultExpressionImport records the semantic package identity of a
// qualified default expression.  Rendering must not guess an import path from
// its source qualifier: an alias can differ from both the package and path
// base names.
func resolveDefaultExpressionImport(value string, imports []*ast.ImportSpec, currentPath, currentName string) *model.FuncRef {
	expression, err := parser.ParseExpr(value)
	if err != nil {
		return nil
	}
	var qualifier string
	switch expression := expression.(type) {
	case *ast.CallExpr:
		if selector, ok := expression.Fun.(*ast.SelectorExpr); ok {
			if ident, ok := selector.X.(*ast.Ident); ok {
				qualifier = ident.Name
			}
		}
	case *ast.SelectorExpr:
		if ident, ok := expression.X.(*ast.Ident); ok {
			qualifier = ident.Name
		}
	}
	if qualifier == "" {
		return nil
	}
	for _, imp := range imports {
		importPath := strings.Trim(imp.Path.Value, `"`)
		importName := path.Base(importPath)
		if imp.Name != nil {
			importName = imp.Name.Name
		}
		if importName == qualifier {
			return &model.FuncRef{ImportPath: importPath, PackagePath: importPath, CommandPackageName: qualifier}
		}
	}
	if qualifier == currentName && currentName != "main" {
		return &model.FuncRef{ImportPath: currentPath, PackagePath: currentPath, CommandPackageName: qualifier}
	}
	return nil
}

var (
	reParamDefinition       = regexp.MustCompile(`^([\w]+)(?:[:\s])\s*(.*)$`)
	reImplicitCheck         = regexp.MustCompile(`@\d+|\.\.\.`)
	reImplicitFormat        = regexp.MustCompile(`^(\w+):\s+(.*)$`)
	reAlias                 = regexp.MustCompile(`\((?i:aliases|alias|aka):\s*([^)]+)\)`)
	reDefaultValue          = regexp.MustCompile(`(?:default:\s*)((?:"[^"]*"|[a-zA-Z_][a-zA-Z0-9_.]*(?:\([^)]*\))?|[^),]+))`)
	rePositionalArg         = regexp.MustCompile(`@(\d+)`)
	reVarArgRange           = regexp.MustCompile(`(\d+)\.\.\.(\d+)|(\.\.\.)`)
	reFlag                  = regexp.MustCompile(`(^|[\s,;:(])(--?[a-zA-Z0-9][\w-]*)`)
	reCliParser             = regexp.MustCompile(`(?i)^CLI-Parser:\s*([A-Za-z0-9][A-Za-z0-9-]*)\s*$`)
	reDefaultRouteDirective = regexp.MustCompile(`(?i)^(?:default\s+route|default\s+command):\s*(.+)$`)
	reDefaultDirective      = regexp.MustCompile(`(?i)^default:\s*(.+)$`)
	reDefaultRouteInline    = regexp.MustCompile(`\((?i:default\s+route|default\s+command):\s*([^)]+)\)`)
	reDefaultInline         = regexp.MustCompile(`\((?i:default)\)`)
)

type ParsedParam struct {
	AsType             string `json:",omitempty"`
	FlagPresence       bool
	Flags              []string
	ShortFlags         []string
	LongFlags          []string
	Default            string
	HasDefaultValue    bool
	Description        string
	IsPositional       bool
	PositionalArgIndex int
	IsVarArg           bool
	VarArgMin          int
	VarArgMax          int
	Inherited          bool
	Required           bool
	Optional           bool
	OptionalValue      bool
	LegacyBoolValues   bool `json:",omitempty"`
	UnmatchedArgv      bool
	PlusBare           model.PlusOperationConfig
	PlusValue          model.PlusOperationConfig
	Generator          model.GeneratorConfig
	GeneratorQuoted    bool `json:"-"`
	Parser             model.ParserConfig
	DefaultExpr        *model.FuncRef
	Order              int `json:"-"`
}

var reImplicitParam = regexp.MustCompile(`^([\w]+):\s*(.*)$`)

func parseDefaultDirective(text string) (defaultRoute string, isDefault bool) {
	scanner := bufio.NewScanner(strings.NewReader(text))
	inFlags := false
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == DirectiveFlags {
			inFlags = true
			continue
		}
		if inFlags {
			continue
		}
		if match := reDefaultRouteDirective.FindStringSubmatch(line); match != nil {
			val := strings.TrimSpace(match[1])
			if strings.EqualFold(val, "true") {
				isDefault = true
			} else if val != "" {
				defaultRoute = val
			}
			continue
		}
		if match := reDefaultDirective.FindStringSubmatch(line); match != nil {
			val := strings.TrimSpace(match[1])
			if !strings.HasPrefix(val, "-") && !strings.HasPrefix(val, "@") && !strings.HasPrefix(val, "\"") && !strings.Contains(val, "(default") {
				if strings.EqualFold(val, "true") {
					isDefault = true
				} else if val != "" {
					defaultRoute = val
				}
			}
			continue
		}
		if match := reDefaultRouteInline.FindStringSubmatch(line); match != nil {
			val := strings.TrimSpace(match[1])
			if strings.EqualFold(val, "true") {
				isDefault = true
			} else if val != "" {
				defaultRoute = val
			}
			continue
		}
		if reDefaultInline.MatchString(line) {
			isDefault = true
			continue
		}
	}
	return defaultRoute, isDefault
}

func parseCliParserDirective(text string) string {
	scanner := bufio.NewScanner(strings.NewReader(text))
	for scanner.Scan() {
		if match := reCliParser.FindStringSubmatch(strings.TrimSpace(scanner.Text())); match != nil {
			return match[1]
		}
	}
	return ""
}

func ParseSubCommandComments(text string) (cmdName string, subCommandSequence []string, description string, extendedHelp string, aliases []string, params map[string]ParsedParam, ok bool) {
	params = make(map[string]ParsedParam)
	scanner := bufio.NewScanner(strings.NewReader(text))
	var extendedHelpLines []string

	inFlagsBlock := false
	justEnteredFlagsBlock := false
	paramOrder := 0

	for scanner.Scan() {
		line := scanner.Text() // Keep whitespace for indentation check
		trimmedLine := strings.TrimSpace(line)

		if reCliParser.MatchString(trimmedLine) {
			continue
		}

		if justEnteredFlagsBlock {
			if trimmedLine != "" {
				log.Printf("Warning: 'Flags:' block for command '%s' should be followed by an empty line", cmdName)
			}
			justEnteredFlagsBlock = false
		}

		if trimmedLine == "" {
			if len(extendedHelpLines) > 0 {
				extendedHelpLines = append(extendedHelpLines, "")
			}
			continue
		}

		if idx := strings.Index(line, DirectiveIsSubcommand); idx != -1 {
			ok = true
			subCmdPart := line[idx+len(DirectiveIsSubcommand):]

			start := strings.Index(subCmdPart, "`")
			end := strings.LastIndex(subCmdPart, "`")
			if start != -1 && end != -1 && start < end {
				commandPart := subCmdPart[start+1 : end]
				parts := strings.Fields(commandPart)
				if len(parts) > 0 {
					cmdName = parts[0]
					if len(parts) > 1 {
						subCommandSequence = parts[1:]
					}
				}
				subCmdPart = subCmdPart[end+1:]
			}

			rest := strings.TrimSpace(subCmdPart)

			// Check for inline aliases
			// Format: (aliases: a, b) or (aka: a, b)
			// Regex to capture content inside parens
			if matches := reAlias.FindStringSubmatch(rest); matches != nil {
				aliasStr := matches[1]
				parts := strings.Split(aliasStr, ",")
				for _, p := range parts {
					a := strings.TrimSpace(p)
					if a != "" {
						aliases = append(aliases, a)
					}
				}
				// Remove the alias part from rest to keep description clean
				rest = strings.TrimSpace(strings.Replace(rest, matches[0], "", 1))
			}

			if strings.HasPrefix(rest, "that ") {
				description = strings.TrimPrefix(rest, "that ")
			} else if strings.HasPrefix(rest, "-- ") {
				description = strings.TrimPrefix(rest, "-- ")
			} else if rest != "" {
				description = rest
			}
			continue
		}

		lowerTrimmedLine := strings.ToLower(trimmedLine)
		if matches := reAlias.FindStringSubmatch(trimmedLine); matches != nil {
			aliasStr := matches[1]
			parts := strings.Split(aliasStr, ",")
			for _, p := range parts {
				a := strings.TrimSpace(p)
				if a != "" {
					aliases = append(aliases, a)
				}
			}
			continue
		}
		if strings.HasPrefix(lowerTrimmedLine, DirectiveAliasesPrefix) || strings.HasPrefix(lowerTrimmedLine, DirectiveAliasPrefix) {
			lineParts := strings.SplitN(trimmedLine, ":", 2)
			if len(lineParts) > 1 {
				parts := strings.Split(lineParts[1], ",")
				for _, p := range parts {
					a := strings.TrimSpace(p)
					if a != "" {
						aliases = append(aliases, a)
					}
				}
			}
			continue
		}

		if trimmedLine == DirectiveFlags {
			inFlagsBlock = true
			justEnteredFlagsBlock = true
			continue
		}

		if !inFlagsBlock {
			if dirKey, _, hasColon := strings.Cut(trimmedLine, ":"); hasColon {
				switch strings.ToLower(strings.TrimSpace(dirKey)) {
				case DirectiveRequires, "initializer", "initializers", "shared provider", "provider":
					continue
				}
			}
		}

		parsedParam := false
		var paramLine string

		if inFlagsBlock {
			// Check if line is indented (starts with space or tab)
			if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
				if strings.HasPrefix(line, " ") {
					log.Printf("Warning: Parameter '%s' in command '%s' uses spaces for indentation. Use tabs.", trimmedLine, cmdName)
				}
				paramLine = trimmedLine
				parsedParam = true
			} else {
				inFlagsBlock = false
			}
		}

		if !parsedParam {
			if strings.HasPrefix(trimmedLine, PrefixFlag) {
				paramLine = strings.TrimPrefix(trimmedLine, PrefixFlag)
				parsedParam = true
			} else if strings.HasPrefix(trimmedLine, PrefixParam) {
				paramLine = strings.TrimPrefix(trimmedLine, PrefixParam)
				parsedParam = true
			} else if matches := reImplicitFormat.FindStringSubmatch(trimmedLine); matches != nil {
				if reImplicitCheck.MatchString(matches[2]) {
					paramLine = trimmedLine
					parsedParam = true
				}
			}
		}

		if parsedParam {
			matches := reParamDefinition.FindStringSubmatch(paramLine)
			//matches := reExplicitParam.FindStringSubmatch(paramLine)
			if matches != nil {
				name := matches[1]
				rest := matches[2]
				details := parseParamDetails(rest)
				details.Order = paramOrder
				paramOrder++
				params[name] = details
			} else {
				extendedHelpLines = append(extendedHelpLines, trimmedLine)
			}
		} else {
			// Attempt to parse as parameter if it looks like one, even without prefix/block
			matches := reImplicitParam.FindStringSubmatch(trimmedLine)
			if matches != nil {
				name := matches[1]
				rest := matches[2]
				details := parseParamDetails(rest)

				// We only accept it as a parameter if it has explicit configuration
				// that strongly suggests it is a parameter definition.
				// e.g. @N for positional, or defined flags, or default value.
				// This prevents false positives from general description text.
				if details.IsPositional || details.IsVarArg {
					details.Order = paramOrder
					paramOrder++
					params[name] = details
					continue
				}
			}
			extendedHelpLines = append(extendedHelpLines, trimmedLine)
		}
	}
	extendedHelp = strings.TrimSpace(strings.Join(extendedHelpLines, "\n"))
	return
}

func isLikelyAttribute(attrStr string) bool {
	lower := strings.ToLower(attrStr)
	knownKVs := []string{"as:", "generator:", AttributeProvider + ":", AttributeInject + ":", "parser:", "default:", "alias:", "aliases:", "aka:", "plus:", "plus-bare:", "plus-value:", "plus-assigned:"}
	for _, k := range knownKVs {
		if strings.Contains(lower, k) {
			return true
		}
	}

	knownSingles := []string{"required", AttributeOptional, "inherited", "from parent", "root context", "constructor", "flag presence", AttributeOptionalValue, AttributeLegacyBoolValues, AttributeUnmatched, "unmatched argv", "unmatched-argv"}
	parts := splitSafe(lower, ';')
	useComma := false
	for _, part := range parts {
		if strings.Contains(part, ",") {
			useComma = true
			break
		}
	}
	if useComma {
		parts = splitSafe(lower, ',')
	}
	for _, part := range parts {
		part = strings.TrimSpace(part)
		for _, k := range knownSingles {
			if part == k {
				return true
			}
		}
		if strings.HasPrefix(part, "-") {
			return true
		}
	}
	return false
}

func extractParamAttributes(text string) (string, string) {
	// Check Start
	if strings.HasPrefix(text, "(") {
		open := 0
		for i, r := range text {
			switch r {
			case '(':
				open++
			case ')':
				open--
			}
			if open == 0 {
				// Matched
				attr := text[1:i]
				if isLikelyAttribute(attr) {
					return attr, strings.TrimSpace(text[i+1:])
				}
				break
			}
		}
	}
	// Check End
	if strings.HasSuffix(text, ")") {
		open := 0
		for i := len(text) - 1; i >= 0; i-- {
			switch text[i] {
			case ')':
				open++
			case '(':
				open--
			}
			if open == 0 {
				// Matched
				attr := text[i+1 : len(text)-1]
				if isLikelyAttribute(attr) {
					return attr, strings.TrimSpace(text[:i])
				}
				break
			}
		}
	}
	return "", text
}

func splitSafe(s string, sep rune) []string {
	var parts []string
	var current strings.Builder
	depth := 0
	inQuote := false
	escaped := false

	for _, r := range s {
		if escaped {
			current.WriteRune(r)
			escaped = false
			continue
		}
		if r == '\\' {
			escaped = true
			continue
		}
		if r == '"' {
			inQuote = !inQuote
		}
		if !inQuote {
			switch r {
			case '(':
				depth++
			case ')':
				depth--
			}
		}

		if depth == 0 && !inQuote && r == sep {
			parts = append(parts, current.String())
			current.Reset()
		} else {
			current.WriteRune(r)
		}
	}
	if escaped {
		current.WriteRune('\\')
	}
	if current.Len() > 0 {
		parts = append(parts, current.String())
	}
	return parts
}

func parseFuncRef(val string) *model.FuncRef {
	val = strings.TrimSpace(val)
	if val == "" {
		return nil
	}
	if strings.Contains(val, "\"") {
		lastDot := strings.LastIndex(val, ".")
		if lastDot != -1 {
			importPath := strings.Trim(val[:lastDot], "\"")
			return &model.FuncRef{
				ImportPath:         importPath,
				PackagePath:        importPath,
				CommandPackageName: path.Base(importPath),
				FunctionName:       val[lastDot+1:],
			}
		}
		return &model.FuncRef{FunctionName: strings.Trim(val, "\"")}
	}
	lastDot := strings.LastIndex(val, ".")
	if lastDot != -1 {
		importPath := val[:lastDot]
		return &model.FuncRef{
			ImportPath:         importPath,
			PackagePath:        importPath,
			CommandPackageName: path.Base(importPath),
			FunctionName:       val[lastDot+1:],
		}
	}
	return &model.FuncRef{FunctionName: val}
}

func deriveLegacyProviderName(name string) string {
	trimmed := name
	for _, prefix := range []string{"Open", "New", "Get"} {
		if strings.HasPrefix(trimmed, prefix) && len(trimmed) > len(prefix) {
			trimmed = trimmed[len(prefix):]
			break
		}
	}
	if trimmed == "" {
		trimmed = name
	}
	if len(trimmed) > 0 {
		return strings.ToLower(trimmed[:1]) + trimmed[1:]
	}
	return trimmed
}

func enrichLegacyInitializer(ic *model.InitializerConfig, idx *moduleIndex, fallbackPkgName string) {
	if ic == nil || ic.Func == nil || idx == nil {
		return
	}
	impPath := ic.Func.ImportPath
	if impPath == "" {
		return
	}
	pkg, ok := idx.loadPackage(impPath)
	if !ok {
		return
	}
	pkgName := pkg.pkgName
	if pkgName == "" {
		pkgName = fallbackPkgName
	}
	if ifn, exists := pkg.funcs[ic.Func.FunctionName]; exists {
		ic.SignatureParams = idx.resolveIndexedFuncParams(ifn, impPath, pkgName)
		ic.SignatureKnown = true
	}
}

func enrichLegacySharedProvider(sp *model.SharedProviderConfig, idx *moduleIndex, fallbackPkgName string) {
	if sp == nil || sp.Func == nil || idx == nil {
		return
	}
	impPath := sp.Func.ImportPath
	if impPath == "" {
		return
	}
	pkg, ok := idx.loadPackage(impPath)
	if !ok {
		return
	}
	pkgName := pkg.pkgName
	if pkgName == "" {
		pkgName = fallbackPkgName
	}
	if ifn, exists := pkg.funcs[sp.Func.FunctionName]; exists {
		if cls, err := idx.classifyFuncResults(ifn, impPath, pkgName); err == nil {
			sp.Type = cls.returnType
			sp.CanonicalTypeKey = cls.canonicalTypeKey
			sp.TypeImportPath = cls.typeImportPath
			sp.TypePackageName = cls.typePackageName
			sp.TypeImports = cls.typeImports
			sp.ReturnsError = cls.returnsError
		}
		sp.SignatureParams = idx.resolveIndexedFuncParams(ifn, impPath, pkgName)
		sp.SignatureKnown = true
	}
}

func parseDirectivesFromDoc(
	doc string,
	filename string,
	docStartLine int,
	importPath, pkgName string,
	fileImports []*ast.ImportSpec,
	idx *moduleIndex,
	pkgFuncs map[string]*ast.FuncDecl,
	localFile *ast.File,
) ([]*model.InitializerConfig, []*model.SharedProviderConfig, []*model.RequirementConfig, error) {
	var inits []*model.InitializerConfig
	var shared []*model.SharedProviderConfig
	var reqs []*model.RequirementConfig
	for lineIdx, line := range strings.Split(doc, "\n") {
		lineNum := docStartLine + lineIdx
		trimmed := strings.TrimSpace(line)
		key, value, hasColon := strings.Cut(trimmed, ":")
		if !hasColon {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		if key == DirectiveRequires {
			parsedReqs, err := parseRequirementLine(value, filename, lineNum, importPath, pkgName, fileImports, true, idx, pkgFuncs, localFile)
			if err != nil {
				return nil, nil, nil, err
			}
			reqs = append(reqs, parsedReqs...)
			continue
		}
		if value == "" {
			continue
		}
		if key == "initializer" || key == "initializers" {
			for _, item := range splitSafe(value, ',') {
				item = strings.TrimSpace(item)
				if item == "" {
					continue
				}
				fnName, inputs := parseGeneratorInputs(item)
				ref := parseFuncRef(fnName)
				if ref.ImportPath == "" && pkgName != "" && pkgName != "main" {
					ref.ImportPath = importPath
					ref.PackagePath = importPath
					ref.CommandPackageName = pkgName
				}
				ic := &model.InitializerConfig{
					Name:         ref.FunctionName,
					Func:         ref,
					Inputs:       inputs,
					ReturnsError: true,
					Filename:     filename,
					Line:         lineNum,
				}
				enrichLegacyInitializer(ic, idx, pkgName)
				inits = append(inits, ic)
			}
		} else if key == "shared provider" || key == "provider" {
			var name, fn string
			if strings.Contains(value, "=") {
				namePart, fnPart, _ := strings.Cut(value, "=")
				name = strings.TrimSpace(namePart)
				fn = strings.TrimSpace(fnPart)
			} else {
				fn = strings.TrimSpace(value)
				name = fn
				if open := strings.IndexByte(name, '('); open != -1 {
					name = name[:open]
				}
				if lastDot := strings.LastIndex(name, "."); lastDot != -1 {
					name = name[lastDot+1:]
				}
				name = deriveLegacyProviderName(name)
			}
			fnName, inputs := parseGeneratorInputs(fn)
			ref := parseFuncRef(fnName)
			if ref.ImportPath == "" && pkgName != "" && pkgName != "main" {
				ref.ImportPath = importPath
				ref.PackagePath = importPath
				ref.CommandPackageName = pkgName
			}
			sp := &model.SharedProviderConfig{
				Name:         name,
				Func:         ref,
				Inputs:       inputs,
				ReturnsError: true,
				Filename:     filename,
				Line:         lineNum,
			}
			enrichLegacySharedProvider(sp, idx, pkgName)
			if sp.Type == "" && pkgFuncs != nil {
				if decl, ok := pkgFuncs[ref.FunctionName]; ok && decl.Type != nil && decl.Type.Results != nil && len(decl.Type.Results.List) > 0 {
					retType, _ := formatType(decl.Type.Results.List[0].Type)
					sp.Type = retType
					sp.TypeImportPath = importPath
					sp.TypePackageName = pkgName
					sp.ReturnsError = len(decl.Type.Results.List) > 1
				}
			}
			shared = append(shared, sp)
		}
	}
	return inits, shared, reqs, nil
}

func parseAttributes(attrs string, p *ParsedParam) {
	parts := splitSafe(attrs, ';')
	// Check if semicolon split looks valid (keys shouldn't contain commas)
	// If invalid, try comma split (legacy support)
	useComma := false
	for _, part := range parts {
		kv := strings.SplitN(part, ":", 2)
		key := strings.TrimSpace(kv[0])
		if strings.Contains(key, ",") {
			useComma = true
			break
		}
	}

	if useComma {
		parts = splitSafe(attrs, ',')
	}

	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		kv := strings.SplitN(part, ":", 2)
		key := strings.ToLower(strings.TrimSpace(kv[0]))
		val := ""
		if len(kv) > 1 {
			val = strings.TrimSpace(kv[1])
		}

		if strings.HasPrefix(key, "-") {
			p.Flags = append(p.Flags, strings.TrimLeft(key, "-"))
			continue
		}

		switch key {
		case "flag presence":
			p.FlagPresence = true
			p.Generator.Type = model.SourceTypeFlagPresence
		case "as":
			p.AsType = val
		case AttributeRequired:
			p.Required = true
		case AttributeOptional:
			p.Optional = true
		case AttributeLegacyBoolValues:
			p.LegacyBoolValues = true
		case AttributeOptionalValue:
			p.OptionalValue = true
		case AttributeUnmatched, "unmatched argv", "unmatched-argv":
			p.UnmatchedArgv = true
		case AttributeGenerator, AttributeProvider, AttributeInject:
			p.Generator.Type = model.SourceTypeGenerator
			if val != "" {
				fnExpr, inputs := parseGeneratorInputs(val)
				p.Generator.Inputs = inputs
				p.GeneratorQuoted = strings.Contains(fnExpr, "\"")
				if idx := strings.LastIndex(fnExpr, "."); idx != -1 {
					p.Generator.ExplicitlyQualified = true
					imp := strings.Trim(fnExpr[:idx], "\"")
					p.Generator.Func = &model.FuncRef{
						ImportPath:         imp,
						PackagePath:        imp,
						CommandPackageName: path.Base(imp),
						FunctionName:       fnExpr[idx+1:],
					}
					if !p.GeneratorQuoted {
						p.Generator.Func.CommandPackageName = imp
					}
				} else {
					p.Generator.ExplicitlyQualified = false
					p.Generator.Func = &model.FuncRef{FunctionName: fnExpr}
				}
			}
		case AttributeRootContext, "constructor":
			p.Generator.Type = model.SourceTypeConstructor
		case AttributeParser:
			p.Parser.Type = model.ParserTypeCustom
			if val != "" {
				p.Parser.Func = parseFuncRef(val)
			}
		case AttributePlus, AttributePlusBare:
			valLower := strings.ToLower(val)
			if valLower == "reset" || valLower == "zero" {
				p.PlusBare.Mode = valLower
			} else if val != "" {
				p.PlusBare.Mode = "func"
				p.PlusBare.Func = parseFuncRef(val)
			}
		case AttributePlusValue, AttributePlusAssigned:
			valLower := strings.ToLower(val)
			if valLower == "set" {
				p.PlusValue.Mode = "set"
			} else if val != "" {
				p.PlusValue.Mode = "func"
				p.PlusValue.Func = parseFuncRef(val)
			}
		case AttributeAka, AttributeAlias, AttributeAliases:
			vals := splitSafe(val, ',')
			if len(vals) == 1 {
				vals = splitSafe(val, ';')
			}
			for _, v := range vals {
				v = strings.TrimSpace(v)
				if v != "" {
					p.Flags = append(p.Flags, strings.TrimLeft(v, "-"))
					if strings.HasPrefix(v, "--") {
						p.LongFlags = append(p.LongFlags, strings.TrimPrefix(v, "--"))
					} else if strings.HasPrefix(v, "-") {
						p.ShortFlags = append(p.ShortFlags, strings.TrimPrefix(v, "-"))
					}
				}
			}
		case AttributeDefault:
			p.Default = val
			p.HasDefaultValue = true
			if strings.HasPrefix(p.Default, "\"") && strings.HasSuffix(p.Default, "\"") {
				p.Default = strings.Trim(p.Default, "\"")
			}
		case AttributeFromParent, AttributeInherited:
			p.Inherited = true
		}
	}
}

func parseGeneratorInputs(function string) (string, []string) {
	open := strings.IndexByte(function, '(')
	if open < 0 || !strings.HasSuffix(strings.TrimSpace(function), ")") {
		return strings.TrimSpace(function), nil
	}
	name := strings.TrimSpace(function[:open])
	contents := strings.TrimSpace(function[open+1 : len(function)-1])
	if contents == "" {
		return name, nil
	}
	parts := splitSafe(contents, ',')
	inputs := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			inputs = append(inputs, part)
		}
	}
	return name, inputs
}

func parseParamDetails(text string) ParsedParam {
	var p ParsedParam

	extractAttrs := func() {
		for {
			attrs, clean := extractParamAttributes(text)
			if attrs == "" {
				break
			}
			parseAttributes(attrs, &p)
			text = clean
		}
	}

	extractAttrs()

	if strings.Contains(text, "(from parent)") {
		p.Inherited = true
		text = strings.ReplaceAll(text, "(from parent)", "")
	}

	loc := reDefaultValue.FindStringSubmatchIndex(text)
	if loc != nil {
		p.Default = strings.TrimSpace(text[loc[2]:loc[3]])
		p.HasDefaultValue = true
		text = text[:loc[0]] + text[loc[1]:]
	}

	// Positional arguments: @1, @2, etc.
	posArgMatches := rePositionalArg.FindStringSubmatch(text)
	if posArgMatches != nil {
		p.IsPositional = true
		if _, err := fmt.Sscanf(posArgMatches[1], "%d", &p.PositionalArgIndex); err != nil {
			// fallback/ignore, though usually this regex implies digits
			p.PositionalArgIndex = 0
		}
		text = strings.TrimSpace(rePositionalArg.ReplaceAllString(text, ""))
	}

	// Varargs constraints: 1...3 or ...
	varArgRangeMatches := reVarArgRange.FindStringSubmatch(text)
	if varArgRangeMatches != nil {
		p.IsVarArg = true
		if varArgRangeMatches[3] == "..." {
			// Just "..." means no specific limits parsed here
		} else {
			if _, err := fmt.Sscanf(varArgRangeMatches[1], "%d", &p.VarArgMin); err != nil {
				p.VarArgMin = 0
			}
			if _, err := fmt.Sscanf(varArgRangeMatches[2], "%d", &p.VarArgMax); err != nil {
				p.VarArgMax = 0
			}
		}
		text = strings.TrimSpace(reVarArgRange.ReplaceAllString(text, ""))
	}

	extractAttrs()

	flagMatches := reFlag.FindAllStringSubmatch(text, -1)

	seenFlags := make(map[string]bool)
	seenShort := make(map[string]bool)
	seenLong := make(map[string]bool)
	for _, match := range flagMatches {
		flag := match[2]
		stripped := strings.TrimLeft(flag, "-")
		if !seenFlags[stripped] {
			p.Flags = append(p.Flags, stripped)
			seenFlags[stripped] = true
		}
		if strings.HasPrefix(flag, "--") {
			name := strings.TrimPrefix(flag, "--")
			if !seenLong[name] {
				p.LongFlags = append(p.LongFlags, name)
				seenLong[name] = true
			}
		} else if strings.HasPrefix(flag, "-") {
			name := strings.TrimPrefix(flag, "-")
			if !seenShort[name] {
				p.ShortFlags = append(p.ShortFlags, name)
				seenShort[name] = true
			}
		}
	}

	sort.Slice(p.Flags, func(i, j int) bool {
		if len(p.Flags[i]) != len(p.Flags[j]) {
			return len(p.Flags[i]) > len(p.Flags[j])
		}
		return p.Flags[i] < p.Flags[j]
	})

	clean := reFlag.ReplaceAllString(text, "$1")

	clean = strings.ReplaceAll(clean, "()", "")
	clean = strings.TrimSpace(clean)
	clean = strings.TrimPrefix(clean, ":")
	clean = strings.TrimPrefix(clean, ",")
	clean = strings.TrimPrefix(clean, ":") // Also remove leading colon if not handled

	clean = strings.Join(strings.Fields(clean), " ")

	p.Description = clean

	if strings.HasPrefix(p.Default, "\"") && strings.HasSuffix(p.Default, "\"") {
		p.Default = strings.Trim(p.Default, "\"")
	}

	return p
}

func formatType(expr ast.Expr) (string, error) {
	switch t := expr.(type) {
	case *ast.ParenExpr:
		return formatType(t.X)
	case *ast.Ident:
		return t.Name, nil
	case *ast.InterfaceType:
		if t.Methods == nil || len(t.Methods.List) == 0 {
			return "interface{}", nil
		}
		return "", fmt.Errorf("unsupported type: %T", t)
	case *ast.ChanType:
		v, err := formatType(t.Value)
		if err != nil {
			return "", err
		}
		switch t.Dir {
		case ast.RECV:
			return "<-chan " + v, nil
		case ast.SEND:
			return "chan<- " + v, nil
		default:
			return "chan " + v, nil
		}
	case *ast.MapType:
		key, err := formatType(t.Key)
		if err != nil {
			return "", err
		}
		value, err := formatType(t.Value)
		if err != nil {
			return "", err
		}
		return "map[" + key + "]" + value, nil
	case *ast.StarExpr:
		s, err := formatType(t.X)
		if err != nil {
			return "", err
		}
		return "*" + s, nil
	case *ast.SelectorExpr:
		x, err := formatType(t.X)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s.%s", x, t.Sel.Name), nil
	case *ast.ArrayType:
		s, err := formatType(t.Elt)
		if err != nil {
			return "", err
		}
		if t.Len != nil {
			return "[" + formatArrayLenExpr(t.Len) + "]" + s, nil
		}
		return "[]" + s, nil
	case *ast.Ellipsis:
		s, err := formatType(t.Elt)
		if err != nil {
			return "", err
		}
		return "..." + s, nil
	case *ast.FuncType:
		var params []string
		if t.Params != nil {
			for _, p := range t.Params.List {
				pt, err := formatType(p.Type)
				if err != nil {
					return "", err
				}
				count := len(p.Names)
				if count == 0 {
					count = 1
				}
				for i := 0; i < count; i++ {
					params = append(params, pt)
				}
			}
		}
		var results []string
		if t.Results != nil {
			for _, r := range t.Results.List {
				rt, err := formatType(r.Type)
				if err != nil {
					return "", err
				}
				count := len(r.Names)
				if count == 0 {
					count = 1
				}
				for i := 0; i < count; i++ {
					results = append(results, rt)
				}
			}
		}
		resStr := ""
		if len(results) == 0 {
			resStr = ""
		} else if len(results) == 1 && !strings.Contains(results[0], ",") {
			resStr = " " + results[0]
		} else {
			resStr = " (" + strings.Join(results, ", ") + ")"
		}
		return "func(" + strings.Join(params, ", ") + ")" + resStr, nil
	default:
		return "", fmt.Errorf("unsupported type: %T", t)
	}
}

func isBuiltinGoType(name string) bool {
	switch name {
	case "bool", "byte", "complex64", "complex128", "error", "float32", "float64",
		"int", "int8", "int16", "int32", "int64", "rune", "string",
		"uint", "uint8", "uint16", "uint32", "uint64", "uintptr", "any":
		return true
	default:
		return false
	}
}
