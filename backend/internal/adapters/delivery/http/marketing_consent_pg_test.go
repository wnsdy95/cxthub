//go:build postgres

package http

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/paypal/paypaltest"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

const (
	consentYes = "yes " + domain.MarketingWording
	consentNo  = "no " + domain.MarketingWording
)

// consentIn reads what an answer about the account says about advertising, nil
// for nothing.
func (f *billingPG) consentIn(account map[string]any) *domain.MarketingConsent {
	f.t.Helper()
	value, told := account["marketing_consent"]
	if !told {
		return nil
	}
	said, _ := value.(map[string]any)
	consented, isWord := said["consented"].(bool)
	text, _ := said["at"].(string)
	at, err := time.Parse(time.RFC3339, text)
	if !isWord || err != nil || len(said) != 2 {
		f.t.Fatalf("the consent %v: %v", value, err)
	}
	return &domain.MarketingConsent{Consented: consented, At: at}
}

func (f *billingPG) consent(token string) *domain.MarketingConsent {
	f.t.Helper()
	status, me := f.call("GET", "/api/v1/me", token, nil, nil)
	if status != http.StatusOK {
		f.t.Fatalf("me: %d %v", status, me)
	}
	return f.consentIn(me)
}

// consents answers every word of an account in the order it was said, each
// with the version of the words it answered to.
func (f *billingPG) consents(user domain.User) string {
	f.t.Helper()
	var said string
	if err := f.db.QueryRow(f.ctx, `SELECT coalesce(string_agg(CASE WHEN consented THEN 'yes ' ELSE 'no ' END||wording, ', ' ORDER BY changed_at),'') FROM marketing_consents WHERE account_id=$1`, user.ID).Scan(&said); err != nil {
		f.t.Fatal(err)
	}
	return said
}

// Whoever starts a trial may agree to advertising or take that back. Left out,
// what they said before stays, and the same word twice is stored once.
func TestPGTrialTakesTheConsentToAdvertising(t *testing.T) {
	f, _ := newOpenTrialPG(t)
	for _, c := range []struct {
		name          string
		first, second any
		want          string
	}{
		{"never asked", nil, nil, ""},
		{"not ticked", false, nil, consentNo},
		{"ticked", true, nil, consentYes},
		{"ticked twice", true, true, consentYes},
		{"taken back", true, false, consentYes + ", " + consentNo},
		{"given later", false, true, consentNo + ", " + consentYes},
	} {
		user, token := f.login("alex")
		org, subject := f.organization(user, "Trying Org")
		repository := repositoryOf(f.repositoryIn(user, org).ID)
		f.allowed()
		if status, out := f.tryAnswering(token, repository, "basic", trialAnswers(), c.first); status != http.StatusOK {
			t.Fatalf("%s: %d %v", c.name, status, out)
		}
		if status, out := f.tryAnswering(token, subject, "pro", trialAnswers(), c.second); status != http.StatusOK {
			t.Fatalf("%s: %d %v", c.name, status, out)
		}
		if said := f.consents(user); said != c.want {
			t.Errorf("%s: %q is stored, want %q", c.name, said, c.want)
		}
		if got := f.consent(token); (got != nil) != (c.want != "") || got != nil && got.Consented != strings.HasSuffix(c.want, consentYes) {
			t.Errorf("%s: the account is told %+v", c.name, got)
		}
	}
}

// A start that is refused in the end, here by a plan that began at that very
// moment, stores neither the consent nor the answers.
func TestPGRefusedTrialStoresNoConsent(t *testing.T) {
	f, _ := newOpenTrialPG(t)
	st := &waitingStore{PostgresStore: f.st}
	f.trialsOpen(st, time.Now().Add(-time.Hour), paypaltest.Plans())
	user, token := f.login("alex")
	_, subject := f.organization(user, "Trying Org")
	st.meanwhile = func() {
		st.meanwhile = nil
		if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: subject, Actor: "test-operator"}, time.Now().UTC()); err != nil {
			t.Error(err)
		}
	}
	if status, out := f.tryAnswering(token, subject, "pro", trialAnswers(), true); status != http.StatusConflict || errorCode(out) != "subscription_exists" {
		t.Fatalf("beside a plan: %d %v", status, out)
	}
	if said := f.consents(user); said != "" || f.consent(token) != nil || f.overview(token).TrialAnswers != nil {
		t.Fatalf("a refused start stored %q and %+v", said, f.overview(token).TrialAnswers)
	}
}

