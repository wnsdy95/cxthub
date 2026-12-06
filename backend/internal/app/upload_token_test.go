package app

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

type uploadTokenTestStore interface {
	outbound.RepositoryStore
	outbound.UploadTokenStore
	outbound.OAuthManagement
}

func TestUploadTokens(t *testing.T) {
	runUploadTokens(t, store.NewFSStore(t.TempDir()))
}

// An upload token is made for an account, found by its secret only while it
// is live, written down as used at most once a minute, limited per account
// even when made at once, and revoked for good.
func runUploadTokens(t *testing.T, st uploadTokenTestStore) {
	ctx := systemTestContext()
	s := NewIdentityService(auth.NewDevVerifier(), st)
	suffix := domain.NewID("")[:10]
	owner := domain.User{ID: domain.NewID("u_"), Username: "upload-" + suffix, Email: "upload-" + suffix + "@example.test", Name: "Uploader"}
	other := domain.User{ID: domain.NewID("u_"), Username: "other-" + suffix, Email: "other-" + suffix + "@example.test", Name: "Other"}
	for _, user := range []domain.User{owner, other} {
		if err := st.UpsertUser(ctx, user); err != nil {
			t.Fatal(err)
		}
	}
	created, err := s.CreateUploadToken(ctx, owner.ID, "  CI: main  ")
	if err != nil {
		t.Fatal(err)
	}
	if created.Name != "CI: main" || !domain.LooksLikeUploadToken(created.Secret) || created.Hint != created.Secret[len(created.Secret)-8:] {
		t.Fatalf("created %+v", created.UploadToken)
	}
	user, err := s.ResolveUploadToken(ctx, created.Secret, "runner-1")
	if err != nil || user.ID != owner.ID {
		t.Fatal(user, err)
	}
	// The secret is no bearer anywhere.
	if _, err := s.ResolveUser(ctx, created.Secret); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatal("the secret as a bearer", err)
	}
	listed, err := s.ListUploadTokens(ctx, owner.ID)
	if err != nil || len(listed) != 1 || listed[0].LastUsedAt == nil || listed[0].LastMachine != "runner-1" {
		t.Fatalf("listed %+v %v", listed, err)
	}
	firstUse := *listed[0].LastUsedAt
	// A use within the minute is not written down again.
	if _, err := s.ResolveUploadToken(ctx, created.Secret, "runner-2"); err != nil {
		t.Fatal(err)
	}
	listed, _ = s.ListUploadTokens(ctx, owner.ID)
	if !listed[0].LastUsedAt.Equal(firstUse) || listed[0].LastMachine != "runner-1" {
		t.Fatalf("a use within the minute was written down: %+v", listed[0])
	}
	// Once a minute passed, it is.
	if err := st.TouchUploadToken(ctx, created.ID, firstUse.Add(2*time.Minute), firstUse.Add(time.Minute), "runner-2"); err != nil {
		t.Fatal(err)
	}
	listed, _ = s.ListUploadTokens(ctx, owner.ID)
	if listed[0].LastMachine != "runner-2" {
		t.Fatalf("a later use was not written down: %+v", listed[0])
	}
	if others, err := s.ListUploadTokens(ctx, other.ID); err != nil || len(others) != 0 {
		t.Fatal("another account's list", others, err)
	}
	// Another account cannot revoke it.
	if err := s.RevokeUploadToken(ctx, other.ID, created.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("revoked by another account", err)
	}
	for _, secret := range []string{"", "cxt-cloud-upload-token-placeholder", domain.NewUploadTokenSecret()} {
		if _, err := s.ResolveUploadToken(ctx, secret, ""); !errors.Is(err, domain.ErrUnauthorized) {
			t.Fatalf("%q was taken", secret)
		}
	}
	// Made at once, never more than the limit.
	var wg sync.WaitGroup
	results := make(chan error, domain.MaxLiveUploadTokens+5)
	for range domain.MaxLiveUploadTokens + 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.CreateUploadToken(ctx, other.ID, "parallel")
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	made, limited := 0, 0
	for err := range results {
		switch {
		case err == nil:
			made++
		case errors.Is(err, domain.ErrUploadTokenLimit):
			limited++
		default:
			t.Fatal(err)
		}
	}
	if made != domain.MaxLiveUploadTokens || limited != 5 {
		t.Fatalf("made %d, limited %d", made, limited)
	}
	// Revoked, it is gone at once, and stays in the audit.
	if err := s.RevokeUploadToken(ctx, owner.ID, created.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResolveUploadToken(ctx, created.Secret, ""); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatal("a revoked token", err)
	}
	if err := s.RevokeUploadToken(ctx, owner.ID, created.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("revoked twice", err)
	}
	if listed, _ := s.ListUploadTokens(ctx, owner.ID); len(listed) != 0 {
		t.Fatal("a revoked token is listed", listed)
	}
	audit, err := s.AccountAudit(ctx, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	actions := map[string]bool{}
	for _, event := range audit {
		if event.ClientID == created.ID {
			actions[event.Action] = true
		}
	}
	if !actions[domain.UploadTokenCreatedAudit] || !actions[domain.UploadTokenRevokedAudit] {
		t.Fatalf("audit %v", actions)
	}
}
