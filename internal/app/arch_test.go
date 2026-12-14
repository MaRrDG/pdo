package app_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestArchitecture: only internal/app (and the composition root cmd/pdo) may
// import the store; agents import neither store nor app.
func TestArchitecture(t *testing.T) {
	root := filepath.Join("..", "..")
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() && (info.Name() == ".git" || info.Name() == "docs") {
			return filepath.SkipDir
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		dir := filepath.ToSlash(filepath.Dir(path))
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if p == "pdo/internal/store" && !strings.HasSuffix(dir, "internal/app") && !strings.HasSuffix(dir, "cmd/pdo") {
				t.Errorf("%s imports the store; only internal/app may", path)
			}
			if strings.HasSuffix(dir, "internal/agents") && (p == "pdo/internal/store" || p == "pdo/internal/app") {
				t.Errorf("%s: agents must not import %s", path, p)
			}
			if strings.HasSuffix(dir, "internal/domain") && strings.HasPrefix(p, "pdo/") {
				t.Errorf("%s: domain must stay pure, imports %s", path, p)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
