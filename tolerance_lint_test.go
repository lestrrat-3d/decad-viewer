package viewer_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// toleranceArg is the position of the tolerance in require.InDelta and
// require.InEpsilon: (t, expected, actual, tolerance, ...).
const toleranceArg = 3

// literalTolerances returns one message per require.InDelta or
// require.InEpsilon call in file whose tolerance is not a function call or a
// selector. A literal, a unary or binary expression and a bare identifier all
// qualify: each can hold a number copied from a run instead of a bound derived
// from the computation.
func literalTolerances(fset *token.FileSet, file *ast.File) []string {
	var out []string
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || (sel.Sel.Name != "InDelta" && sel.Sel.Name != "InEpsilon") {
			return true
		}
		if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != "require" {
			return true
		}
		if len(call.Args) <= toleranceArg {
			return true
		}
		switch call.Args[toleranceArg].(type) {
		case *ast.CallExpr, *ast.SelectorExpr:
			return true
		}
		out = append(out, fmt.Sprintf("%s: require.%s tolerance must be a call or a selector",
			fset.Position(call.Pos()), sel.Sel.Name))
		return true
	})
	return out
}

// TestNoLiteralTolerances catches a tolerance pinned from an observed run,
// which differs between amd64 and arm64 because only arm64 fuses multiply-add.
func TestNoLiteralTolerances(t *testing.T) {
	var offences []string
	fset := token.NewFileSet()
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".worktrees", ".tmp", "_e2e", ".git":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		offences = append(offences, literalTolerances(fset, file)...)
		return nil
	})
	require.NoError(t, err)
	require.Empty(t, offences)
}

// TestLiteralToleranceDetector catches a detector that stops flagging the
// forms it exists to flag, or flags the forms it must allow.
func TestLiteralToleranceDetector(t *testing.T) {
	tests := []struct {
		name string
		arg  string
		bad  bool
	}{
		{"float literal", "1e-9", true},
		{"negative literal", "-1e-9", true},
		{"binary expression", "2 * 1e-9", true},
		{"bare identifier", "tol", true},
		{"call", "vtest.Bound(1, 2)", false},
		{"selector", "vol.Bound", false},
	}
	for _, tc := range tests {
		for _, fn := range []string{"InDelta", "InEpsilon"} {
			t.Run(tc.name+"/"+fn, func(t *testing.T) {
				src := "package p\nfunc f() { require." + fn + "(t, 1.0, 1.0, " + tc.arg + ") }\n"
				fset := token.NewFileSet()
				file, err := parser.ParseFile(fset, "p.go", src, 0)
				require.NoError(t, err)
				require.Equal(t, tc.bad, len(literalTolerances(fset, file)) == 1)
			})
		}
	}
}