// The account gives its consent and takes it back at any time, without a
// trial. It is told what it said last wherever it is told about itself, and
// nobody else is.
func TestPGAccountGivesAndTakesBackItsConsent(t *testing.T) {
	f, _ := newOpenTrialPG(t)
	logged := captureLog(t)
	user, token := f.login("alex")
	org, _ := f.organization(user, "Alex Org")
	mina, minaToken := f.login("mina")
	if err := f.ids.UpdateOrganizationMember(f.ctx, user.ID, org.ID, mina.ID, domain.OrganizationMember); err != nil {
		t.Fatal(err)
	}
	patch := func(when string, body map[string]any, want string) *domain.MarketingConsent {
		t.Helper()
		status, account := f.call("PATCH", "/api/v1/me", token, body, nil)
		if status != http.StatusOK || account["id"] != user.ID || account["show_token_activity"] == nil {
			t.Fatalf("%s: %d %v", when, status, account)
		}
		if said := f.consents(user); said != want {
			t.Fatalf("%s: %q is stored, want %q", when, said, want)
		}
		answered, read := f.consentIn(account), f.consent(token)
		status, session := f.call("POST", "/api/v1/auth/session", "dev:"+user.Email, nil, nil)
		if status != http.StatusOK {
			t.Fatalf("%s: a sign-in: %d %v", when, status, session)
		}
		signedIn := f.consentIn(session["user"].(map[string]any))
		if want == "" {
			if answered != nil || read != nil || signedIn != nil {
				t.Fatalf("%s: %+v, %+v, %+v without a word", when, answered, read, signedIn)
			}
			return nil
		}
		if answered == nil || read == nil || signedIn == nil || *answered != *read || *answered != *signedIn || answered.Consented != strings.HasSuffix(want, consentYes) {
			t.Fatalf("%s: %+v, %+v, %+v", when, answered, read, signedIn)
		}
		return answered
	}
	patch("another setting first", map[string]any{"nickname": "Alex", "marketing_consent": nil}, "")
	began := time.Now()
	given := patch("given", map[string]any{"marketing_consent": true}, consentYes)
	if given.At.Before(began.Add(-time.Second)) || given.At.After(time.Now().Add(time.Second)) {
		t.Fatalf("given at %s", given.At)
	}
	if again := patch("given again", map[string]any{"marketing_consent": true}, consentYes); !again.At.Equal(given.At) {
		t.Fatalf("given again at %s, first at %s", again.At, given.At)
	}
	if other := patch("another setting", map[string]any{"locale": "en"}, consentYes); !other.At.Equal(given.At) {
		t.Fatalf("another setting moved it to %s", other.At)
	}
	// It is later than the one before, also when that came from a clock ahead.
	f.exec(`UPDATE marketing_consents SET changed_at=now()+interval '1 hour' WHERE account_id=$1`, user.ID)
	back := patch("taken back", map[string]any{"marketing_consent": false}, consentYes+", "+consentNo)
	handle := "renamed-" + domain.NewID("")[:10]
	patch("with the handle", map[string]any{"username": handle, "marketing_consent": true}, consentYes+", "+consentNo+", "+consentYes)
	if back.At.Before(time.Now().Add(50 * time.Minute)) {
		t.Fatalf("taken back at %s", back.At)
	}
	// A yes to other words is a yes of its own.
	f.exec(`UPDATE marketing_consents SET wording='older'`)
	patch("to new words", map[string]any{"marketing_consent": true}, "yes older, no older, yes older, "+consentYes)

	if status, out := f.call("PATCH", "/api/v1/me", token, map[string]any{"nickname": "Changed", "marketing_consent": "yes"}, nil); status != http.StatusBadRequest {
		t.Fatalf("a word that is none: %d %v", status, out)
	}
	if f.consent(minaToken) != nil {
		t.Fatal("mina is told of alex's consent")
	}
	req, res := httptest.NewRequest("GET", "/api/v1/organizations/"+org.ID+"/members", nil), httptest.NewRecorder()
	req.Header.Set("Authorization", "Bearer "+minaToken)
	f.handler.ServeHTTP(res, req)
	if members := res.Body.String(); res.Code != http.StatusOK || !strings.Contains(members, handle) || strings.Contains(members, "marketing") {
		t.Fatalf("what mina is told about the members: %d %s", res.Code, members)
	}
	if text := strings.ToLower(logged.String()); strings.Contains(text, "consent") || strings.Contains(text, "marketing") {
		t.Fatalf("the log: %s", text)
	}
}
