package http

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// keptSessions cannot delete a session while failing is set.
type keptSessions struct {
	*store.FSStore
	failing bool
}

func (s *keptSessions) DeleteSession(ctx context.Context, token string) error {
	if s.failing {
		return errors.New("the store is away")
	}
	return s.FSStore.DeleteSession(ctx, token)
}

// A sign-in after a new password signs the account out of its other browsers,
// and of nothing else: cxt on the computers, the connected applications and
// other people stay signed in.
func TestSignInEndsTheOtherBrowsersOnlyWhenAsked(t *testing.T) {
	st := &keptSessions{FSStore: store.NewFSStore(t.TempDir())}
	identity := app.NewIdentityService(auth.NewDevVerifier(), st)
	handler := NewServer(app.NewService(st, st, st), identity).Handler()
	const alex, sam = "dev:alex@example.test:Alex", "dev:sam@example.test:Sam"
	signIn := func(address, person string, held *http.Cookie) (*http.Cookie, map[string]json.RawMessage) {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/session"+address, nil)
		request.Header.Set("Authorization", "Bearer "+person)
		if held != nil {
			request.AddCookie(held)
			request.Header.Set("Origin", "http://example.com")
			request.Header.Set("X-Cxt-CSRF", "1")
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		var body map[string]json.RawMessage
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &body) != nil || len(response.Result().Cookies()) != 1 {
			t.Fatalf("sign-in: %d %s", response.Code, response.Body)
		}
		return response.Result().Cookies()[0], body
	}
	signedIn := func(token string) bool {
		_, err := identity.ResolveUser(context.Background(), token)
		return err == nil
	}

	first, _ := signIn("", alex, nil)
	second, plain := signIn("", alex, nil)
	other, _ := signIn("", sam, nil)
	if _, said := plain["others_ended"]; said || !signedIn(first.Value) {
		t.Fatalf("an ordinary sign-in ended another one: %v", plain)
	}
	var user domain.User
	if err := json.Unmarshal(plain["user"], &user); err != nil {
		t.Fatal(err)
	}
	cli, err := identity.CreateCLIToken(context.Background(), user.ID, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	mcp, err := identity.IssueMCPTokenPair(context.Background(), user.ID, "client")
	if err != nil {
		t.Fatal(err)
	}

	// While the store cannot end them, the sign-in holds and claims nothing.
	st.failing = true
	third, failed := signIn("?others=end", alex, nil)
	if _, said := failed["others_ended"]; said || !signedIn(third.Value) || !signedIn(first.Value) {
		t.Fatalf("others that could not be ended: %v", failed)
	}
	st.failing = false

	now, body := signIn("?others=end", alex, second)
	if string(body["others_ended"]) != "true" || !signedIn(now.Value) {
		t.Fatalf("the sign-in itself: %v", body)
	}
	for name, ended := range map[string]*http.Cookie{"first": first, "the one it replaced": second, "third": third} {
		if signedIn(ended.Value) {
			t.Errorf("%s is still signed in", name)
		}
	}
	if !signedIn(other.Value) || !signedIn(cli.Token) {
		t.Error("another person, or cxt on a computer, was signed out")
	}
	if _, err := identity.ResolveMCPUser(context.Background(), mcp.AccessToken); err != nil {
		t.Errorf("a connected application was signed out: %v", err)
	}
}
