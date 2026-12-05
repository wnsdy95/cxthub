package http

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type discardMailer struct{}

func (discardMailer) Send(context.Context, string, domain.EmailMessage) (string, error) {
	return "id", nil
}

func postRaw(t *testing.T, token, url string, body any) (int, string) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(answer)
}

// A member who may not change a setting asks over the API: sign-in is
// required, the answer names no one who was asked, and a person and a target
// are each limited.
func TestSettingChangeRequestsOverHTTP(t *testing.T) {
	st := store.NewFSStore(t.TempDir())
	identity := app.NewIdentityService(auth.NewDevVerifier(), st)
	delivery := NewServer(app.NewService(st, st, st), identity)
	ts := httptest.NewServer(delivery.Handler())
	defer ts.Close()
	ctx := context.Background()
	const ownerToken = "dev:scr-owner@t.io:Owner"
	owner, err := identity.Authenticate(ctx, ownerToken)
	if err != nil {
		t.Fatal(err)
	}
	organization, err := identity.CreateOrganization(ctx, owner, "Requests", "requests-org")
	if err != nil {
		t.Fatal(err)
	}
	members := make([]string, 0, 3)
	for _, name := range []string{"a", "b", "c"} {
		token := "dev:scr-member-" + name + "@t.io:Member"
		member, err := identity.Authenticate(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		if err := identity.UpdateOrganizationMember(ctx, owner.ID, organization.ID, member.ID, domain.OrganizationMember); err != nil {
			t.Fatal(err)
		}
		members = append(members, token)
	}
	url := ts.URL + "/api/v1/organizations/" + organization.ID + "/setting-requests"
	ask := map[string]string{"setting": "repository_creation", "value": "members", "message": "Please"}

	if code, _ := postRaw(t, "", url, ask); code != http.StatusUnauthorized {
		t.Fatalf("signed out: %d", code)
	}
	if code, body := postRaw(t, members[0], url, ask); code != http.StatusServiceUnavailable || !strings.Contains(body, "email_unavailable") {
		t.Fatalf("without e-mail: %d %s", code, body)
	}
	if err := identity.ConfigureInvitationEmail(discardMailer{}, "CXTHub <from@t.io>", "https://example.test"); err != nil {
		t.Fatal(err)
	}
	code, body := postRaw(t, members[0], url, ask)
	if code != http.StatusOK || strings.Contains(body, "scr-owner") || strings.Contains(body, owner.ID) {
		t.Fatalf("request: %d %s", code, body)
	}
	var answer struct {
		ID, Setting, Value, Message string
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil || !strings.HasPrefix(answer.ID, "scr_") || answer.Setting != "repository_creation" || answer.Value != "members" || answer.Message != "Please" {
		t.Fatalf("answer %s %v", body, err)
	}
	if code, _ := postRaw(t, ownerToken, url, ask); code != http.StatusConflict {
		t.Fatalf("the owner asked: %d", code)
	}

	// One person: ten an hour, across every target. The owner's refused ask
	// above spent nothing of the members' allowances.
	for n := 2; n <= 10; n++ {
		if code, body := postRaw(t, members[1], url, ask); code != http.StatusOK {
			t.Fatalf("request %d: %d %s", n, code, body)
		}
	}
	if code, _ := postRaw(t, members[1], url, ask); code != http.StatusOK {
		t.Fatalf("the tenth of member b: %d", code)
	}
	if code, _ := postRaw(t, members[1], url, ask); code != http.StatusTooManyRequests {
		t.Fatalf("the eleventh of member b: %d", code)
	}
	// One target: twenty an hour, from everyone together. Every request that
	// passed the person's limit counts: member a's two (one answered 503), the
	// owner's and member b's ten, 13 so far, so member c reaches the limit
	// after 7. Member b's refused eleventh spent nothing of the target's.
	sent := 0
	for ; sent < 20; sent++ {
		if code, _ := postRaw(t, members[2], url, ask); code == http.StatusTooManyRequests {
			break
		}
	}
	if sent != 7 {
		t.Fatalf("member c sent %d before the target's limit, want 7", sent)
	}
	if code, _ := postRaw(t, members[0], url, ask); code != http.StatusTooManyRequests {
		t.Fatalf("after the target's limit: %d", code)
	}
}
