//go:build postgres

package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// admissionStore answers what one case changes and the database for the rest.
type admissionStore struct {
	outbound.SAMLStore
	session    func(*domain.Session) error
	connection error
	domain     string
	prepared   bool
	identity   *domain.FederationIdentity
	failure    error
}

func (s admissionStore) LockFederationSession(ctx context.Context, hash string) (domain.Session, error) {
	session, err := s.SAMLStore.LockFederationSession(ctx, hash)
	if err == nil && s.session != nil {
		err = s.session(&session)
	}
	return session, err
}
func (s admissionStore) GetOIDCConnection(ctx context.Context, id string) (domain.OIDCConnection, error) {
	c, err := s.SAMLStore.GetOIDCConnection(ctx, id)
	if s.domain != "" {
		c.Domain = s.domain
	}
	return c, errors.Join(err, s.connection)
}
func (s admissionStore) GetSAMLConnection(ctx context.Context, id string) (domain.SAMLConnection, error) {
	c, err := s.SAMLStore.GetSAMLConnection(ctx, id)
	if s.prepared {
		c.TrustRevision, c.Revision = c.Revision, "sc_prepared"
	}
	if s.domain != "" {
		c.Domain = s.domain
	}
	return c, errors.Join(err, s.connection)
}
func (s admissionStore) GetFederationIdentity(ctx context.Context, id, protocol, user string) (domain.FederationIdentity, error) {
	if s.failure != nil {
		return domain.FederationIdentity{}, s.failure
	}
	if s.identity != nil && s.identity.Protocol == protocol {
		return *s.identity, nil
	}
	return s.SAMLStore.GetFederationIdentity(ctx, id, protocol, user)
}

