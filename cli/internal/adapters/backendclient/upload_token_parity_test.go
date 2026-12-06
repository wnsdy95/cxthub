//go:build monorepo

package backendclient

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/authcfg"
	"github.com/wnsdy95/cxthub-cli/internal/testutil"
)

// cxt sends an upload token with exactly the requests the server accepts it
// on: the two lists are kept apart, as the modules share no code, and this
// test fails when they differ.
func TestUploadTokenRoutesAreTheServers(t *testing.T) {
	raw, err := os.ReadFile(testutil.RepositoryPath(t, "backend", "internal", "adapters", "delivery", "http", "upload_token.go"))
	if err != nil {
		t.Fatal(err)
	}
	var server []string
	for _, match := range regexp.MustCompile(`"([A-Z]+ /api/v1/[^"]+)":\s+true`).FindAllSubmatch(raw, -1) {
		server = append(server, strings.Replace(string(match[1]), " /api/v1/", " /", 1))
	}
	raw, err = os.ReadFile("upload_token.go")
	if err != nil {
		t.Fatal(err)
	}
	var client []string
	for _, match := range regexp.MustCompile(`"([A-Z]+ /[^"]+)",`).FindAllSubmatch(raw, -1) {
		client = append(client, string(match[1]))
	}
	slices.Sort(server)
	slices.Sort(client)
	if len(server) == 0 || !slices.Equal(server, client) {
		t.Fatalf("the lists differ:\nserver %q\ncxt    %q", server, client)
	}
}

// The web tells people the header and the variable cxt reads.
func TestTheWebNamesTheUploadTokenHeaderAndVariable(t *testing.T) {
	raw, err := os.ReadFile(testutil.RepositoryPath(t, "frontend", "web", "src", "uploadTokens.ts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`UPLOAD_TOKEN_HEADER = '` + UploadTokenHeader + `'`, `UPLOAD_TOKEN_ENV = '` + authcfg.UploadTokenEnv + `'`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("frontend/web/src/uploadTokens.ts does not say %s", want)
		}
	}
}
