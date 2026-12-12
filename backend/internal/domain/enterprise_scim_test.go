package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func scimTestError(t *testing.T, err error, scimType string) {
	t.Helper()
	var e *SCIMError
	if !errors.As(err, &e) || e.Status != 400 || e.Type != scimType {
		t.Fatalf("want a 400 %s, got %v", scimType, err)
	}
}

// A POST or PUT body is read case-insensitively, with or without the core
// schema's prefix; attributes CXTHub does not keep are ignored, active
// defaults to true, and userName and externalId are required.
func TestParseSCIMUser(t *testing.T) {
	u, err := ParseSCIMUser([]byte(`{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User","urn:ietf:params:scim:schemas:extension:enterprise:2.0:User"],
		"UserName":"Ada@Example.test","externalId":"00u1","name":{"givenName":"Ada","familyName":"Lovelace"},
		"emails":[{"value":"ada@example.test","type":"work","primary":true}],
		"urn:ietf:params:scim:schemas:extension:enterprise:2.0:User":{"department":"R&D"},"roles":[],"password":"ignored"}`))
	if err != nil {
		t.Fatal(err)
	}
	if u.UserName != "Ada@Example.test" || u.ExternalID != "00u1" || !u.Active || u.Profile.Name.GivenName != "Ada" || len(u.Profile.Emails) != 1 || u.UserNameKey() != "ada@example.test" {
		t.Fatalf("%+v", u)
	}
	u, err = ParseSCIMUser([]byte(`{"urn:ietf:params:scim:schemas:core:2.0:User:userName":"b","externalId":"x","active":false}`))
	if err != nil || u.Active || u.UserName != "b" {
		t.Fatalf("%+v %v", u, err)
	}
	for body, scimType := range map[string]string{
		`{"externalId":"x"}`:                                    "invalidValue",
		`{"userName":"a"}`:                                      "invalidValue",
		`{"userName":"a","externalId":" x"}`:                    "invalidValue",
		`{"userName":"a\u0000","externalId":"x"}`:               "invalidValue",
		`{"userName":"a","externalId":"x","active":"y"}`:        "invalidValue",
		`{"schemas":["other"],"userName":"a","externalId":"x"}`: "invalidValue",
		`[1]`:                "invalidSyntax",
		`{"userName":"a"}{}`: "invalidSyntax",
	} {
		_, err := ParseSCIMUser([]byte(body))
		scimTestError(t, err, scimType)
	}
	long := `{"userName":"` + strings.Repeat("a", 257) + `","externalId":"x"}`
	_, err = ParseSCIMUser([]byte(long))
	scimTestError(t, err, "invalidValue")
}

