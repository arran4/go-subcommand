package commentv1

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"strings"

	"github.com/arran4/go-subcommand/model"
)

// resolveActionSignature preserves the complete Go function type. Parameter
// parsing's scalar classification deliberately has a narrower view of types;
// structural method satisfaction also needs exact return and interface types.
func (m *moduleIndex) resolveActionSignature(source *ast.FuncType, importPath, packageName string, imports []*ast.ImportSpec) (resolvedType, error) {
	var refs []model.TypeImportRef
	var rewrite func(ast.Expr) (ast.Expr, error)
	fields := func(list *ast.FieldList, keepNames bool) (*ast.FieldList, error) {
		if list == nil {
			return nil, nil
		}
		result := &ast.FieldList{}
		for _, field := range list.List {
			expr, err := rewrite(field.Type)
			if err != nil {
				return nil, err
			}
			count := 1
			names := field.Names
			if !keepNames {
				if len(names) > 1 {
					count = len(names)
				}
				names = nil
			}
			for i := 0; i < count; i++ {
				result.List = append(result.List, &ast.Field{Names: names, Type: expr, Tag: field.Tag})
			}
		}
		return result, nil
	}
	rewrite = func(expr ast.Expr) (ast.Expr, error) {
		switch v := expr.(type) {
		case *ast.Ident, *ast.SelectorExpr:
			rt := m.resolveTypeExprWithOptions(expr, importPath, packageName, imports, true)
			refs = mergeTypeImportRefs(refs, rt.TypeImports)
			if id, ok := expr.(*ast.Ident); ok && packageName == "main" && !isBuiltinGoType(id.Name) {
				return nil, fmt.Errorf("inaccessible dispatcher signature type %s in package main", id.Name)
			}
			return parser.ParseExpr(rt.GeneratedType)
		case *ast.FuncType:
			if v.TypeParams != nil && len(v.TypeParams.List) > 0 {
				return nil, fmt.Errorf("unsupported dispatcher signature: generic action function")
			}
			params, err := fields(v.Params, false)
			if err != nil {
				return nil, err
			}
			results, err := fields(v.Results, false)
			if err != nil {
				return nil, err
			}
			return &ast.FuncType{Params: params, Results: results}, nil
		case *ast.InterfaceType:
			methods, err := fields(v.Methods, true)
			if err != nil {
				return nil, err
			}
			return &ast.InterfaceType{Methods: methods}, nil
		case *ast.StructType:
			members, err := fields(v.Fields, true)
			if err != nil {
				return nil, err
			}
			return &ast.StructType{Fields: members}, nil
		case *ast.StarExpr:
			x, err := rewrite(v.X)
			return &ast.StarExpr{X: x}, err
		case *ast.Ellipsis:
			x, err := rewrite(v.Elt)
			return &ast.Ellipsis{Elt: x}, err
		case *ast.ArrayType:
			element, err := rewrite(v.Elt)
			if err != nil {
				return nil, err
			}
			var length ast.Expr
			if v.Len != nil {
				length, err = rewrite(v.Len)
				if err != nil {
					return nil, err
				}
			}
			return &ast.ArrayType{Len: length, Elt: element}, nil
		case *ast.MapType:
			key, err := rewrite(v.Key)
			if err != nil {
				return nil, err
			}
			value, err := rewrite(v.Value)
			return &ast.MapType{Key: key, Value: value}, err
		case *ast.ChanType:
			value, err := rewrite(v.Value)
			return &ast.ChanType{Dir: v.Dir, Value: value}, err
		case *ast.ParenExpr:
			return rewrite(v.X)
		case *ast.IndexExpr:
			x, err := rewrite(v.X)
			if err != nil {
				return nil, err
			}
			index, err := rewrite(v.Index)
			return &ast.IndexExpr{X: x, Index: index}, err
		case *ast.IndexListExpr:
			x, err := rewrite(v.X)
			if err != nil {
				return nil, err
			}
			result := &ast.IndexListExpr{X: x}
			for _, item := range v.Indices {
				index, err := rewrite(item)
				if err != nil {
					return nil, err
				}
				result.Indices = append(result.Indices, index)
			}
			return result, nil
		case *ast.BasicLit:
			return &ast.BasicLit{Kind: v.Kind, Value: v.Value}, nil
		case *ast.BinaryExpr:
			x, err := rewrite(v.X)
			if err != nil {
				return nil, err
			}
			y, err := rewrite(v.Y)
			return &ast.BinaryExpr{X: x, Op: v.Op, Y: y}, err
		case *ast.UnaryExpr:
			x, err := rewrite(v.X)
			return &ast.UnaryExpr{Op: v.Op, X: x}, err
		default:
			return nil, fmt.Errorf("unsupported dispatcher signature expression %T; use a named exported type", expr)
		}
	}
	expr, err := rewrite(source)
	if err != nil {
		return resolvedType{}, err
	}
	var buf bytes.Buffer
	if err := format.Node(&buf, token.NewFileSet(), expr); err != nil {
		return resolvedType{}, err
	}
	return resolvedType{GeneratedType: strings.TrimSpace(buf.String()), TypeImports: refs}, nil
}
