package http

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// anchoredEventsHTTPBackend answers what a caller may read and serves events
// by their place in the document, recording what it was asked for.
type anchoredEventsHTTPBackend struct {
	anchoredNoteHTTPBackend
	access    domain.AnchoredContentAccess
	accessErr error
	reads     []string
	readErr   error
	extra     int
	used      domain.ToolsUsed
	memory    *domain.ToolMemoryPlace
	memoryErr error
	// says is the text of an event of a user, by its place.
	says map[int]string
}

func (backend *anchoredEventsHTTPBackend) AnchoredToolMemory(_ context.Context, _ domain.ContentHash, provider domain.ProviderKind, id string) (*domain.ToolMemoryPlace, error) {
	backend.reads = append(backend.reads, strings.Join([]string{"memory", string(provider), id}, " "))
	return backend.memory, backend.memoryErr
}

func (backend *anchoredEventsHTTPBackend) AnchoredSessionContentAccess(context.Context, domain.ContentHash, domain.ProviderKind, string) (domain.AnchoredContentAccess, error) {
	return backend.access, backend.accessErr
}

func (backend *anchoredEventsHTTPBackend) ReadDocViewEvents(_ context.Context, _, hash domain.ContentHash, offset, limit int, view string) (domain.DocViewPage, error) {
	backend.reads = append(backend.reads, strings.Join([]string{"events", string(hash), view, itoa(offset), itoa(limit)}, " "))
	page := domain.DocViewPage{Hash: hash, Offset: offset, Total: backend.access.Events}
	// A reader that returns more than it was asked for must not widen what is answered.
	for index := offset; index < offset+limit+backend.extra && index < backend.access.Events; index++ {
		event := domain.DocViewEvent{Index: index, Event: domain.CIREvent{Kind: domain.EventMessage, Seq: index}}
		if text := backend.says[index]; text != "" {
			event.Event.Role, event.Event.Blocks = domain.RoleUser, []domain.ContentBlock{{Type: "text", Text: text}}
		}
		page.Events = append(page.Events, event)
	}
	return page, backend.readErr
}

func (backend *anchoredEventsHTTPBackend) ReadDocViewFragment(_ context.Context, _, hash domain.ContentHash, index, offset, budget int) (domain.DocViewFragment, error) {
	backend.reads = append(backend.reads, strings.Join([]string{"fragment", string(hash), itoa(index), itoa(offset), itoa(budget)}, " "))
	return domain.DocViewFragment{Index: index, Offset: offset, Next: -1, Total: 4, JSON: `"ok"`}, backend.readErr
}

func (backend *anchoredEventsHTTPBackend) ReadDocToolsUsed(_ context.Context, _, hash domain.ContentHash, offset, limit int) (domain.ToolsUsed, error) {
	backend.reads = append(backend.reads, strings.Join([]string{"tools", string(hash), itoa(offset), itoa(limit)}, " "))
	return backend.used, backend.readErr
}

func itoa(value int) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}

func anchoredEventsHTTPFixture(t *testing.T, role domain.MemberRole) (*anchoredEventsHTTPBackend, http.Handler, string) {
	t.Helper()
	backend := &anchoredEventsHTTPBackend{}
	backend.repo = domain.Repo{ID: domain.HashContent([]byte(t.Name())), RepositoryID: "ws_" + strings.Repeat("c", 32)}
	// Events 0-9 and 30-34 of a 40-event conversation are open to the caller.
	backend.access = domain.AnchoredContentAccess{Parts: []domain.AnchoredContentPart{{Doc: domain.HashContent([]byte("content")), Events: 40}}, Events: 40, Open: [][2]int{{0, 10}, {30, 35}}}
	identity := branchPullHTTPIdentity{repo: domain.Repository{ID: backend.repo.RepositoryID}, role: role}
	server := NewServer(backend, identity)
	server.documentViews = backend
	return backend, server.Handler(), "/api/v1/repos/" + string(backend.repo.ID) + "/anchored-sessions/claude/session-1"
}

