package app

import (
	"errors"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func TestEnterpriseAuditPages(t *testing.T) {
	runEnterpriseAuditPages(t, store.NewFSStore(t.TempDir()))
}

// runEnterpriseAuditPages walks an enterprise's audit log in small pages: every
// event once, newest first by (time, ID) even when times are equal, and an
// event written during the walk shifts no later page. Only the enterprise's
// owners and admins read it, and a cursor is bound to its enterprise.
func runEnterpriseAuditPages(t *testing.T, st enterpriseTestStore) {
	t.Helper()
	ctx := systemTestContext()
	f := makeTeamFixture(t, st)
	s := f.identity
	enterprise, err := s.CreateEnterprise(ctx, f.owner, "Audit Group", "audit-group-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	if err = s.UpdateEnterpriseMember(ctx, f.owner.ID, enterprise.ID, f.member.ID, domain.EnterpriseMember); err != nil {
		t.Fatal(err)
	}
	if _, err = s.EnterpriseAuditPage(ctx, f.outsider.ID, enterprise.ID, "", 7); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("outsider audit: %v", err)
	}
	if err = s.UpdateEnterpriseMember(ctx, f.owner.ID, enterprise.ID, f.outsider.ID, domain.EnterpriseAdmin); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Add(time.Minute).Truncate(time.Microsecond)
	for n := 0; n < 115; n++ {
		event := domain.EnterpriseAuditEvent{ID: domain.NewID("aud_"), EnterpriseID: enterprise.ID, ActorID: f.owner.ID, Action: "fixture.changed", TargetID: f.organization.ID, CreatedAt: now}
		if err = st.AppendEnterpriseAudit(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	initial, err := st.ListEnterpriseAudit(ctx, enterprise.ID, 500)
	if err != nil {
		t.Fatal(err)
	}
	var got []domain.EnterpriseAuditEvent
	cursor := ""
	for pages := 0; ; pages++ {
		if pages > 100 {
			t.Fatal("the pages never end")
		}
		page, err := s.EnterpriseAuditPage(ctx, f.outsider.ID, enterprise.ID, cursor, 7)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Events) > 7 {
			t.Fatalf("page of %d", len(page.Events))
		}
		got = append(got, page.Events...)
		if len(got) == 7 { // A newer event must not shift or repeat the older pages.
			newer := domain.EnterpriseAuditEvent{ID: domain.NewID("aud_"), EnterpriseID: enterprise.ID, ActorID: f.owner.ID, Action: "newer.changed", CreatedAt: now.Add(time.Minute)}
			if err = st.AppendEnterpriseAudit(ctx, newer); err != nil {
				t.Fatal(err)
			}
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if len(got) != len(initial) || len(got) < 115 {
		t.Fatalf("pages=%d initial=%d", len(got), len(initial))
	}
	want := map[string]bool{}
	for _, e := range initial {
		want[e.ID] = true
	}
	for n, e := range got {
		if !want[e.ID] {
			t.Fatalf("event %s was not in the log, or came twice", e.ID)
		}
		delete(want, e.ID)
		if e.EnterpriseID != enterprise.ID {
			t.Fatalf("another enterprise's event: %+v", e)
		}
		if n > 0 && !(e.CreatedAt.Before(got[n-1].CreatedAt) || (e.CreatedAt.Equal(got[n-1].CreatedAt) && e.ID < got[n-1].ID)) {
			t.Fatalf("not newest first at %d", n)
		}
	}
	first, err := s.EnterpriseAuditPage(ctx, f.owner.ID, enterprise.ID, "", 500)
	if err != nil || len(first.Events) != len(initial)+1 || first.Events[0].Action != "newer.changed" || first.NextCursor != "" {
		t.Fatalf("one page of everything: %d %q %v", len(first.Events), first.NextCursor, err)
	}
	if _, err = s.EnterpriseAuditPage(ctx, f.member.ID, enterprise.ID, "", 7); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("member audit: %v", err)
	}
	for _, limit := range []int{0, 501} {
		if _, err = s.EnterpriseAuditPage(ctx, f.owner.ID, enterprise.ID, "", limit); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("limit %d: %v", limit, err)
		}
	}
	if _, err = s.EnterpriseAuditPage(ctx, f.owner.ID, enterprise.ID, "malformed", 7); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("cursor: %v", err)
	}
	other, err := s.CreateEnterprise(ctx, f.owner, "Other Group", "other-group-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.EnterpriseAuditPage(ctx, f.owner.ID, other.ID, domain.EncodeEnterpriseAuditCursor(got[0]), 7); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("cross-enterprise cursor: %v", err)
	}
	organizationCursor := domain.EncodeAuditCursor(domain.OrganizationAuditEvent{ID: got[0].ID, OrganizationID: f.organization.ID, CreatedAt: got[0].CreatedAt})
	if _, err = s.EnterpriseAuditPage(ctx, f.owner.ID, enterprise.ID, organizationCursor, 7); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("organization cursor: %v", err)
	}
}
