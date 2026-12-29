package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// TestNoRawChineseMainErrors prevents user-facing errors in package main from
// falling back to raw Chinese errors.New / fmt.Errorf strings instead of typed
// *desktop.AppError values.
func TestNoRawChineseMainErrors(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			isRawErr := (pkg.Name == "errors" && sel.Sel.Name == "New") ||
				(pkg.Name == "fmt" && sel.Sel.Name == "Errorf")
			if !isRawErr {
				return true
			}
			for _, arg := range call.Args {
				if containsChineseString(arg) {
					pos := fset.Position(call.Pos())
					t.Errorf("%s:%d: raw Chinese string in %s.%s; construct a typed *desktop.AppError instead",
						pos.Filename, pos.Line, pkg.Name, sel.Sel.Name)
					break
				}
			}
			return true
		})
	}
}

func containsChineseString(expr ast.Expr) bool {
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		if found {
			return false
		}
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		text, err := strconv.Unquote(lit.Value)
		if err != nil {
			text = lit.Value
		}
		for _, r := range text {
			if unicode.Is(unicode.Han, r) {
				found = true
				return false
			}
		}
		return true
	})
	return found
}