// PATCH as Okta (an object value without a path) and Microsoft Entra ID
// (capitalised ops, a path, "False" as a string) send it; the operations
// apply all or none, and identifiers cannot be removed.
func TestApplySCIMPatch(t *testing.T) {
	u := SCIMUser{UserName: "ada", ExternalID: "00u1", Active: true, Version: 3,
		Profile: SCIMProfile{Emails: []SCIMEmail{{Value: "a@example.test", Type: "work", Primary: true}}}}
	ops, err := ParseSCIMPatch([]byte(`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"replace","value":{"active":false}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	next, err := ApplySCIMPatch(u, ops)
	if err != nil || next.Active || !u.Active {
		t.Fatalf("okta deactivation %+v %v", next, err)
	}
	ops, err = ParseSCIMPatch([]byte(`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[
		{"op":"Replace","path":"active","value":"False"},
		{"op":"Replace","path":"emails[type eq \"work\"].value","value":"b@example.test"},
		{"op":"Add","path":"name.givenName","value":"Ada"},
		{"op":"Replace","path":"urn:ietf:params:scim:schemas:core:2.0:User:displayName","value":"Ada L"},
		{"op":"Add","path":"urn:ietf:params:scim:schemas:extension:enterprise:2.0:User:department","value":"R&D"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	next, err = ApplySCIMPatch(u, ops)
	if err != nil || next.Active || next.Profile.Emails[0].Value != "b@example.test" || !next.Profile.Emails[0].Primary || next.Profile.Name.GivenName != "Ada" || next.Profile.DisplayName != "Ada L" {
		t.Fatalf("entra patch %+v %v", next, err)
	}
	if u.Profile.Emails[0].Value != "a@example.test" {
		t.Fatal("the patch changed the original")
	}
	for body, scimType := range map[string]string{
		`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"remove","path":"userName"}]}`:             "mutability",
		`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"remove","path":"externalId"}]}`:           "mutability",
		`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"remove","path":"active"}]}`:               "mutability",
		`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"replace","path":"userName","value":""}]}`: "invalidValue",
	} {
		ops, err := ParseSCIMPatch([]byte(body))
		if err != nil {
			t.Fatal(body, err)
		}
		_, err = ApplySCIMPatch(u, ops)
		scimTestError(t, err, scimType)
	}
	// A later failing operation leaves nothing of the earlier ones.
	ops, _ = ParseSCIMPatch([]byte(`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"replace","path":"active","value":false},{"op":"remove","path":"userName"}]}`))
	if got, err := ApplySCIMPatch(u, ops); err == nil || !got.Active {
		t.Fatalf("a partial patch %+v %v", got, err)
	}
	for body, scimType := range map[string]string{
		`{"Operations":[{"op":"replace","path":"active","value":false}]}`:                                               "invalidValue",
		`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[]}`:                                 "invalidValue",
		`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"move","path":"active"}]}`:    "invalidSyntax",
		`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"remove"}]}`:                  "noTarget",
		`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"replace","path":"active"}]}`: "invalidSyntax",
	} {
		_, err := ParseSCIMPatch([]byte(body))
		scimTestError(t, err, scimType)
	}
}

func TestParseSCIMFilter(t *testing.T) {
	for filter, want := range map[string]SCIMFilter{
		``:                               {},
		`userName eq "Ada@Example.test"`: {Attribute: "username", Value: "Ada@Example.test"},
		`externalId EQ "00u1"`:           {Attribute: "externalid", Value: "00u1"},
		`urn:ietf:params:scim:schemas:core:2.0:User:userName eq "a b"`: {Attribute: "username", Value: "a b"},
		`id eq "scimu_x"`: {Attribute: "id", Value: "scimu_x"},
	} {
		got, err := ParseSCIMFilter(filter)
		if err != nil || got != want {
			t.Fatalf("%q: %+v %v", filter, got, err)
		}
	}
	for _, filter := range []string{`userName co "a"`, `displayName eq "a"`, `userName eq a`, `userName eq "a" and active eq true`, `emails[type eq "work"]`} {
		_, err := ParseSCIMFilter(filter)
		scimTestError(t, err, "invalidFilter")
	}
}

func TestSCIMETagAndToken(t *testing.T) {
	u := SCIMUser{Version: 7}
	if u.ETag() != `W/"7"` || !u.MatchesETag("") || !u.MatchesETag("*") || !u.MatchesETag(`W/"7"`) || !u.MatchesETag(`"7"`) || !u.MatchesETag(`W/"6", W/"7"`) || u.MatchesETag(`W/"6"`) {
		t.Fatal("etag")
	}
	raw, token := NewSCIMToken("ep_"+strings.Repeat("0", 32), "Okta", "user", time.Now())
	if !ValidSCIMTokenSyntax(raw) || token.Hash != HashToken(raw) || ValidateSCIMTokenID(token.ID) != nil || strings.Contains(token.Hash, raw) {
		t.Fatalf("token %q %+v", raw, token)
	}
	for _, bad := range []string{"", "cxtscim_", "cxtscim_" + strings.Repeat("G", 64), "sess_" + strings.Repeat("a", 64), raw + "a"} {
		if ValidSCIMTokenSyntax(bad) {
			t.Fatalf("accepted %q", bad)
		}
	}
	if _, err := NormalizeSCIMTokenName(" "); !errors.Is(err, ErrValidation) {
		t.Fatal("empty name")
	}
	if name, err := NormalizeSCIMTokenName(" Okta "); err != nil || name != "Okta" {
		t.Fatal(name, err)
	}
}
