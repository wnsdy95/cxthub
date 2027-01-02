package domain

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

func readRetellingTest(t *testing.T, event string) Retelling {
	t.Helper()
	raw := []byte(event)
	retelling, err := ReadRetelling(raw, DocEventIndex{Length: len(raw), Hash: HashContent(raw)})
	if err != nil {
		t.Fatalf("%s: %v", event, err)
	}
	return retelling
}

// The name is what a report has of it: of the coding tool's own name, the
// server's and the tool's, joined in one of several ways. The server's is free.
func TestTheToolsThatAnswerWhatWasSaidAreKnownByTheirOwnNames(t *testing.T) {
	for name, records := range map[string]bool{
		"mcp:cxthub:session_read":                   true,
		"mcp:cxthub:session_search":                 true,
		"mcp:archive:session_summaries":             true,
		"mcp:archive:session_commit":                true,
		"mcp:archive:session_list":                  true,
		"mcp:session_read":                          true,
		"mcp:cxthub.session_read":                   true,
		"mcp:team:notes__session_read":              true,
		"mcp:claude_ai_cxthub:_session_read":        true,
		"mcp__cxthub__session_read":                 true,
		"mcp__claude_ai_cxthub___session_read":      true,
		"unknown:cxthub__session_read":              true,
		"unknown:mcp__cxthub.session_read":          true,
		"mcp:session_read:open":                     false,
		"mcp:cxthub:repository_list":                false,
		"mcp:cxthub:session_reader":                 false,
		"mcp:cxthub:my_session_read":                false,
		"mcp:cxthub:Session_Read":                   false,
		"mcp:session_read_server:pages.list_events": false,
		"shell": false,
	} {
		quoted, err := json.Marshal(name)
		if err != nil {
			t.Fatal(err)
		}
		want := CallsTool
		if records {
			want = CallsRecords
		}
		for _, event := range []string{
			`{"call_id":"a","input":{"tool_name":"session_read"},"kind":"tool_call","seq":0,"tool_name":` + string(quoted) + `}`,
			`{"call_id":"a","input":{},"kind":"tool_call","provider_tool_name":` + string(quoted) + `,"seq":0,"tool_name":"unknown:tool"}`,
		} {
			if got := readRetellingTest(t, event); got.Kind != want || got.Call == (RetellingCall{}) {
				t.Errorf("%s: %+v, want kind %d", event, got, want)
			}
		}
	}
}

// Codex can write an answer without the name of its tool. cxt then makes a call
// of it that names none, and what it answered can be what was said before.
func TestACallThatNamesNoToolIsNotTakenForAnother(t *testing.T) {
	for event, want := range map[string]RetellingKind{
		`{"call_id":"a","input":{},"kind":"tool_call","seq":0}`:                                                       CallsRecords,
		`{"call_id":"a","input":{},"kind":"tool_call","seq":0,"tool_name":""}`:                                        CallsRecords,
		`{"call_id":"a","input":{},"kind":"tool_call","seq":0,"tool_name":"unknown:"}`:                                CallsRecords,
		`{"call_id":"a","input":{},"kind":"tool_call","seq":0,"tool_name":"mcp:cxthub:"}`:                             CallsRecords,
		`{"call_id":"a","input":{},"kind":"tool_call","seq":0,"tool_name":"mcp__cxthub__"}`:                           CallsRecords,
		`{"call_id":"a","input":{},"kind":"tool_call","provider_tool_name":"cxthub.","seq":0,"tool_name":"unknown:"}`: CallsRecords,
		`{"call_id":"a","input":{},"kind":"tool_call","provider_tool_name":"Bash","seq":0,"tool_name":"unknown:"}`:    CallsTool,
		`{"call_id":"a","input":{},"kind":"tool_call","provider_tool_name":"","seq":0,"tool_name":"shell"}`:           CallsTool,
		`{"call_id":"a","input":{},"kind":"tool_call","seq":0,"tool_name":"unknown:open"}`:                            CallsTool,
	} {
		call := readRetellingTest(t, event)
		if call.Kind != want {
			t.Errorf("%s: %+v, want kind %d", event, call, want)
		}
		answer := readRetellingTest(t, `{"call_id":"a","kind":"tool_result","output":"The old plan.","seq":1}`)
		if retold := RetoldEvents([]EventRetelling{{0, call}, {1, answer}}); (len(retold) == 1) != (want == CallsRecords) {
			t.Errorf("%s: its answer is left out: %v", event, retold)
		}
	}
}

