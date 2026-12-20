package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
)

// The sign-in that creates an account says so, and only that one: the web app
// counts it as a sign-up. The answer carries nothing else new.
func TestSessionAnswerSaysWhenTheAccountWasCreated(t *testing.T) {
	st := store.NewFSStore(t.TempDir())
	handler := NewServer(app.NewService(st, st, st), app.NewIdentityService(auth.NewDevVerifier(), st)).Handler()
	signIn := func(token string) (map[string]json.RawMessage, string) {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/session", nil)
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("sign-in status=%d", response.Code)
		}
		var body map[string]json.RawMessage
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body, response.Body.String()
	}

	first, _ := signIn("dev:alex@example.test:Alex")
	if string(first["account_created"]) != "true" {
		t.Fatalf("first sign-in account_created=%s, want true", first["account_created"])
	}
	again, raw := signIn("dev:alex@example.test:Alex")
	if _, present := again["account_created"]; present {
		t.Fatalf("a later sign-in must not carry account_created: %s", raw)
	}
	if strings.Contains(raw, "created\":false") {
		t.Fatal("account_created is omitted, not false")
	}
	other, _ := signIn("dev:sam@example.test:Sam")
	if string(other["account_created"]) != "true" {
		t.Fatal("another new account must be reported as created")
	}
}
