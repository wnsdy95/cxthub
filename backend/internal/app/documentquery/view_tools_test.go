package documentquery_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func toolsUsed(test *testing.T, used domain.ToolsUsed) string {
	test.Helper()
	raw, err := json.Marshal(used)
	if err != nil {
		test.Fatal(err)
	}
	return string(raw)
}

// What a stretch of a document used is counted from its events, all of them
// and no other, however few bytes one count may go through.
func TestToolsUsedAreCountedOverTheEventsAskedFor(test *testing.T) {
	events := []string{
		`{"call_id":"c0","input":{},"kind":"tool_call","provider_tool_name":"mcp__before__run","seq":0,"tool_name":"mcp:before:run"}`,
		viewMessage("user", 10, 40),
		`{"call_id":"c1","input":{"q":"x"},"kind":"tool_call","provider_tool_name":"mcp__tracker__search","seq":20,"tool_name":"mcp:tracker:search"}`,
		`{"call_id":"c1","kind":"tool_result","output":"mcp:other:tool","seq":30}`,
		`{"call_id":"c2","input":{"skill":"review:security"},"kind":"tool_call","provider_tool_name":"Skill","seq":40,"tool_name":"unknown:Skill"}`,
		`{"call_id":"c3","input":{"command":"ls"},"kind":"tool_call","provider_tool_name":"Bash","seq":50,"tool_name":"shell"}`,
		`{"call_id":"c4","input":{"q":"y"},"kind":"tool_call","provider_tool_name":"mcp__tracker__search","seq":60,"tool_name":"mcp:tracker:search"}`,
		`{"call_id":"c5","input":{},"kind":"tool_call","provider_tool_name":"mcp__after__run","seq":70,"tool_name":"mcp:after:run"}`,
	}
	fixture := eventPrefixWithJSON(test, events)
	hash, ctx := fixture.document.document.Hash, context.Background()
	for _, chunked := range []bool{false, true} {
		fixture.legacy.chunked = chunked
		queries := fixture.viewQueries(&viewResources{})
		whole, err := queries.ReadDocToolsUsed(ctx, fixture.repo, hash, 1, 6)
		if want := `{"mcp":[{"name":"tracker","calls":2}],"skills":[{"name":"review:security","calls":1}],"next":-1}`; err != nil || toolsUsed(test, whole) != want {
			test.Fatalf("used: %s %v, want %s", toolsUsed(test, whole), err, want)
		}
		// A range past the end of the document stops there.
		if rest, err := queries.ReadDocToolsUsed(ctx, fixture.repo, hash, 7, 1<<62); err != nil || toolsUsed(test, rest) != `{"mcp":[{"name":"after","calls":1}],"skills":[],"next":-1}` {
			test.Fatalf("the last event: %s %v", toolsUsed(test, rest), err)
		}
		// In small reads the same calls are counted, each once.
		calls, reads := map[string]int{}, 0
		for next := 1; next >= 0; reads++ {
			part, err := queries.ReadDocToolsUsedWithin(ctx, fixture.repo, hash, next, 7-next, len(events[2])+1)
			if err != nil || (part.Next >= 0 && part.Next <= next) {
				test.Fatalf("a read at %d: %+v %v", next, part, err)
			}
			for _, use := range append(part.MCP, part.Skills...) {
				calls[use.Name] += use.Calls
			}
			next = part.Next
		}
		if reads < 3 || len(calls) != 2 || calls["tracker"] != 2 || calls["review:security"] != 1 {
			test.Fatalf("%d reads counted %v", reads, calls)
		}
	}
	for _, bad := range [][2]int{{-1, 1}, {0, 0}, {len(events), 1}} {
		if _, err := fixture.viewQueries(&viewResources{}).ReadDocToolsUsed(ctx, fixture.repo, hash, bad[0], bad[1]); !errors.Is(err, domain.ErrValidation) {
			test.Errorf("range %v: %v", bad, err)
		}
	}
}

// A count is admitted as a page of events is: as bulk work it would take from
// the pages of a conversation what they do not wait for.
func TestToolsUsedAreCountedBesideThePages(test *testing.T) {
	fixture := eventPrefix(test)
	resources := &viewResources{}
	if _, err := fixture.viewQueries(resources).ReadDocToolsUsed(context.Background(), fixture.repo, fixture.document.document.Hash, 0, 5); err != nil || resources.interactive != 1 || resources.bulk != 0 || resources.released != 1 {
		test.Fatalf("admitted: %v %+v", err, resources)
	}
	busy := errors.New("synthetic: too many readers")
	if _, err := fixture.viewQueries(&viewResources{refuse: busy}).ReadDocToolsUsed(context.Background(), fixture.repo, fixture.document.document.Hash, 0, 5); !errors.Is(err, busy) {
		test.Fatalf("refused admission: %v", err)
	}
}
