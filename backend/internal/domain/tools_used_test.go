package domain

import (
	"encoding/json"
	"testing"
)

func TestToolUseCountNamesServersAndSkillsOnly(t *testing.T) {
	count := NewToolUseCount()
	for _, raw := range []string{
		// Claude Code, and a server of one of its plugins, named as it is stored.
		`{"input":{"q":"a"},"kind":"tool_call","provider_tool_name":"mcp__tracker__search","tool_name":"mcp:tracker:search"}`,
		`{"input":{},"kind":"tool_call","provider_tool_name":"mcp__tracker__open","tool_name":"mcp:tracker:open"}`,
		`{"input":{},"kind":"tool_call","tool_name":"mcp:plugin_review_slack:send"}`,
		// Codex, whose tool can be recorded by its namespace and its name.
		`{"input":{},"kind":"tool_call","provider_tool_name":"mcp__docs.search","tool_name":"mcp:docs.search"}`,
		`{"input":{},"kind":"tool_call","provider_tool_name":"mcp__docs__.search","tool_name":"mcp:docs:.search"}`,
		`{"input":{"args":"-v","skill":"review:security"},"kind":"tool_call","provider_tool_name":"Skill","tool_name":"unknown:Skill"}`,
		`{"input":{"skill":"/review:security"},"kind":"tool_call","tool_name":"unknown:Skill"}`,
		`{"input":{"command":"pdf"},"kind":"tool_call","tool_name":"unknown:Skill"}`,
		// Nothing of these is a server or a skill.
		`{"input":{"skill":7},"kind":"tool_call","tool_name":"unknown:Skill"}`,
		`{"input":"pdf","kind":"tool_call","tool_name":"unknown:Skill"}`,
		`{"input":{"command":"ls"},"kind":"tool_call","tool_name":"shell"}`,
		`{"input":{"file_path":"a"},"kind":"tool_call","tool_name":"read_file"}`,
		`{"input":{},"kind":"tool_call","tool_name":"mcp:"}`,
		`{"call_id":"c","kind":"tool_result","output":"\"tool_call\" mcp:other:tool"}`,
		`{"blocks":[{"text":"tool_call","type":"tool_call"}],"kind":"message","tool_name":"mcp:other:tool"}`,
	} {
		if err := count.Add([]byte(raw)); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
	}
	got, _ := json.Marshal(count.Used())
	want := `{"mcp":[{"name":"docs","calls":2},{"name":"tracker","calls":2},{"name":"plugin_review_slack","calls":1}],` +
		`"skills":[{"name":"review:security","calls":2},{"name":"pdf","calls":1}],"next":-1}`
	if string(got) != want {
		t.Fatalf("used:\n%s\nwant\n%s", got, want)
	}
	if err := count.Add([]byte(`{"kind":"tool_call"`)); err == nil {
		t.Fatal("an event that is not JSON was counted")
	}
	if none, _ := json.Marshal(NewToolUseCount().Used()); string(none) != `{"mcp":[],"skills":[],"next":-1}` {
		t.Fatalf("nothing used: %s", none)
	}
}
