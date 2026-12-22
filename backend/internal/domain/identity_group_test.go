package domain

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func groupTestUser(n int) string { return fmt.Sprintf("scimu_%032x", n) }

func groupTestPatch(t *testing.T, operations string) []SCIMPatchOperation {
	t.Helper()
	ops, err := ParseSCIMGroupPatch([]byte(`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":` + operations + `}`))
	if err != nil {
		t.Fatal(err)
	}
	return ops
}

// A POST or PUT body names the group and its members, sorted and once each.
// What the provider left out is told apart from an empty list. A group as a
// member, or a value that is no provisioned identity's ID, is refused.
func TestParseSCIMGroup(t *testing.T) {
	a, b := groupTestUser(1), groupTestUser(2)
	in, err := ParseSCIMGroup([]byte(`{"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"],"id":"ignored","DisplayName":"Engineering","externalId":"8aa1",
		"members":[{"value":"` + b + `","display":"b@example.test"},{"value":"` + a + `","type":"User"},{"value":"` + b + `"}],"urn:example:extension":{"x":1}}`))
	if err != nil || in.DisplayName != "Engineering" || in.ExternalID == nil || *in.ExternalID != "8aa1" || !slices.Equal(in.Members, []string{a, b}) {
		t.Fatalf("%+v %v", in, err)
	}
	if in, err = ParseSCIMGroup([]byte(`{"displayName":"Engineering"}`)); err != nil || in.Members != nil || in.ExternalID != nil {
		t.Fatalf("what is left out: %+v %v", in, err)
	}
	old := IdentityGroup{DisplayName: "Eng", SourceID: "x", Members: []string{a}}
	if got := in.Apply(old); got.DisplayName != "Engineering" || got.SourceID != "x" || !slices.Equal(got.Members, []string{a}) {
		t.Fatalf("a rename changed more than the name: %+v", got)
	}
	for _, none := range []string{`[]`, `null`} {
		if in, err = ParseSCIMGroup([]byte(`{"displayName":"E","members":` + none + `}`)); err != nil || in.Members == nil || len(in.Apply(old).Members) != 0 {
			t.Fatalf("members %s: %+v %v", none, in, err)
		}
	}
	var many []string
	for i := 0; i <= SCIMMaxGroupMembers; i++ {
		many = append(many, `{"value":"`+groupTestUser(i)+`"}`)
	}
	for name, body := range map[string]string{
		"no name":            `{"members":[]}`,
		"a blank name":       `{"displayName":"  "}`,
		"a control":          `{"displayName":"a\u0007"}`,
		"a long name":        `{"displayName":"` + strings.Repeat("a", 257) + `"}`,
		"another schema":     `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"displayName":"E"}`,
		"a group as member":  `{"displayName":"E","members":[{"value":"` + a + `","type":"Group"}]}`,
		"a group's ID":       `{"displayName":"E","members":[{"value":"idgrp_` + strings.Repeat("0", 32) + `"}]}`,
		"an e-mail":          `{"displayName":"E","members":[{"value":"ada@example.test"}]}`,
		"names only":         `{"displayName":"E","members":["` + a + `"]}`,
		"too many members":   `{"displayName":"E","members":[` + strings.Join(many, ",") + `]}`,
		"a spaced reference": `{"displayName":"E","externalId":" x"}`,
	} {
		_, err := ParseSCIMGroup([]byte(body))
		if err == nil {
			t.Fatalf("%s was accepted", name)
		}
		scimTestError(t, err, "invalidValue")
	}
	if _, err := ParseSCIMGroup([]byte(`{"displayName":"E","members":[` + strings.Join(many[1:], ",") + `]}`)); err != nil {
		t.Fatalf("a full group: %v", err)
	}
}

