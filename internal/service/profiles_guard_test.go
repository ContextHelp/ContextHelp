package service

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// The profile section reloads: request code reads it from the config
// snapshot (Service.profileSection), never from a config value held
// since start, which would keep serving the profiles of the start.
// Guard: no X.Cfg.Profile / X.Config.Profile / cfg.Profile selector in
// the service and server packages outside tests, but in
// profileSection itself (its fallback for a service built without a
// snapshot).
func TestProfileReadsUseSnapshot(t *testing.T) {
	for _, root := range []string{".", filepath.Join("..", "server")} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(f, func(n ast.Node) bool {
				if fn, ok := n.(*ast.FuncDecl); ok && fn.Name.Name == "profileSection" {
					return false
				}
				sel, ok := n.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Profile" || !heldConfig(sel.X) {
					return true
				}
				t.Errorf("%s: reads the profile section from a held config; read Service.profileSection (the snapshot)",
					fset.Position(sel.Pos()))
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// heldConfig reports whether x names a config held past one request:
// a Cfg or Config field, or a variable named cfg.
func heldConfig(x ast.Expr) bool {
	switch e := x.(type) {
	case *ast.SelectorExpr:
		return e.Sel.Name == "Cfg" || e.Sel.Name == "Config"
	case *ast.Ident:
		return e.Name == "cfg"
	}
	return false
}
