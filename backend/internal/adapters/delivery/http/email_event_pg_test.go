//go:build postgres

package http

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// signedEmailEvents takes the signature "good", and the body as the event's
// e-mail ID.
type signedEmailEvents struct{}

func (signedEmailEvents) ReadEmailEvent(d outbound.EmailEventDelivery, now time.Time) (domain.EmailOutcome, bool, error) {
	if d.Signature != "good" || d.ID != "msg" || d.Timestamp != "1" {
		return domain.EmailOutcome{}, false, domain.ErrEmailEventUnverified
	}
	return domain.EmailOutcome{ProviderID: string(d.Body), Outcome: domain.EmailBounced, At: now}, len(d.Body) > 0, nil
}

func TestPGEmailEventRoute(t *testing.T) {
	dsn := os.Getenv("CXT_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated test DSN required")
	}
	ctx := context.Background()
	st, err := store.NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.ApplyMigrations(ctx, "../../../../../schemas/db/migrations"); err != nil {
		t.Fatal(err)
	}
	ids := app.NewIdentityService(auth.NewDevVerifier(), st)
	handler := NewServer(app.NewService(st, st, st), ids).Handler()
	post := func(body, signature string) int {
		req := httptest.NewRequest("POST", "/api/v1/email/resend/webhook", strings.NewReader(body))
		req.Header.Set("svix-id", "msg")
		req.Header.Set("svix-timestamp", "1")
		req.Header.Set("svix-signature", signature)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res.Code
	}
	id := domain.NewID("mail_")
	if code := post(id, "good"); code != http.StatusNotFound {
		t.Fatal("without a secret", code)
	}
	if err := ids.ConfigureEmailEvents(signedEmailEvents{}); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		body, signature string
		code            int
	}{
		{id, "bad", http.StatusBadRequest},
		{strings.Repeat("x", emailEventBodyLimit+1), "good", http.StatusRequestEntityTooLarge},
		{"", "good", http.StatusOK},
	} {
		if code := post(step.body, step.signature); code != step.code {
			t.Fatalf("%.20q signed %s: %d", step.body, step.signature, code)
		}
		if outcome, err := st.EmailOutcome(ctx, id); outcome != "" || err != nil {
			t.Fatal("kept", outcome, err)
		}
	}
	for range 2 {
		if code := post(id, "good"); code != http.StatusOK {
			t.Fatal(code)
		}
	}
	if outcome, err := st.EmailOutcome(ctx, id); outcome != domain.EmailBounced || err != nil {
		t.Fatal(outcome, err)
	}
	// One that cannot be kept is delivered again.
	st.Close()
	if code := post(domain.NewID("mail_"), "good"); code < 500 {
		t.Fatal("without a database", code)
	}
	if err := app.NewIdentityService(nil, store.NewFSStore(t.TempDir())).ConfigureEmailEvents(signedEmailEvents{}); err == nil || errors.Is(err, domain.ErrNotFound) {
		t.Fatal("a store that keeps no outcomes", err)
	}
}
