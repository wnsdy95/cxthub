package http

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// The marks of what is open of a session, as JSON names. Only the session's
// uploader is given them, and only in the list of sessions.
var ownOpenMarks = []string{`"open"`, `"open_part"`, `"opens_unstored"`, `"open_by"`, `"held_turns"`, `"held_from"`}

// The uploader's list of sessions says what of each is open to the team. No
// answer another member gets carries those marks: not the list, the session,
// a commit's segments, the summaries, the calls or the search.
func TestOwnOpenMarksReachOnlyTheUploader(t *testing.T) {
	f := newTokenActivityFixture(t)
	repo := f.repos["joined"]
	base := f.server.URL + "/api/v1/repos/" + string(repo)
	// answer reads a path as a viewer; read also wants it to succeed.
	answer := func(viewer, path string) (int, string) {
		t.Helper()
		request, err := http.NewRequest(http.MethodGet, base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer "+f.tokens[viewer])
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		raw, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		return response.StatusCode, string(raw)
	}
	read := func(viewer, path string) string {
		t.Helper()
		status, body := answer(viewer, path)
		if status != http.StatusOK {
			t.Fatalf("%s %s: %d %s", viewer, path, status, body)
		}
		return body
	}

	type listed struct {
		SessionID string `json:"session_id"`
		Shared    bool   `json:"shared"`
		Commits   []struct {
			Open          *bool `json:"open"`
			OpensUnstored bool  `json:"opens_unstored"`
		} `json:"commits"`
		Uncommitted *struct {
			Open      string `json:"open"`
			HeldTurns int    `json:"held_turns"`
			HeldFrom  string `json:"held_from"`
			OpenBy    *struct {
				Kind string `json:"kind"`
			} `json:"open_by"`
		} `json:"uncommitted"`
	}
	var own []listed
	if err := json.Unmarshal([]byte(read("profile", "/anchored-sessions")), &own); err != nil {
		t.Fatal(err)
	}
	byID := map[string]listed{}
	for _, summary := range own {
		byID[summary.SessionID] = summary
	}
	// A session whose segment is open, one nothing of is open, and one whose
	// part after its last commit is open up to its second turn.
	if full := byID["joined-full"]; full.Shared || len(full.Commits) != 1 || full.Commits[0].Open == nil || !*full.Commits[0].Open || full.Commits[0].OpensUnstored {
		t.Fatalf("the uploader's open session: %+v", full)
	}
	if closed := byID["joined-unpublished"]; len(closed.Commits) != 1 || closed.Commits[0].Open == nil || *closed.Commits[0].Open {
		t.Fatalf("the uploader's session nothing of is open: %+v", closed)
	}
	partial := byID["joined-partial"].Uncommitted
	if partial == nil || partial.Open != "partial" || partial.HeldTurns != 1 || partial.HeldFrom == "" || partial.OpenBy == nil || partial.OpenBy.Kind != "commit" {
		t.Fatalf("the uploader's part open in part: %+v", partial)
	}

	// Another member reads what is open of the same sessions, without a mark.
	var shared []listed
	list := read("collaborator", "/anchored-sessions")
	if err := json.Unmarshal([]byte(list), &shared); err != nil {
		t.Fatal(err)
	}
	if len(shared) == 0 {
		t.Fatal("another member is listed nothing")
	}
	sha := strings.Repeat("a", 40)
	status, calls := answer("collaborator", "/anchored-sessions/claude/joined-partial/calls")
	if status != http.StatusNotFound {
		t.Fatalf("another member's read of the calls: %d %s", status, calls)
	}
	for path, body := range map[string]string{
		"/anchored-sessions":                       list,
		"/anchored-sessions/claude/joined-partial": read("collaborator", "/anchored-sessions/claude/joined-partial"),
		"/anchored-sessions/claude/joined-full":    read("collaborator", "/anchored-sessions/claude/joined-full"),
		// The calls are the uploader's alone: another member is answered that there are none to read.
		"/anchored-sessions/claude/joined-partial/calls": calls,
		"/anchored-commits/" + sha:                       read("collaborator", "/anchored-commits/"+sha),
		"/anchored-commits/" + sha + "/summaries":        read("collaborator", "/anchored-commits/"+sha+"/summaries"),
		"/anchored-search?q=synthetic":                   read("collaborator", "/anchored-search?q=synthetic"),
	} {
		for _, mark := range ownOpenMarks {
			if strings.Contains(body, mark) {
				t.Errorf("another member is told %s by %s: %s", mark, path, body)
			}
		}
	}
	for _, summary := range shared {
		if !summary.Shared {
			t.Errorf("another member's list holds a session as their own: %+v", summary)
		}
	}
}
