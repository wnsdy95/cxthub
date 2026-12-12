//go:build postgres

package app

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

func ipAt(address string) context.Context {
	return inbound.WithClientAddress(systemTestContext(), netip.MustParseAddr(address))
}

func ipAuditCount(t *testing.T, s *IdentityService, owner, ep, action string) int {
	t.Helper()
	events, err := s.ListEnterpriseAudit(systemTestContext(), owner, ep)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range events {
		if e.Action == action {
			n++
		}
	}
	return n
}

// An owner sets an IP allowlist; repository requests from addresses outside
// it are refused (IPv4, IPv6 and IPv4-mapped IPv6 alike), refusals are
// recorded once per account and address, a list that leaves out the owner's
// own address needs a confirmation and a saved recovery code, and an owner
// whose network changed gets back in through the owner repair session only.
func TestPGEnterpriseIPAllowlist(t *testing.T) {
	f, _, _, _ := verifiedAssuranceFixture(t)
	s, owner, ep := f.team.identity, f.team.owner.ID, f.enterprise.ID
	ctx := systemTestContext()
	if err := s.LinkEnterpriseOrganization(ctx, owner, ep, f.team.organization.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateEnterpriseMember(ctx, owner, ep, f.team.member.ID, domain.EnterpriseAdmin); err != nil {
		t.Fatal(err)
	}
	repository := f.team.repository.ID
	office := ipAt("203.0.113.5")

	// Who may see and change the list.
	if _, err := s.GetIPPolicyView(office, f.team.outsider.ID, ep, ""); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an outsider read the list: %v", err)
	}
	view, err := s.GetIPPolicyView(office, f.team.member.ID, ep, "")
	if err != nil || !view.Available || view.CanEdit || view.Enabled || view.CurrentAddress != "203.0.113.5" || !view.CurrentAllowed {
		t.Fatalf("an admin's view %+v %v", view, err)
	}
	if _, err := s.ConfigureIPPolicy(office, f.team.member.ID, ep, "", IPPolicyInput{Enabled: true, Entries: []domain.IPAllowlistEntry{{CIDR: "203.0.113.0/24"}}}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an admin changed the list: %v", err)
	}

	// What a list may hold.
	many := make([]domain.IPAllowlistEntry, domain.IPAllowlistMaxEntries+1)
	for i := range many {
		many[i] = domain.IPAllowlistEntry{CIDR: fmt.Sprintf("198.18.%d.0/24", i)}
	}
	for name, in := range map[string]IPPolicyInput{
		"not a network":      {Enabled: true, Entries: []domain.IPAllowlistEntry{{CIDR: "office"}}},
		"a zone":             {Enabled: true, Entries: []domain.IPAllowlistEntry{{CIDR: "fe80::1%eth0"}}},
		"too many networks":  {Enabled: true, Entries: many},
		"on without network": {Enabled: true},
		"a mixed mapped net": {Enabled: true, Entries: []domain.IPAllowlistEntry{{CIDR: "::ffff:0:0/80"}}},
		"a private network":  {Enabled: true, Entries: []domain.IPAllowlistEntry{{CIDR: "203.0.113.0/24"}, {CIDR: "10.0.0.0/8"}}},
	} {
		if _, err := s.ConfigureIPPolicy(office, owner, ep, f.session.Token, in); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("a list with %s: %v", name, err)
		}
	}
	for _, all := range []string{"0.0.0.0/0", "::/0", "::ffff:0:0/96"} {
		if _, err := s.ConfigureIPPolicy(office, owner, ep, f.session.Token, IPPolicyInput{Enabled: true, Entries: []domain.IPAllowlistEntry{{CIDR: all}}}); !errors.Is(err, domain.ErrIPPolicyAllowAll) {
			t.Fatalf("%s without confirmation: %v", all, err)
		}
	}

	// The lockout guard: without a saved recovery code, a list that leaves
	// out the owner's own address is refused, confirmed or not.
	elsewhere := []domain.IPAllowlistEntry{{CIDR: "198.51.100.0/24", Label: "Branch office"}}
	for _, confirm := range []bool{false, true} {
		if _, err := s.ConfigureIPPolicy(office, owner, ep, f.session.Token, IPPolicyInput{Enabled: true, Entries: elsewhere, ConfirmLockout: confirm}); !errors.Is(err, domain.ErrIPPolicyLockout) {
			t.Fatalf("a list without the owner's address (confirmed %v): %v", confirm, err)
		}
	}
	if _, err := s.ConfigureIPPolicy(systemTestContext(), owner, ep, f.session.Token, IPPolicyInput{Enabled: true, Entries: elsewhere}); !errors.Is(err, domain.ErrIPPolicyLockout) {
		t.Fatalf("a list saved from an address the server could not determine: %v", err)
	}

	// A list with the owner's network, an IPv6 network and an IPv4 address
	// written in IPv6 form.
	view, err = s.ConfigureIPPolicy(office, owner, ep, f.session.Token, IPPolicyInput{Enabled: true, Entries: []domain.IPAllowlistEntry{
		{CIDR: "203.0.113.77/24", Label: "HQ"}, {CIDR: "2001:DB8::/32", Label: "HQ v6"}, {CIDR: "::ffff:198.51.100.7"}, {CIDR: "203.0.113.0/24", Label: "duplicate"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.IPAllowlistEntry{{CIDR: "203.0.113.0/24", Label: "HQ"}, {CIDR: "2001:db8::/32", Label: "HQ v6"}, {CIDR: "198.51.100.7/32"}}
	if !view.Enabled || len(view.Entries) != len(want) || view.Entries[0] != want[0] || view.Entries[1] != want[1] || view.Entries[2] != want[2] || !view.CurrentAllowed || view.RecoveryReady {
		t.Fatalf("saved %+v", view)
	}
	if ipAuditCount(t, s, owner, ep, "enterprise.ip_allowlist.enabled") != 1 {
		t.Fatal("turning the list on was not recorded")
	}
	if _, err := s.ConfigureIPPolicy(office, owner, ep, f.session.Token, IPPolicyInput{Enabled: true, Entries: want, Revision: "ipp_" + domain.NewID("")}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a stale editor: %v", err)
	}

	// Enforcement.
	for _, address := range []string{"203.0.113.9", "2001:db8:1::5", "::ffff:203.0.113.9", "198.51.100.7"} {
		if err := s.CheckRepositoryNetwork(ipAt(address), repository, f.team.member.ID); err != nil {
			t.Fatalf("%s was refused: %v", address, err)
		}
	}
	for _, check := range []struct {
		name string
		ctx  context.Context
	}{
		{"another IPv4 address", ipAt("192.0.2.1")},
		{"the next address", ipAt("198.51.100.8")},
		{"another IPv6 network", ipAt("2001:db9::1")},
		{"a mapped address outside", ipAt("::ffff:192.0.2.1")},
		{"no address", systemTestContext()},
		{"an address the proxy rule could not determine", inbound.WithClientAddress(systemTestContext(), netip.Addr{})},
	} {
		if err := s.CheckRepositoryNetwork(check.ctx, repository, f.team.member.ID); !errors.Is(err, domain.ErrEnterpriseIPNotAllowed) {
			t.Fatalf("%s: %v", check.name, err)
		}
	}
	// A repository outside the enterprise is not restricted.
	other, err := s.CreateOrganization(ctx, f.team.owner, "Elsewhere", "elsewhere-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	outside, err := s.CreateOrganizationRepository(ctx, f.team.owner, other.ID, "Outside")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CheckRepositoryNetwork(ipAt("192.0.2.1"), outside.ID, owner); err != nil {
		t.Fatalf("a repository of another organization: %v", err)
	}

	// Refusals are recorded once per account and address in ten minutes.
	if n := ipAuditCount(t, s, owner, ep, "enterprise.ip_allowlist.denied"); n != 0 {
		t.Fatalf("refusals recorded without WithIPDenialAudit: %d", n)
	}
	s.WithIPDenialAudit()
	for range 3 {
		_ = s.CheckRepositoryNetwork(ipAt("192.0.2.1"), repository, f.team.member.ID)
	}
	_ = s.CheckRepositoryNetwork(ipAt("192.0.2.2"), repository, f.team.member.ID)
	_ = s.CheckRepositoryNetwork(ipAt("192.0.2.1"), repository, owner)
	if n := ipAuditCount(t, s, owner, ep, "enterprise.ip_allowlist.denied"); n != 3 {
		t.Fatalf("refusals recorded %d times, want 3", n)
	}

	// The owner prepares and saves a recovery code; now a list without their
	// address may be confirmed.
	initial, err := s.GetOwnerRecovery(ctx, owner, ep, f.session.Token)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := s.PrepareOwnerRecovery(ctx, owner, ep, f.session.Token, initial.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ConfirmOwnerRecovery(ctx, owner, ep, f.session.Token, prepared.Revision, prepared.Code); err != nil {
		t.Fatal(err)
	}
	if view, err = s.GetIPPolicyView(office, owner, ep, f.session.Token); err != nil || !view.RecoveryReady || !view.CanEdit {
		t.Fatalf("owner's view %+v %v", view, err)
	}
	if _, err := s.ConfigureIPPolicy(office, owner, ep, f.session.Token, IPPolicyInput{Enabled: true, Entries: elsewhere, Revision: view.Revision}); !errors.Is(err, domain.ErrIPPolicyLockout) {
		t.Fatalf("an unconfirmed lockout: %v", err)
	}
	view, err = s.ConfigureIPPolicy(office, owner, ep, f.session.Token, IPPolicyInput{Enabled: true, Entries: elsewhere, Revision: view.Revision, ConfirmLockout: true})
	if err != nil || view.CurrentAllowed {
		t.Fatalf("a confirmed lockout %+v %v", view, err)
	}
	if ipAuditCount(t, s, owner, ep, "enterprise.ip_allowlist.lockout_confirmed") != 1 {
		t.Fatal("the confirmed lockout was not recorded")
	}

	// Outside the list, the owner may still read it, but not change it.
	if view, err = s.GetIPPolicyView(office, owner, ep, f.session.Token); err != nil || view.CurrentAllowed || view.RepairUntil != nil {
		t.Fatalf("the locked-out owner's view %+v %v", view, err)
	}
	back := IPPolicyInput{Enabled: true, Entries: append([]domain.IPAllowlistEntry{{CIDR: "203.0.113.0/24"}}, elsewhere...), Revision: view.Revision}
	if _, err := s.ConfigureIPPolicy(office, owner, ep, f.session.Token, back); !errors.Is(err, domain.ErrEnterpriseIPNotAllowed) {
		t.Fatalf("a change from outside the list: %v", err)
	}
	if _, err := s.ConfigureIPPolicy(office, owner, ep, f.session.Token, IPPolicyInput{Revision: view.Revision}); !errors.Is(err, domain.ErrEnterpriseIPNotAllowed) {
		t.Fatalf("turning the list off from outside it: %v", err)
	}
	// Another browser of the owner, or a CLI credential, cannot use the
	// repair session; this browser can, after redeeming the code.
	if _, err := s.RedeemOwnerRecovery(ctx, owner, ep, f.session.Token, prepared.Code); err != nil {
		t.Fatal(err)
	}
	peer, err := s.issueSession(ctx, owner, "sess_", "web", "peer", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	cli, err := s.issueSession(ctx, owner, "sess_cli_", "cli", "terminal", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{peer.Token, cli.Token, ""} {
		if _, err := s.ConfigureIPPolicy(office, owner, ep, token, back); !errors.Is(err, domain.ErrEnterpriseIPNotAllowed) {
			t.Fatalf("another credential repaired the list: %v", err)
		}
	}
	if view, err = s.GetIPPolicyView(office, owner, ep, f.session.Token); err != nil || view.RepairUntil == nil {
		t.Fatalf("the repairing owner's view %+v %v", view, err)
	}
	view, err = s.ConfigureIPPolicy(office, owner, ep, f.session.Token, back)
	if err != nil || !view.CurrentAllowed {
		t.Fatalf("the repair %+v %v", view, err)
	}
	if ipAuditCount(t, s, owner, ep, "enterprise.ip_allowlist.repaired") != 1 {
		t.Fatal("the repair was not recorded")
	}

	// Turning the list off lets every address in again.
	if view, err = s.ConfigureIPPolicy(office, owner, ep, f.session.Token, IPPolicyInput{Entries: view.Entries, Revision: view.Revision}); err != nil || view.Enabled {
		t.Fatalf("turning the list off %+v %v", view, err)
	}
	if err := s.CheckRepositoryNetwork(ipAt("192.0.2.1"), repository, f.team.member.ID); err != nil {
		t.Fatalf("a list that is off refused: %v", err)
	}
	if ipAuditCount(t, s, owner, ep, "enterprise.ip_allowlist.disabled") != 1 {
		t.Fatal("turning the list off was not recorded")
	}
	// An allow-all network is accepted once confirmed, and recorded.
	if _, err := s.ConfigureIPPolicy(office, owner, ep, f.session.Token, IPPolicyInput{Enabled: true, Entries: []domain.IPAllowlistEntry{{CIDR: "0.0.0.0/0"}, {CIDR: "::/0"}}, Revision: view.Revision, ConfirmAllowAll: true}); err != nil {
		t.Fatal(err)
	}
	if ipAuditCount(t, s, owner, ep, "enterprise.ip_allowlist.allow_all_confirmed") != 1 {
		t.Fatal("the allow-all network was not recorded")
	}
}
