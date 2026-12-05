package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// Where a session was worked, as each reader reads it. The uploader reads
// all of it. Another member and a reader without an account read the kind
// of each open part, the cloud session's address only where the part's own
// commit names it in its Claude-Session trailer, and never the computer's
// name.
func TestWhereASessionWasWorkedAsTheUploaderAMemberAndAVisitorReadIt(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice, bob, visitor := anchoredActor("member-a"), anchoredActor("member-b"), context.Background()
	pushed := provider.chain(1, "")
	provider.heads["main"] = pushed
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	link := "https://claude.ai/code/session_01Synthetic"
	report := func(trailer string) domain.AnchoredSessionBody {
		return domain.AnchoredSessionBody{
			RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 3,
			Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m2", FirstOrdinal: 0, LastOrdinal: 1},
				Commits: []domain.AnchoredCommit{{SHA: pushed, Rule: domain.AnchoredLinkPrintedNumber, Session: trailer}},
				Origin:  &domain.AnchoredOrigin{Kind: domain.AnchoredOriginCloud, Session: link}}},
			Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "m3", Last: "m3", FirstOrdinal: 2, LastOrdinal: 2},
				Places: []domain.AnchoredPlace{{Worktree: "app", Branch: "topic", Rule: domain.AnchoredPlaceRecorded}},
				Origin: &domain.AnchoredOrigin{Kind: domain.AnchoredOriginLocal, Computer: "workstation"}},
		}
	}
	for id, trailer := range map[string]string{"named": link, "unnamed": ""} {
		if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, id, report(trailer)); err != nil {
			t.Fatal(err)
		}
	}
	for reader, ctx := range map[string]context.Context{"the uploader": alice, "another member": bob, "a visitor": visitor} {
		own := reader == "the uploader"
		for id, trailer := range map[string]string{"named": link, "unnamed": ""} {
			session, err := service.GetAnchoredSession(ctx, repo, domain.ProviderClaude, id)
			if err != nil {
				t.Fatalf("%s reading %s: %v", reader, id, err)
			}
			want := domain.AnchoredOrigin{Kind: domain.AnchoredOriginCloud}
			if own || trailer != "" {
				want.Session = link
			}
			if got := session.Body.Segments[0].Origin; got == nil || *got != want {
				t.Errorf("%s reading %s: segment origin %+v, want %+v", reader, id, got, want)
			}
			if got := session.Body.Segments[0].Commits[0].Session; got != trailer {
				t.Errorf("%s reading %s: commit session %q", reader, id, got)
			}
			raw, _ := json.Marshal(session)
			if strings.Contains(string(raw), "workstation") != own {
				t.Errorf("%s reading %s: the computer's name read: %v", reader, id, !own)
			}
		}
		listed, err := service.ListAnchoredSessions(ctx, repo)
		if err != nil || len(listed) != 2 {
			t.Fatalf("%s listing: %+v %v", reader, listed, err)
		}
		for _, summary := range listed {
			want := domain.AnchoredOrigin{Kind: domain.AnchoredOriginCloud}
			if own || summary.SessionID == "named" {
				want.Session = link
			}
			if got := summary.Commits[0].Origin; got == nil || *got != want {
				t.Errorf("%s listing %s: %+v, want %+v", reader, summary.SessionID, got, want)
			}
		}
		raw, _ := json.Marshal(listed)
		if strings.Contains(string(raw), "workstation") != own {
			t.Errorf("%s listing: the computer's name read: %v", reader, !own)
		}
	}
}
