package common

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// Test_eventsArePublishedWithoutPassword parses every non-test source of the service and requires
// that the payload of each PublishEvent*/PublishWebhook* call is a WithoutPassword() call.
// It checks method names only and does not see a publish made directly through the sock handler.
func Test_eventsArePublishedWithoutPassword(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	sites := 0

	isPublish := func(sel *ast.SelectorExpr) bool {
		return strings.HasPrefix(sel.Sel.Name, "PublishEvent") || strings.HasPrefix(sel.Sel.Name, "PublishWebhook")
	}
	isStripped := func(expr ast.Expr) bool {
		call, ok := expr.(*ast.CallExpr)
		if !ok || len(call.Args) != 0 {
			return false
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		return ok && sel.Sel.Name == "WithoutPassword"
	}

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "vendor" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}

		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}

		called := map[*ast.SelectorExpr]bool{}
		ast.Inspect(file, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.CallExpr:
				sel, ok := v.Fun.(*ast.SelectorExpr)
				if !ok || !isPublish(sel) {
					return true
				}
				called[sel] = true
				sites++
				if len(v.Args) == 0 || !isStripped(v.Args[len(v.Args)-1]) {
					t.Errorf("%s: the event payload must be a WithoutPassword() call", fset.Position(v.Pos()))
				}
			case *ast.SelectorExpr:
				// a publish method taken as a value would hide its payload from this check
				if isPublish(v) && !called[v] {
					t.Errorf("%s: call %s directly", fset.Position(v.Pos()), v.Sel.Name)
				}
			}
			return true
		})

		return nil
	})
	if err != nil {
		t.Fatalf("Could not walk the sources. err: %v", err)
	}

	if sites < 7 {
		t.Errorf("Wrong match. expect: at least 7 publish calls, got: %d", sites)
	}
}
