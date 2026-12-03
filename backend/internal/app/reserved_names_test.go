package app

import (
	"os"
	"regexp"
	"slices"
	"testing"
)

// The web app routes the first segment of an address to a page or to a
// space; the names it keeps for pages are the names no user or organization
// may take. The two lists must stay the same. The web app is not in the
// backend's own export, so the test runs only beside it.
func TestReservedNamesMatchTheWebRoutes(t *testing.T) {
	raw, err := os.ReadFile("../../../frontend/web/src/route.ts")
	if os.IsNotExist(err) {
		t.Skip("the web app is not beside this backend")
	}
	if err != nil {
		t.Fatal(err)
	}
	list := regexp.MustCompile(`const RESERVED = new Set\(\[([^\]]*)\]\)`).FindSubmatch(raw)
	if list == nil {
		t.Fatal("route.ts names no RESERVED set")
	}
	var web []string
	for _, name := range regexp.MustCompile(`'([a-z]+)'`).FindAllSubmatch(list[1], -1) {
		web = append(web, string(name[1]))
	}
	var server []string
	for name := range reservedUsernames {
		server = append(server, name)
	}
	slices.Sort(web)
	slices.Sort(server)
	if !slices.Equal(web, server) || !slices.Contains(server, "legal") {
		t.Fatalf("the web app reserves\n%v\nthe server reserves\n%v", web, server)
	}
}
