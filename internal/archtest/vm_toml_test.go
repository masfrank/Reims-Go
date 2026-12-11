package archtest

import (
	"go/ast"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

// TestNeverWriteVMTomlDirectly enforces that upstream-managed vm.toml files are
// written exclusively through `reims-ctl set`, never directly mutated by host
// Go code.
func TestNeverWriteVMTomlDirectly(t *testing.T) {
	for _, s := range sources(t) {
		if s.isTest() || isGeneratedGoSource(s) {
			continue
		}
		vmTomlVars := collectVMTomlPathVars(s.file)
		ast.Inspect(s.file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			if !isFileWriteCall(call) {
				return true
			}
			if exprReferencesVMToml(call.Args[0], vmTomlVars) {
				pos := fileSet.Position(call.Pos())
				t.Errorf("%s:%d: direct write to vm.toml is forbidden; mutate upstream VM config through `reims-ctl set`", s.rel, pos.Line)
			}
			return true
		})
	}
}

func collectVMTomlPathVars(f *ast.File) map[string]bool {
	vars := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.AssignStmt:
			for i, rhs := range node.Rhs {
				if i >= len(node.Lhs) {
					break
				}
				if id, ok := node.Lhs[i].(*ast.Ident); ok && exprReferencesVMToml(rhs, vars) {
					vars[id.Name] = true
				}
			}
		case *ast.ValueSpec:
			for i, val := range node.Values {
				if i >= len(node.Names) {
					break
				}
				if exprReferencesVMToml(val, vars) {
					vars[node.Names[i].Name] = true
				}
			}
		}
		return true
	})
	return vars
}

func exprReferencesVMToml(expr ast.Expr, vars map[string]bool) bool {
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		if found {
			return false
		}
		switch v := n.(type) {
		case *ast.BasicLit:
			if v.Kind == token.STRING {
				if unq, err := strconv.Unquote(v.Value); err == nil {
					if strings.EqualFold(unq, "vm.toml") || strings.HasSuffix(strings.ToLower(unq), "/vm.toml") || strings.HasSuffix(strings.ToLower(unq), `\vm.toml`) {
						found = true
					}
				}
			}
		case *ast.Ident:
			if vars[v.Name] {
				found = true
			}
		}
		return !found
	})
	return found
}

func isFileWriteCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok {
		return false
	}
	switch pkg.Name + "." + sel.Sel.Name {
	case "os.WriteFile", "os.Create", "atomicfile.Write", "atomicfile.WriteJSON", "pkgatomic.Write", "pkgatomic.WriteJSON":
		return true
	case "os.OpenFile":
		if len(call.Args) < 2 {
			return false
		}
		return exprHasWriteFlag(call.Args[1])
	}
	return false
}

func exprHasWriteFlag(expr ast.Expr) bool {
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			switch sel.Sel.Name {
			case "O_WRONLY", "O_RDWR", "O_CREATE", "O_TRUNC", "O_APPEND":
				found = true
			}
		}
		return !found
	})
	return found
}
