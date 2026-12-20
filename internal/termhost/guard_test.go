package termhost

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestConfigureOnALiveHostPanics (#348): a Host built with Live reads its
// settings from Live at every use, so Configure could change nothing; it
// used to return quietly, and a front end that called Configure(true, ...)
// on such a Host to ask for a dry run got a real run. It is a programming
// error now, caught the first time any test reaches it.
func TestConfigureOnALiveHostPanics(t *testing.T) {
	h := New(Options{Live: func() Settings { return Settings{} }})
	defer func() {
		if recover() == nil {
			t.Error("Configure(true, ...) on a Live Host returned quietly, and the Host is still a real run")
		}
		if h.DryRun() {
			t.Error("the Live Host's dry run moved without its Live func")
		}
	}()
	h.Configure(true, "")
}

// setAskpassCalls lists the calls of a method named SetAskpass in the
// non-test Go files under root, as "file:line".
func setAskpassCalls(t *testing.T, root string) []string {
	t.Helper()
	var calls []string
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok {
				if s, ok := c.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == "SetAskpass" {
					rel, _ := filepath.Rel(root, path)
					calls = append(calls, rel+":"+itoa(fset.Position(c.Pos()).Line))
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return calls
}

func itoa(n int) string {
	var b []byte
	for {
		b = append([]byte{byte('0' + n%10)}, b...)
		if n /= 10; n == 0 {
			return string(b)
		}
	}
}

// TestSetAskpassIsForTestsOnly (#348): SetAskpass wires any wrapper path as
// SUDO_ASKPASS for the sudo steps, any directory first on their PATH and
// <dir>/sudo as the AUR helper's --sudo, with no server behind them. It is
// exported only because internal/tui's tests need it, so no product file may
// call it: only StartAskpass wires a real server's files.
func TestSetAskpassIsForTestsOnly(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("module root not at %s: %v", root, err)
	}
	if calls := setAskpassCalls(t, root); len(calls) != 0 {
		t.Errorf("product code calls Host.SetAskpass, a test seam: %v", calls)
	}

	// The scan itself: a planted call is found, a test file's is not.
	dir := t.TempDir()
	for name, src := range map[string]string{
		"x.go":      "package x\nfunc f(h interface{ SetAskpass(a, b string) }) {\n\th.SetAskpass(\"/w\", \"/d\")\n}\n",
		"x_test.go": "package x\nfunc g(h interface{ SetAskpass(a, b string) }) { h.SetAskpass(\"\", \"\") }\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := setAskpassCalls(t, dir); len(got) != 1 || got[0] != "x.go:3" {
		t.Fatalf("the scan found %v in the planted tree, want [x.go:3]", got)
	}
}
