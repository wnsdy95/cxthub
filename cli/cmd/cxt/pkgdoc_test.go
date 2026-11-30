package main

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// staleDocTerms are words that once described cxt and no longer do. A package
// comment that uses one says something that is not true any more.
var staleDocTerms = regexp.MustCompile(`composition root|RemoteSync|cxt_team_|scaffold|driven\(outbound\)|\(serve\)|` +
	// Commands of the removed capture approach.
	`\bcxt (?:save|load|memorize|capture|sync|repair|checkout|stash|fsck|serve|status|commit|branch|tag|mcp|pull|claude|codex)\b`)

// Each package of the module has one package comment, in one file, which
// starts the way go doc expects and says nothing stale. Its first sentence is
// what pkg.go.dev lists for the package.
func TestPackageComments(t *testing.T) {
	root := filepath.Join("..", "..") // the module root, in the monorepo and in the CLI repository
	byDir := map[string][]string{}
	names := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && (d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ParseComments|parser.PackageClauseOnly)
		if err != nil {
			return err
		}
		dir := filepath.Dir(path)
		names[dir] = file.Name.Name
		if file.Doc != nil {
			byDir[dir] = append(byDir[dir], filepath.Base(path))
			text := file.Doc.Text()
			want := "Package " + file.Name.Name + " "
			if file.Name.Name == "main" {
				want = "Cxt "
			}
			if !strings.HasPrefix(text, want) {
				t.Errorf("%s: the package comment starts %q, not %q", path, firstLine(text), want)
			}
			if m := staleDocTerms.FindString(text); m != "" {
				t.Errorf("%s: the package comment says %q, which is no longer true", path, m)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(names) < 20 {
		t.Fatalf("found %d packages under %s; the walk is broken", len(names), root)
	}
	for dir := range names {
		if files := byDir[dir]; len(files) != 1 {
			t.Errorf("%s: %d files carry the package comment %v; keep it in one (doc.go) and make the others plain comments", dir, len(files), files)
		}
	}
	if _, err := os.Stat("doc.go"); err != nil {
		t.Errorf("cmd/cxt has no doc.go: %v", err)
	}
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}
