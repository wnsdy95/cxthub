package http

import (
	"net/http"
	"testing"
)

// The account's computer name setting is off by default, is changed with
// PATCH /me alone or with the handle, and is kept when the account logs in
// again (which stores it anew).
func TestComputerNameSettingIsAnAccountPreference(t *testing.T) {
	f := newTokenActivityFixture(t)
	me := func(method string, body any) map[string]any {
		t.Helper()
		var out map[string]any
		if code := doJSONAs(t, f.tokens["profile"], method, f.server.URL+"/api/v1/me", body, &out); code != http.StatusOK {
			t.Fatalf("%s /me: %d", method, code)
		}
		return out
	}
	setting := func(answer map[string]any) bool {
		t.Helper()
		shown, ok := answer["show_computer_name"].(bool)
		if !ok {
			t.Fatalf("no show_computer_name in %v", answer)
		}
		return shown
	}
	if setting(me(http.MethodGet, nil)) {
		t.Fatal("computer names are shown by default")
	}
	if !setting(me(http.MethodPatch, map[string]any{"show_computer_name": true})) || !setting(me(http.MethodGet, nil)) {
		t.Fatal("the setting was not turned on")
	}
	if _, err := f.identity.Authenticate(f.ctx, f.tokens["profile"]); err != nil {
		t.Fatal(err)
	}
	if updated := me(http.MethodPatch, map[string]any{"nickname": "Profile"}); !setting(updated) || updated["show_token_activity"] != true {
		t.Fatalf("after a login and another preference: %v", updated)
	}
	if updated := me(http.MethodPatch, map[string]any{"username": "profile-renamed", "show_computer_name": false}); setting(updated) || updated["username"] != "profile-renamed" {
		t.Fatalf("with the handle changed: %v", updated)
	}
	if setting(me(http.MethodGet, nil)) {
		t.Fatal("the setting was not turned off")
	}
}