// The operations Okta and Entra send, and the ones RFC 7644 defines, applied
// all or none, without touching the group they start from.
func TestApplySCIMGroupPatch(t *testing.T) {
	a, b, c := groupTestUser(1), groupTestUser(2), groupTestUser(3)
	old := IdentityGroup{DisplayName: "Eng", SourceID: "ext", Members: []string{a, b}}
	for name, tc := range map[string]struct {
		ops     string
		members []string
		name    string
	}{
		"Okta adds":                    {`[{"op":"add","path":"members","value":[{"value":"` + c + `","display":"c@example.test"}]}]`, []string{a, b, c}, "Eng"},
		"Okta removes":                 {`[{"op":"remove","path":"members[value eq \"` + a + `\"]"},{"op":"add","path":"members","value":[{"value":"` + c + `"}]}]`, []string{b, c}, "Eng"},
		"Okta replaces":                {`[{"op":"replace","path":"members","value":[{"value":"` + c + `"}]}]`, []string{c}, "Eng"},
		"Okta renames":                 {`[{"op":"replace","value":{"id":"idgrp_x","displayName":"Engineering"}}]`, []string{a, b}, "Engineering"},
		"Entra adds":                   {`[{"op":"Add","path":"members","value":[{"value":"` + c + `"}]}]`, []string{a, b, c}, "Eng"},
		"Entra removes by value":       {`[{"op":"Remove","path":"members","value":[{"value":"` + b + `"}]}]`, []string{a}, "Eng"},
		"Entra renames":                {`[{"op":"Replace","path":"displayName","value":"Engineering"}]`, []string{a, b}, "Engineering"},
		"one member, not a list":       {`[{"op":"add","path":"members","value":{"value":"` + c + `"}}]`, []string{a, b, c}, "Eng"},
		"with the schema's prefix":     {`[{"op":"remove","path":"urn:ietf:params:scim:schemas:core:2.0:Group:members[value eq \"` + a + `\"]"}]`, []string{b}, "Eng"},
		"removes everyone":             {`[{"op":"remove","path":"members"}]`, []string{}, "Eng"},
		"an empty removal":             {`[{"op":"remove","path":"members","value":[]}]`, []string{a, b}, "Eng"},
		"adds who is in it":            {`[{"op":"add","path":"members","value":[{"value":"` + a + `"}]}]`, []string{a, b}, "Eng"},
		"removes who is not in it":     {`[{"op":"remove","path":"members[value eq \"` + c + `\"]"},{"op":"remove","path":"members","value":[{"value":"gone"}]}]`, []string{a, b}, "Eng"},
		"ignores what CXTHub has not":  {`[{"op":"replace","path":"description","value":"x"}]`, []string{a, b}, "Eng"},
		"applies operations in order":  {`[{"op":"remove","path":"members"},{"op":"add","value":{"members":[{"value":"` + b + `"}]}}]`, []string{b}, "Eng"},
		"an unknown value is no match": {`[{"op":"remove","path":"members[value eq \"\"]"}]`, []string{a, b}, "Eng"},
	} {
		next, err := ApplySCIMGroupPatch(old, groupTestPatch(t, tc.ops))
		if err != nil || !slices.Equal(next.Members, tc.members) || next.DisplayName != tc.name || next.SourceID != "ext" {
			t.Fatalf("%s: %+v %v", name, next, err)
		}
		if !slices.Equal(old.Members, []string{a, b}) || old.DisplayName != "Eng" {
			t.Fatalf("%s changed the group it started from: %+v", name, old)
		}
	}
	for name, tc := range map[string]struct{ ops, kind string }{
		"removes the name":        {`[{"op":"remove","path":"displayName"}]`, "mutability"},
		"empties the name":        {`[{"op":"replace","path":"displayName","value":""}]`, "invalidValue"},
		"adds a group":            {`[{"op":"add","path":"members","value":[{"value":"` + c + `","type":"Group"}]}]`, "invalidValue"},
		"another member filter":   {`[{"op":"remove","path":"members[display eq \"a\"]"}]`, "invalidPath"},
		"an open filter":          {`[{"op":"remove","path":"members[value eq \"a\""}]`, "invalidPath"},
		"adds with a filter":      {`[{"op":"add","path":"members[value eq \"` + c + `\"]","value":{}}]`, "invalidPath"},
		"a member's attribute":    {`[{"op":"replace","path":"members.value","value":"x"}]`, "invalidPath"},
		"no path and no object":   {`[{"op":"add","value":"x"}]`, "invalidValue"},
		"a good one, then a bad ": {`[{"op":"remove","path":"members"},{"op":"add","path":"members","value":"x"}]`, "invalidValue"},
	} {
		next, err := ApplySCIMGroupPatch(old, groupTestPatch(t, tc.ops))
		if err == nil {
			t.Fatalf("%s was accepted", name)
		}
		scimTestError(t, err, tc.kind)
		if !slices.Equal(next.Members, old.Members) {
			t.Fatalf("%s: a refused PATCH changed the group: %+v", name, next)
		}
	}
	// Okta sends an operation for each member it removes: more than a User's
	// PATCH may hold.
	var removals []string
	for i := 0; i < SCIMMaxGroupOperations; i++ {
		removals = append(removals, `{"op":"remove","path":"members[value eq \"`+groupTestUser(i)+`\"]"}`)
	}
	if next, err := ApplySCIMGroupPatch(old, groupTestPatch(t, "["+strings.Join(removals, ",")+"]")); err != nil || len(next.Members) != 0 {
		t.Fatalf("%+v %v", next, err)
	}
	if _, err := ParseSCIMPatch([]byte(`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[` + strings.Join(removals, ",") + `]}`)); err == nil {
		t.Fatal("a User's PATCH took as many operations")
	}
}