func TestAnAnswerIsKnownByItsCall(t *testing.T) {
	call := readRetellingTest(t, `{"call_id":"one","input":{},"kind":"tool_call","seq":0,"tool_name":"shell"}`)
	answer := readRetellingTest(t, `{"call_id":"one","kind":"tool_result","output":"{\"call_id\":\"two\",\"kind\":\"message\"}","seq":1}`)
	other := readRetellingTest(t, `{"call_id":"two","kind":"tool_result","output":{"call_id":"one"},"seq":2}`)
	if answer.Kind != AnswersCall || answer.Call != call.Call || other.Kind != AnswersCall || other.Call == call.Call {
		t.Errorf("a call %+v, its answer %+v, another one %+v", call, answer, other)
	}
	if nameless := readRetellingTest(t, `{"kind":"tool_result","output":"","seq":1}`); nameless != (Retelling{Kind: AnswersCall}) {
		t.Errorf("an answer to nothing: %+v", nameless)
	}
	if said := readRetellingTest(t, `{"blocks":[{"text":"a \"tool_result\" of session_read","type":"text"}],"kind":"message","role":"user","seq":1}`); said != (Retelling{}) {
		t.Errorf("a message: %+v", said)
	}
	if summary := readRetellingTest(t, `{"kind":"compaction","seq":1,"summary":"The old plan."}`); summary != (Retelling{Kind: RetellsBefore}) {
		t.Errorf("a summary: %+v", summary)
	}
	if escaped := readRetellingTest(t, `{"call_id":"one","kind":"tool_re\u0073ult","seq":1}`); escaped != answer {
		t.Errorf("an answer in escapes: %+v", escaped)
	}
	raw := []byte(`{"call_id":1,"kind":"tool_result","seq":1}`)
	for name, item := range map[string]DocEventIndex{"another event": {Length: len(raw), Hash: HashContent([]byte("another"))}, "a call that is no text": {Length: len(raw), Hash: HashContent(raw)}} {
		if _, err := ReadRetelling(raw, item); !errors.Is(err, ErrIntegrity) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAnAnswerThatCanHoldWhatWasSaidIsRetold(t *testing.T) {
	a, b := RetellingCall{1}, RetellingCall{2}
	at := func(events ...Retelling) (placed []EventRetelling) {
		for index, event := range events {
			placed = append(placed, EventRetelling{Event: 10 + 2*index, Retelling: event})
		}
		return placed
	}
	for name, test := range map[string]struct {
		events []EventRetelling
		retold []int
	}{
		"nothing":                       {},
		"a tool and its answer":         {at(Retelling{CallsTool, a}, Retelling{AnswersCall, a}), nil},
		"CXTHub's and its answer":       {at(Retelling{CallsRecords, a}, Retelling{AnswersCall, a}), []int{12}},
		"both, answered crosswise":      {at(Retelling{CallsTool, a}, Retelling{CallsRecords, b}, Retelling{AnswersCall, b}, Retelling{AnswersCall, a}), []int{14}},
		"a summary between":             {at(Retelling{CallsRecords, a}, Retelling{Kind: RetellsBefore}, Retelling{AnswersCall, a}), []int{12, 14}},
		"an answer without its call":    {at(Retelling{CallsTool, a}, Retelling{AnswersCall, b}), []int{12}},
		"an answer before its call":     {at(Retelling{AnswersCall, a}, Retelling{CallsTool, a}, Retelling{AnswersCall, a}), []int{10}},
		"a call and answer of no name":  {at(Retelling{Kind: CallsTool}, Retelling{Kind: AnswersCall}), []int{12}},
		"two answers to CXTHub's":       {at(Retelling{CallsRecords, a}, Retelling{AnswersCall, a}, Retelling{AnswersCall, a}), []int{12, 14}},
		"a name used by both, before":   {at(Retelling{CallsRecords, a}, Retelling{AnswersCall, a}, Retelling{CallsTool, a}, Retelling{AnswersCall, a}), []int{12, 16}},
		"a name used by both, and then": {at(Retelling{CallsTool, a}, Retelling{AnswersCall, a}, Retelling{CallsRecords, a}, Retelling{AnswersCall, a}), []int{12, 16}},
	} {
		if got := RetoldEvents(test.events); !reflect.DeepEqual(got, test.retold) {
			t.Errorf("%s: %v, want %v", name, got, test.retold)
		}
	}
}
