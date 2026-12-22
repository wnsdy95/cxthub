package federation

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// These are all the places that write a connection, with what each does to the
// evidence. A new one must be added here, and tested in saml_evidence_pg_test.go if it changes one.
func TestSAMLConnectionWriters(t *testing.T) {
	want := map[string]string{
		"ConfigureSAML":         "ends it",
		"ChangeSAMLSigning":     "SAMLSigningActions says",
		"CompleteSAML":          "keeps both revisions: it only records that the new key works",
		"PutSAMLConnection":     "stores what it is given",
		"ReplaceIdentitySecret": "keeps both revisions: it encrypts the same key again",
	}
	found := map[string]bool{}
	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		for _, decl := range file.Decls {
			f, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(f, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.SelectorExpr:
					found[f.Name.Name] = found[f.Name.Name] || n.Sel.Name == "PutSAMLConnection"
				case *ast.BasicLit:
					found[f.Name.Name] = found[f.Name.Name] || strings.Contains(n.Value, "UPDATE enterprise_saml_connections") || strings.Contains(n.Value, "INSERT INTO enterprise_saml_connections")
				}
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	maps.DeleteFunc(found, func(_ string, writes bool) bool { return !writes })
	if got, expected := slices.Sorted(maps.Keys(found)), slices.Sorted(maps.Keys(want)); !slices.Equal(got, expected) {
		t.Fatalf("a connection is written by %v, not %v: say here what the new one does to the evidence", got, expected)
	}
}