func TestIdentityGroupMembersChanged(t *testing.T) {
	added, removed := IdentityGroup{Members: []string{"b", "c"}}.MembersChanged(IdentityGroup{Members: []string{"a", "b"}})
	if !slices.Equal(added, []string{"c"}) || !slices.Equal(removed, []string{"a"}) {
		t.Fatalf("%v %v", added, removed)
	}
}

func TestParseSCIMGroupFilterAndAttributes(t *testing.T) {
	for filter, want := range map[string]SCIMFilter{
		``: {}, `displayName eq "Eng \"A\""`: {Attribute: "displayname", Value: `Eng "A"`}, `externalId eq "1"`: {Attribute: "externalid", Value: "1"},
		`urn:ietf:params:scim:schemas:core:2.0:Group:displayName eq "a"`: {Attribute: "displayname", Value: "a"},
	} {
		if got, err := ParseSCIMGroupFilter(filter); err != nil || got != want {
			t.Fatalf("%q: %+v %v", filter, got, err)
		}
	}
	for _, filter := range []string{`userName eq "a"`, `displayName co "a"`, `members eq "a"`, `displayName eq "a" and id eq "b"`} {
		_, err := ParseSCIMGroupFilter(filter)
		scimTestError(t, err, "invalidFilter")
	}
	for _, tc := range []struct {
		attributes, excluded string
		want                 bool
	}{
		{"", "", true}, {"", "members", false}, {"", "displayName, Members", false}, {"id,displayName", "", false}, {"displayName,members", "", true},
		{"members.value", "", true}, {"", "urn:ietf:params:scim:schemas:core:2.0:Group:members", false}, {"", "externalId", true}, {"", "members.display", true},
	} {
		if got := SCIMWantsMembers(tc.attributes, tc.excluded); got != tc.want {
			t.Fatalf("attributes=%q excludedAttributes=%q: %v", tc.attributes, tc.excluded, got)
		}
	}
}

// Members that were not read are left out of the answer; an empty group says
// that it is empty.
func TestSCIMGroupResource(t *testing.T) {
	g := IdentityGroup{ID: "idgrp_1", DisplayName: "E", Version: 3}
	raw, _ := json.Marshal(g.SCIMResource("https://x.test/scim"))
	if strings.Contains(string(raw), "members") || strings.Contains(string(raw), "externalId") || !strings.Contains(string(raw), `"version":"W/\"3\""`) {
		t.Fatalf("%s", raw)
	}
	g.Members = []string{}
	if raw, _ = json.Marshal(g.SCIMResource("https://x.test/scim")); !strings.Contains(string(raw), `"members":[]`) {
		t.Fatalf("%s", raw)
	}
	g.Members = []string{groupTestUser(1)}
	if raw, _ = json.Marshal(g.SCIMResource("https://x.test/scim")); !strings.Contains(string(raw), `"$ref":"https://x.test/scim/Users/`+groupTestUser(1)+`","type":"User"`) {
		t.Fatalf("%s", raw)
	}
}