func TestAnchoredSessionEventsStayInsideWhatTheCallerMayRead(t *testing.T) {
	doc := string(domain.HashContent([]byte("content")))
	for _, test := range []struct {
		name, query string
		status      int
		read        string
		first, last int
		next        int
	}{
		{"a page inside an open span", "?offset=0&limit=4", 200, "events " + doc + " all 0 4", 0, 3, 4},
		{"the default page is cut at the end of the span", "?offset=3", 200, "events " + doc + " all 3 7", 3, 9, -1},
		{"the last event of a span", "?offset=9&limit=20", 200, "events " + doc + " all 9 1", 9, 9, -1},
		{"the second open span", "?offset=30", 200, "events " + doc + " all 30 5", 30, 34, -1},
		{"one event in full", "?offset=31&view=raw", 200, "events " + doc + " raw 31 1", 31, 31, 32},
		{"an event that is not open", "?offset=10", 404, "", 0, 0, 0},
		{"between the spans", "?offset=20&limit=1", 404, "", 0, 0, 0},
		{"beyond the conversation", "?offset=40", 404, "", 0, 0, 0},
		{"no offset", "", 422, "", 0, 0, 0},
		{"a negative offset", "?offset=-1", 422, "", 0, 0, 0},
		{"a page larger than allowed", "?offset=0&limit=21", 422, "", 0, 0, 0},
		{"an empty page", "?offset=0&limit=0", 422, "", 0, 0, 0},
		{"another view", "?offset=0&view=chat", 422, "", 0, 0, 0},
		{"the visible projection", "?offset=0&view=all&view=raw", 422, "", 0, 0, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			backend, handler, base := anchoredEventsHTTPFixture(t, domain.RoleMember)
			// The reader offers two events more than asked; they must not be answered.
			backend.extra = 2
			response := bpHTTP(t, handler, http.MethodGet, base+"/events"+test.query, "", true)
			if response.Code != test.status {
				t.Fatalf("status=%d expected=%d: %s", response.Code, test.status, response.Body.String())
			}
			if test.status != 200 {
				if len(backend.reads) != 0 {
					t.Fatalf("a refused request read the document: %v", backend.reads)
				}
				return
			}
			if len(backend.reads) != 1 || backend.reads[0] != test.read {
				t.Fatalf("read = %v, want %q", backend.reads, test.read)
			}
			var page struct {
				Events []struct {
					Index int `json:"event_index"`
				} `json:"events"`
				Offset int `json:"offset"`
				Next   int `json:"next"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil || len(page.Events) != test.last-test.first+1 ||
				page.Events[0].Index != test.first || page.Events[len(page.Events)-1].Index != test.last || page.Next != test.next || page.Offset != test.first {
				t.Fatalf("answer: %s %v", response.Body.String(), err)
			}
			// The document's hash is the server's alone.
			if strings.Contains(response.Body.String(), doc) || strings.Contains(response.Body.String(), "sha256:") {
				t.Fatalf("the answer names the document: %s", response.Body.String())
			}
		})
	}
}

func TestAnchoredSessionEventFragmentsFollowTheSameRule(t *testing.T) {
	doc := string(domain.HashContent([]byte("content")))
	for _, test := range []struct {
		name, query string
		status      int
		read        string
	}{
		{"an open event", "?index=32&offset=8&budget=1024", 200, "fragment " + doc + " 32 8 1024"},
		{"the defaults", "?index=0", 200, "fragment " + doc + " 0 0 65536"},
		{"an event that is not open", "?index=10", 404, ""},
		{"no event named", "", 404, ""},
		{"a malformed number", "?index=one", 422, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			backend, handler, base := anchoredEventsHTTPFixture(t, domain.RoleMember)
			response := bpHTTP(t, handler, http.MethodGet, base+"/event-fragments"+test.query, "", true)
			if response.Code != test.status {
				t.Fatalf("status=%d expected=%d: %s", response.Code, test.status, response.Body.String())
			}
			if (test.read == "") != (len(backend.reads) == 0) || (test.read != "" && backend.reads[0] != test.read) {
				t.Fatalf("read = %v, want %q", backend.reads, test.read)
			}
		})
	}
}

// Of a memory of the tool that tells of what is not open, a page says that it
// is there, and nothing of what it says; its pieces are not given at all.
func TestAPageDoesNotSayWhatAWithheldMemoryTells(t *testing.T) {
	const secret = "the unpushed plan"
	memory := "This session is being continued from a previous conversation that ran out of context. " + secret
	get := func(access func(*domain.AnchoredContentAccess), path string) (int, string) {
		backend, handler, base := anchoredEventsHTTPFixture(t, domain.RoleMember)
		backend.says = map[int]string{4: memory, 32: memory, 33: "Go on."}
		access(&backend.access)
		response := bpHTTP(t, handler, http.MethodGet, base+path, "", true)
		return response.Code, response.Body.String()
	}
	// Everything before the first is open, and not everything before the second.
	withheld := func(access *domain.AnchoredContentAccess) { access.OpenTo, access.Withheld = 10, []int{32} }
	if code, body := get(withheld, "/events?offset=0"); code != 200 || !strings.Contains(body, secret) || strings.Contains(body, `"withheld"`) {
		t.Fatalf("a memory that is given: %d %s", code, body)
	}
	for _, view := range []string{"", "&view=raw"} {
		code, body := get(withheld, "/events?offset=32"+view)
		var page struct {
			Events []struct {
				Index    int  `json:"event_index"`
				Withheld bool `json:"withheld"`
				Seq      int  `json:"seq"`
				Compact  bool `json:"compact_summary"`
			} `json:"events"`
		}
		if err := json.Unmarshal([]byte(body), &page); code != 200 || err != nil || strings.Contains(body, "unpushed") {
			t.Fatalf("a withheld memory: %d %s %v", code, body, err)
		}
		first := page.Events[0]
		if first.Index != 32 || !first.Withheld || first.Seq != 32 || !first.Compact {
			t.Fatalf("what stands in its place: %s", body)
		}
		if view == "" && (len(page.Events) != 3 || page.Events[1].Withheld || !strings.Contains(body, "Go on.")) {
			t.Fatalf("what comes after it: %s", body)
		}
	}
	if code, body := get(withheld, "/event-fragments?index=32"); code != 404 {
		t.Fatalf("a piece of it: %d %s", code, body)
	}
	if code, _ := get(withheld, "/event-fragments?index=4"); code != 200 {
		t.Fatalf("a piece of a memory that is given: %d", code)
	}
	// One the index did not know of is known by how it begins.
	if code, body := get(func(access *domain.AnchoredContentAccess) { access.OpenTo = 10 }, "/events?offset=32"); code != 200 || strings.Contains(body, "unpushed") || !strings.Contains(body, `"withheld":true`) {
		t.Fatalf("a memory nobody had listed: %d %s", code, body)
	}
}

// Where the newest memory of the tool stands is asked of the session.
func TestTheToolMemoryOfASession(t *testing.T) {
	backend, handler, base := anchoredEventsHTTPFixture(t, domain.RoleViewer)
	written := time.Date(2031, 1, 2, 3, 4, 5, 0, time.UTC)
	backend.memory = &domain.ToolMemoryPlace{Event: 7, WrittenAt: &written}
	response := bpHTTP(t, handler, http.MethodGet, base+"/tool-memory", "", true)
	if response.Code != 200 || strings.TrimSpace(response.Body.String()) != `{"event":7,"written_at":"2031-01-02T03:04:05Z"}` || len(backend.reads) != 1 || backend.reads[0] != "memory claude session-1" {
		t.Fatalf("status %d, %s, asked %v", response.Code, response.Body.String(), backend.reads)
	}
	if response := bpHTTP(t, handler, http.MethodGet, base+"/tool-memory", "", false); response.Code != 401 {
		t.Fatalf("anonymous: %d", response.Code)
	}
	// That there is none is an answer, and not an error for the page that asks of every session.
	backend.memory = nil
	if response := bpHTTP(t, handler, http.MethodGet, base+"/tool-memory", "", true); response.Code != 200 || strings.TrimSpace(response.Body.String()) != "null" {
		t.Fatalf("none that the caller may read: %d %s", response.Code, response.Body.String())
	}
	backend.memoryErr = domain.ErrNotFound
	if response := bpHTTP(t, handler, http.MethodGet, base+"/tool-memory", "", true); response.Code != 404 {
		t.Fatalf("no such session: %d", response.Code)
	}
}

func TestAnchoredSessionEventsNeedAViewerAndASessionTheyMayRead(t *testing.T) {
	for _, path := range []string{"/events?offset=0", "/event-fragments?index=0", "/tools?offset=0&end=5"} {
		for _, test := range []struct {
			name   string
			role   domain.MemberRole
			authed bool
			access error
			read   error
			status int
		}{
			{"anonymous", domain.RoleOwner, false, nil, nil, 401},
			{"viewer", domain.RoleViewer, true, nil, nil, 200},
			{"member", domain.RoleMember, true, nil, nil, 200},
			{"a session nothing is open of", domain.RoleMember, true, domain.ErrNotFound, nil, 404},
			{"a malformed identifier", domain.RoleMember, true, domain.ErrValidation, nil, 422},
			{"a document that is not ready", domain.RoleMember, true, nil, domain.ErrDocRangeIndexUnavailable, 503},
		} {
			t.Run(path+"/"+test.name, func(t *testing.T) {
				backend, handler, base := anchoredEventsHTTPFixture(t, test.role)
				backend.accessErr, backend.readErr = test.access, test.read
				response := bpHTTP(t, handler, http.MethodGet, base+path, "", test.authed)
				if response.Code != test.status {
					t.Fatalf("status=%d expected=%d: %s", response.Code, test.status, response.Body.String())
				}
				if (test.status == 200 || test.read != nil) != (len(backend.reads) == 1) {
					t.Fatalf("document reads: %v", backend.reads)
				}
			})
		}
	}
}

// A conversation kept in several documents: a page and a fragment are read
// from the document that holds the event asked for, at its place within that
// document, and answered by its place in the conversation. A page ends where
// its document ends; the next page goes on in the next one.
func TestAnchoredSessionEventsAreReadFromTheDocumentThatHoldsThem(t *testing.T) {
	first, second, third := string(domain.HashContent([]byte("first"))), string(domain.HashContent([]byte("second"))), string(domain.HashContent([]byte("third")))
	// Events 0-5, 6-19 and 20-39 of a 40-event conversation; 0-9 and 30-34 are open.
	parts := []domain.AnchoredContentPart{{Doc: domain.ContentHash(first), Events: 6}, {Doc: domain.ContentHash(second), Events: 14}, {Doc: domain.ContentHash(third), Events: 20}}
	for _, test := range []struct {
		name, query string
		read        string
		first, last int
		next        int
	}{
		{"a page inside the first document", "?offset=0&limit=4", "events " + first + " all 0 4", 0, 3, 4},
		{"a page is cut at the end of its document", "?offset=3", "events " + first + " all 3 3", 3, 5, 6},
		{"the last event of a document", "?offset=5&limit=20", "events " + first + " all 5 1", 5, 5, 6},
		{"the first event of the next document, to the end of the span", "?offset=6", "events " + second + " all 0 4", 6, 9, -1},
		{"the last event of a span inside a document", "?offset=9&limit=20", "events " + second + " all 3 1", 9, 9, -1},
		{"the second open span, in the third document", "?offset=30", "events " + third + " all 10 5", 30, 34, -1},
		{"one event in full", "?offset=31&view=raw", "events " + third + " raw 11 1", 31, 31, 32},
	} {
		t.Run(test.name, func(t *testing.T) {
			backend, handler, base := anchoredEventsHTTPFixture(t, domain.RoleMember)
			backend.access.Parts = parts
			// The reader offers two events more than asked; they must not be answered.
			backend.extra = 2
			response := bpHTTP(t, handler, http.MethodGet, base+"/events"+test.query, "", true)
			if response.Code != 200 || len(backend.reads) != 1 || backend.reads[0] != test.read {
				t.Fatalf("status=%d read=%v want %q: %s", response.Code, backend.reads, test.read, response.Body.String())
			}
			var page struct {
				Events []struct {
					Index int `json:"event_index"`
				} `json:"events"`
				Offset int `json:"offset"`
				Next   int `json:"next"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil || len(page.Events) != test.last-test.first+1 ||
				page.Events[0].Index != test.first || page.Events[len(page.Events)-1].Index != test.last || page.Next != test.next || page.Offset != test.first {
				t.Fatalf("answer: %s %v", response.Body.String(), err)
			}
			if strings.Contains(response.Body.String(), "sha256:") {
				t.Fatalf("the answer names a document: %s", response.Body.String())
			}
		})
	}
	for _, test := range []struct {
		name, query, read string
		index             int
	}{
		{"a fragment of an event in the first document", "?index=2&offset=8&budget=1024", "fragment " + first + " 2 8 1024", 2},
		{"a fragment of the first event of the second document", "?index=6", "fragment " + second + " 0 0 65536", 6},
		{"a fragment of an event in the third document", "?index=32&offset=1", "fragment " + third + " 12 1 65536", 32},
	} {
		t.Run(test.name, func(t *testing.T) {
			backend, handler, base := anchoredEventsHTTPFixture(t, domain.RoleMember)
			backend.access.Parts = parts
			response := bpHTTP(t, handler, http.MethodGet, base+"/event-fragments"+test.query, "", true)
			var answer struct {
				Index int `json:"event_index"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &answer); response.Code != 200 || err != nil || answer.Index != test.index || len(backend.reads) != 1 || backend.reads[0] != test.read {
				t.Fatalf("status=%d read=%v want %q: %s %v", response.Code, backend.reads, test.read, response.Body.String(), err)
			}
		})
	}
	// A conversation whose documents do not hold an open event is not read.
	backend, handler, base := anchoredEventsHTTPFixture(t, domain.RoleMember)
	backend.access.Parts = parts[:1]
	for _, path := range []string{"/events?offset=8", "/event-fragments?index=8", "/tools?offset=8&end=9"} {
		if response := bpHTTP(t, handler, http.MethodGet, base+path, "", true); response.Code != 404 || len(backend.reads) != 0 {
			t.Fatalf("%s: status=%d reads=%v", path, response.Code, backend.reads)
		}
	}
}

// What a part of a conversation used is counted from the events the caller
// may read of it, one document after another, and named to nobody else.
func TestAnchoredSessionToolsAreCountedWhereTheCallerMayRead(t *testing.T) {
	first, second := string(domain.HashContent([]byte("first"))), string(domain.HashContent([]byte("second")))
	for _, test := range []struct {
		name, query string
		readerNext  int
		status      int
		read        string
		next        int
	}{
		{"a part inside the first document", "?offset=1&end=4", -1, 200, "tools " + first + " 1 3", -1},
		{"a part that goes on in the second document", "?offset=1&end=9", -1, 200, "tools " + first + " 1 5", 6},
		{"its rest", "?offset=6&end=9", -1, 200, "tools " + second + " 0 3", -1},
		{"a count that stopped before its last event", "?offset=6&end=9", 2, 200, "tools " + second + " 0 3", 8},
		{"a part open as far as event 9 only", "?offset=7&end=20", -1, 200, "tools " + second + " 1 3", -1},
		{"a part that is not open", "?offset=10&end=20", -1, 404, "", 0},
		{"no end", "?offset=0", -1, 422, "", 0},
		{"an end before the start", "?offset=4&end=4", -1, 422, "", 0},
		{"a negative offset", "?offset=-1&end=4", -1, 422, "", 0},
		{"two ends", "?offset=0&end=4&end=5", -1, 422, "", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			backend, handler, base := anchoredEventsHTTPFixture(t, domain.RoleViewer)
			backend.access.Parts = []domain.AnchoredContentPart{{Doc: domain.ContentHash(first), Events: 6}, {Doc: domain.ContentHash(second), Events: 34}}
			backend.used = domain.ToolsUsed{MCP: []domain.ToolUse{{Name: "tracker", Calls: 2}}, Skills: []domain.ToolUse{}, Next: test.readerNext}
			response := bpHTTP(t, handler, http.MethodGet, base+"/tools"+test.query, "", true)
			if response.Code != test.status {
				t.Fatalf("status=%d expected=%d: %s", response.Code, test.status, response.Body.String())
			}
			if test.status != 200 {
				if len(backend.reads) != 0 || strings.Contains(response.Body.String(), "tracker") {
					t.Fatalf("a refused request read the document: %v %s", backend.reads, response.Body.String())
				}
				return
			}
			if len(backend.reads) != 1 || backend.reads[0] != test.read {
				t.Fatalf("read = %v, want %q", backend.reads, test.read)
			}
			if want := `{"mcp":[{"name":"tracker","calls":2}],"skills":[],"next":` + itoa(test.next) + "}"; strings.TrimSpace(response.Body.String()) != want {
				t.Fatalf("answer: %s, want %s", response.Body.String(), want)
			}
		})
	}
}
