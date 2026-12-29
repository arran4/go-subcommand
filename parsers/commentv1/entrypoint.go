package commentv1

import (
	"go/ast"
	"strings"

	"github.com/arran4/go-subcommand/model"
	"github.com/arran4/go-subcommand/parsers"
)

// Resolve normal Go function references through the same package/type index
// used by typed Requirements. Entry-point functions have fixed signatures;
// they do not participate in provider acquisition or mutable process hooks.
func parseEntryPointFunction(source parsers.CommandDeclaration, offset int, value string, imports []*ast.ImportSpec, isGoFile bool, idx *moduleIndex, params []string, result string) (*model.FuncRef, error) {
	path, alias, name, tail, err := parseReqFuncRef(value)
	if err != nil || strings.TrimSpace(tail) != "" {
		return nil, declarationError(source, offset, "expected a function reference in %q", value)
	}
	ref, fn, imp, pkg, err := resolveReqFunction(path, alias, name, value, source.ImportPath, source.PackageName, imports, isGoFile, idx, nil, nil)
	if err != nil {
		return nil, declarationError(source, offset, "%v", err)
	}
	if pkg == "main" {
		return nil, declarationError(source, offset, "entry-point function %q must be in an importable package", value)
	}
	if fn.decl.Type.TypeParams != nil {
		return nil, declarationError(source, offset, "entry-point function %q must not be generic", value)
	}
	input := idx.resolveIndexedFuncParams(fn, imp, pkg)
	output, err := idx.classifyFuncResults(fn, imp, pkg)
	validResult := !output.returnsError && output.canonicalTypeKey == result
	if result == "error" {
		validResult = output.kind == model.RequirementKindGuard && output.returnsError
	}
	valid := err == nil && validResult && len(input) == len(params)
	if valid {
		for i, p := range input {
			if p.IsVariadic || p.CanonicalTypeKey != params[i] {
				valid = false
				break
			}
		}
	}
	if !valid {
		return nil, declarationError(source, offset, "entry-point function %q must have signature func(%s) %s", value, strings.Join(params, ", "), result)
	}
	return ref, nil
}
