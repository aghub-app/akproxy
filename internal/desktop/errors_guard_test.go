package desktop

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

// TestNoRawChineseBackendErrors enforces that user-facing errors in internal/desktop
// are constructed directly as typed *AppError values instead of raw Chinese strings
// passed to errors.New / fmt.Errorf (which bypass structured ErrorCode handling and
// silently leak untranslated Chinese into the English UI).
func TestNoRawChineseBackendErrors(t *testing.T) {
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
				if containsChineseLiteral(arg) {
					pos := fset.Position(call.Pos())
					t.Errorf("%s:%d: raw Chinese string in %s.%s; construct a typed *AppError with NewAppError/WrapAppError instead",
						pos.Filename, pos.Line, pkg.Name, sel.Sel.Name)
					break
				}
			}
			return true
		})
	}
}

func containsChineseLiteral(expr ast.Expr) bool {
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