// Both protocols refuse the same sign-in attempts, for the same reasons and
// in the same order: a case that breaks two rules names the earlier one.
func TestPGFederationAttemptIsAdmittedByTheSameRulesInBothProtocols(t *testing.T) {
	f, _, saml := keyFixture(t)
	s, ctx := f.team.identity, systemTestContext()
	oidc, err := f.st.GetOIDCConnection(ctx, f.enterprise.ID)
	if err != nil {
		t.Fatal(err)
	}
	outage := errors.New("synthetic outage")
	// What both kinds of attempt hold.
	type attempt struct {
		user, session, revision string
		expires                 time.Time
	}
	for protocol, row := range map[string]struct {
		revision, issuer string
		check            func(context.Context, outbound.SAMLStore, attempt) (string, domain.Session, error)
	}{
		"oidc": {oidc.Revision, oidc.Issuer, func(ctx context.Context, st outbound.SAMLStore, a attempt) (string, domain.Session, error) {
			c, session, err := s.checkFederationAttempt(ctx, st, domain.OIDCAttempt{EnterpriseID: f.enterprise.ID, ConnectionRevision: a.revision, UserID: a.user, SessionHash: a.session, ExpiresAt: a.expires})
			return c.Revision, session, err
		}},
		"saml": {saml.Revision, saml.Issuer, func(ctx context.Context, st outbound.SAMLStore, a attempt) (string, domain.Session, error) {
			c, session, err := s.checkSAMLAttempt(ctx, st, domain.SAMLAttempt{EnterpriseID: f.enterprise.ID, ConnectionRevision: a.revision, UserID: a.user, SessionHash: a.session, ExpiresAt: a.expires})
			return c.Revision, session, err
		}},
	} {
		old := func(session *domain.Session) error { session.CreatedAt = time.Now().Add(-11 * time.Minute); return nil }
		linked := func(issuer string) *domain.FederationIdentity {
			return &domain.FederationIdentity{EnterpriseID: f.enterprise.ID, Protocol: protocol, Issuer: issuer, Subject: "subject-1", UserID: f.team.owner.ID}
		}
		for _, refusal := range []struct {
			name  string
			store admissionStore
			edit  func(*attempt)
			want  error
		}{
			{name: "a recent login without a linked identity"},
			{name: "an older login with a linked identity", store: admissionStore{session: old, identity: linked(row.issuer)}},
			{name: "no such session", edit: func(a *attempt) { a.session = domain.HashToken("sess_none") }, want: domain.ErrUnauthorized},
			{name: "a session that cannot be read", store: admissionStore{session: func(*domain.Session) error { return outage }}, want: domain.ErrUnauthorized},
			{name: "the session of another account, also not a member", edit: func(a *attempt) { a.user = "dev:nobody" }, want: domain.ErrUnauthorized},
			{name: "a session that is not of the web", store: admissionStore{session: func(session *domain.Session) error { session.Kind = "cli"; return nil }}, want: domain.ErrUnauthorized},
			{name: "a session that has expired", store: admissionStore{session: func(session *domain.Session) error { session.ExpiresAt = time.Now(); return nil }}, want: domain.ErrUnauthorized},
			{name: "an account that is not a member, on a connection that cannot be read", store: admissionStore{session: func(session *domain.Session) error { session.UserID = "dev:nobody"; return nil }, connection: outage}, edit: func(a *attempt) { a.user = "dev:nobody" }, want: domain.ErrForbidden},
			{name: "a connection that cannot be read", store: admissionStore{connection: outage}, want: outage},
			{name: "another connection, on a domain not verified", store: admissionStore{domain: "elsewhere.example.test"}, edit: func(a *attempt) { a.revision = "another" }, want: domain.ErrConflict},
			{name: "an attempt that has expired", edit: func(a *attempt) { a.expires = time.Now() }, want: domain.ErrConflict},
			{name: "a domain not verified, with an older login", store: admissionStore{session: old, domain: "elsewhere.example.test"}, want: domain.ErrVerifiedDomainRequired},
			{name: "an identity that cannot be read", store: admissionStore{failure: outage}, want: outage},
			{name: "an older login without a linked identity", store: admissionStore{session: old}, want: domain.ErrRecentIdentityLogin},
			{name: "an identity of another issuer", store: admissionStore{identity: linked("https://another.example.test")}, want: domain.ErrConflict},
		} {
			t.Run(protocol+"/"+refusal.name, func(t *testing.T) {
				a := attempt{user: f.team.owner.ID, session: domain.HashToken(f.session.Token), revision: row.revision, expires: time.Now().Add(time.Minute)}
				if refusal.edit != nil {
					refusal.edit(&a)
				}
				st := refusal.store
				st.SAMLStore = f.st
				var revision string
				var session domain.Session
				var got error
				if err := s.withIdentity(ctx, func(ctx context.Context) error {
					revision, session, got = row.check(ctx, st, a)
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				if refusal.want == nil {
					if got != nil || revision != row.revision || session.UserID != a.user {
						t.Fatalf("admitted = %q, %q, %v", revision, session.UserID, got)
					}
					return
				}
				if !errors.Is(got, refusal.want) || revision != "" {
					t.Fatalf("refusal = %v with connection %q, want %v and none", got, revision, refusal.want)
				}
			})
		}
	}

	// Preparing a certificate gives a SAML connection a new editor's revision.
	// A sign-in under way stays bound to the one it began with.
	for revision, want := range map[string]error{saml.Revision: nil, "sc_prepared": domain.ErrConflict} {
		if err := s.withIdentity(ctx, func(ctx context.Context) error {
			_, _, err := s.checkSAMLAttempt(ctx, admissionStore{SAMLStore: f.st, prepared: true}, domain.SAMLAttempt{EnterpriseID: f.enterprise.ID, ConnectionRevision: revision,
				UserID: f.team.owner.ID, SessionHash: domain.HashToken(f.session.Token), ExpiresAt: time.Now().Add(time.Minute)})
			return err
		}); !errors.Is(err, want) {
			t.Errorf("an attempt of revision %q after a certificate was prepared: %v, want %v", revision, err, want)
		}
	}
}
