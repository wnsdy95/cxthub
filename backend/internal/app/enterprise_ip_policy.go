package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// An enterprise's IP allowlist. Its owners keep a list of networks; while it
// is on, every repository read and write on a repository of one of the
// enterprise's organizations is refused to a client whose address is outside
// the list (CheckRepositoryNetwork, called at each delivery adapter's
// repository authorization point). The list itself can be changed only from
// an address it holds, or by an owner who redeemed their recovery code in
// this browser within the last ten minutes (the owner repair session): the
// narrow path back in after the owner's network changes. Saving a list that
// leaves out the owner's own address needs an explicit confirmation and a
// saved recovery code to come back with.

// IPPolicyInput is a save of the list. Revision is the list's current
// revision ("" when the enterprise never had one): a stale editor is refused.
// ConfirmAllowAll accepts a network that matches every address (0.0.0.0/0,
// ::/0); ConfirmLockout accepts a list that leaves out the saving owner's
// current address, which needs a saved recovery code.
type IPPolicyInput struct {
	Enabled         bool                      `json:"enabled"`
	Entries         []domain.IPAllowlistEntry `json:"entries"`
	Revision        string                    `json:"revision"`
	ConfirmAllowAll bool                      `json:"confirm_allow_all"`
	ConfirmLockout  bool                      `json:"confirm_lockout"`
}

// WithIPDenialAudit has the refusals of IP allowlists recorded in the
// enterprise audit log (at most one per account and address every ten
// minutes). The API sets it; the MCP server's database account is read-only
// and records nothing.
func (s *IdentityService) WithIPDenialAudit() *IdentityService {
	s.ipDenialAudit = true
	return s
}

func (s *IdentityService) ipPolicyStore() (outbound.EnterpriseIPPolicyStore, error) {
	st, ok := s.repositories.(outbound.EnterpriseIPPolicyStore)
	if _, transactional := s.repositories.(outbound.IdentityTransactions); !ok || !transactional {
		return nil, domain.ErrIPPolicyUnavailable
	}
	return st, nil
}

// IPPolicyRightsMissing names the rights of migration 0199 the database
// account lacks: the API needs writes, the MCP server reads. A server
// without PostgreSQL needs none.
func (s *IdentityService) IPPolicyRightsMissing(ctx context.Context, write bool) ([]string, error) {
	st, ok := s.repositories.(outbound.EnterpriseIPPolicyStore)
	if !ok {
		return nil, nil
	}
	return st.EnterpriseIPPolicyRightsMissing(ctx, write)
}

// CheckRepositoryNetwork refuses a request on the repository when the
// enterprise that owns it (through one of its organizations) has an IP
// allowlist on and the request's client address is outside it, or could not
// be determined. Callers skip it for reads that a public repository grants
// to everyone. A list that cannot be read refuses the request too.
func (s *IdentityService) CheckRepositoryNetwork(ctx context.Context, repositoryID, actor string) error {
	st, ok := s.repositories.(outbound.EnterpriseIPPolicyStore)
	if !ok || repositoryID == "" {
		return nil
	}
	policy, err := st.RepositoryIPPolicy(ctx, repositoryID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		log.Printf("enterprise IP allowlist: read for repository %s failed: %v", repositoryID, err)
		return domain.ErrIPPolicyUnreadable
	}
	if !policy.Enforced() {
		return nil
	}
	address, set := inbound.ClientAddress(ctx)
	if set && policy.Allows(address) {
		return nil
	}
	shown := "unknown"
	if set && address.IsValid() {
		shown = address.String()
	}
	if s.ipDenialAudit {
		s.recordIPDenial(ctx, st, policy.EnterpriseID, actor, shown)
	}
	return fmt.Errorf("%w; your address %s is not on its IP allowlist — connect from an approved network, or ask an enterprise owner to add it", domain.ErrEnterpriseIPNotAllowed, shown)
}

// recordIPDenial records a refusal in the enterprise audit log, at most once
// per account and address every IPDenialAuditWindow, on all replicas
// together. A failure to record does not change the refusal; it is logged.
func (s *IdentityService) recordIPDenial(ctx context.Context, st outbound.EnterpriseIPPolicyStore, enterpriseID, actor, address string) {
	if actor == "" {
		actor = "anonymous"
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	err := s.withIdentity(ctx, func(ctx context.Context) error {
		marked, err := st.MarkEnterpriseIPDenial(ctx, enterpriseID, actor, address, time.Now(), domain.IPDenialAuditWindow)
		if err != nil || !marked {
			return err
		}
		return s.enterpriseAudit(ctx, enterpriseID, actor, "enterprise.ip_allowlist.denied", address)
	})
	if err != nil {
		log.Printf("enterprise IP allowlist: recording a refusal for enterprise %s failed: %v", enterpriseID, err)
	}
}

// ownerNetworkStanding answers, for an owner's browser session, whether the
// owner holds a saved recovery code and until when a redeemed one lets this
// browser repair the list. A CLI or MCP credential, or a server without
// owner recovery, has neither. It runs inside the identity transaction.
func (s *IdentityService) ownerNetworkStanding(ctx context.Context, actor, enterpriseID, token string) (recoveryReady bool, repairUntil *time.Time, err error) {
	st, err := s.recoveryStore()
	if err != nil || !strings.HasPrefix(token, "sess_") {
		return false, nil, nil
	}
	sess, err := s.recoveryOwner(ctx, st, actor, enterpriseID, token, false)
	if errors.Is(err, domain.ErrUnauthorized) || errors.Is(err, domain.ErrNotFound) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, err
	}
	recovery, err := st.GetOwnerRecovery(ctx, enterpriseID, actor)
	if err != nil {
		return false, nil, err
	}
	view, err := s.ownerRecoveryView(ctx, st, sess, recovery)
	if err != nil {
		return false, nil, err
	}
	return view.Ready, view.RepairUntil, nil
}

func ipPolicyView(p domain.EnterpriseIPPolicy, ctx context.Context, owner, recoveryReady bool, repairUntil *time.Time) domain.IPPolicyView {
	view := domain.IPPolicyView{Available: true, Revision: p.Revision, Enabled: p.Enabled, Entries: p.Entries, UpdatedBy: p.UpdatedBy,
		CanEdit: owner, RecoveryReady: recoveryReady, RepairUntil: repairUntil, MaxEntries: domain.IPAllowlistMaxEntries}
	if view.Entries == nil {
		view.Entries = []domain.IPAllowlistEntry{}
	}
	if !p.UpdatedAt.IsZero() {
		updated := p.UpdatedAt
		view.UpdatedAt = &updated
	}
	address, set := inbound.ClientAddress(ctx)
	view.AddressResolved = set && address.IsValid()
	if view.AddressResolved {
		view.CurrentAddress = address.String()
	}
	view.CurrentAllowed = !p.Enforced() || (view.AddressResolved && p.Allows(address))
	return view
}

// GetIPPolicyView answers the list to the enterprise's owners and admins,
// from any address: who may not reach the repositories must still be able to
// see why. token is the caller's credential, for the owner's recovery state.
func (s *IdentityService) GetIPPolicyView(ctx context.Context, actor, enterpriseID, token string) (domain.IPPolicyView, error) {
	role, ok := s.EnterpriseRoleOf(ctx, enterpriseID, actor)
	if !ok || !role.AtLeast(domain.EnterpriseAdmin) {
		return domain.IPPolicyView{}, domain.ErrForbidden
	}
	st, err := s.ipPolicyStore()
	if err != nil {
		return domain.IPPolicyView{MaxEntries: domain.IPAllowlistMaxEntries}, nil
	}
	return identityResult(ctx, s, func(ctx context.Context) (domain.IPPolicyView, error) {
		policy, err := st.GetEnterpriseIPPolicy(ctx, enterpriseID)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return domain.IPPolicyView{}, err
		}
		owner := role == domain.EnterpriseOwner
		var ready bool
		var repair *time.Time
		if owner {
			if ready, repair, err = s.ownerNetworkStanding(ctx, actor, enterpriseID, token); err != nil {
				return domain.IPPolicyView{}, err
			}
		}
		return ipPolicyView(policy, ctx, owner, ready, repair), nil
	})
}

// ConfigureIPPolicy saves the list, for the enterprise's owners. Turning a
// list on needs the Enterprise plan; changing or turning off a list in place
// does not, so a lapsed plan never strands a restriction no one can lift.
func (s *IdentityService) ConfigureIPPolicy(ctx context.Context, actor, enterpriseID, token string, in IPPolicyInput) (domain.IPPolicyView, error) {
	if err := s.requireEnterpriseOwner(ctx, actor, enterpriseID); err != nil {
		return domain.IPPolicyView{}, err
	}
	st, err := s.ipPolicyStore()
	if err != nil {
		return domain.IPPolicyView{}, err
	}
	entries, allowAll, err := domain.NormalizeIPAllowlist(in.Entries)
	if err != nil {
		return domain.IPPolicyView{}, err
	}
	if in.Enabled && len(entries) == 0 {
		return domain.IPPolicyView{}, fmt.Errorf("%w: add at least one network before turning the IP allowlist on", domain.ErrValidation)
	}
	if allowAll && !in.ConfirmAllowAll {
		return domain.IPPolicyView{}, domain.ErrIPPolicyAllowAll
	}
	address, set := inbound.ClientAddress(ctx)
	shown := "unknown"
	if set && address.IsValid() {
		shown = address.String()
	}
	return identityResult(ctx, s, func(ctx context.Context) (domain.IPPolicyView, error) {
		if err := s.requireEnterpriseOwner(ctx, actor, enterpriseID); err != nil {
			return domain.IPPolicyView{}, err
		}
		old, err := st.GetEnterpriseIPPolicy(ctx, enterpriseID)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return domain.IPPolicyView{}, err
		}
		if old.Revision != in.Revision {
			return domain.IPPolicyView{}, domain.ErrConflict
		}
		ready, repairUntil, err := s.ownerNetworkStanding(ctx, actor, enterpriseID, token)
		if err != nil {
			return domain.IPPolicyView{}, err
		}
		// From outside the list in force, only an owner repair session may
		// change it.
		repaired := false
		if old.Enforced() && !(set && old.Allows(address)) {
			if repairUntil == nil {
				return domain.IPPolicyView{}, fmt.Errorf("%w; your address %s is not on the IP allowlist, so the list can be changed only from an approved network, or in this browser within ten minutes of redeeming your owner recovery code (Identity → Owner recovery)", domain.ErrEnterpriseIPNotAllowed, shown)
			}
			repaired = true
		}
		next := domain.EnterpriseIPPolicy{EnterpriseID: enterpriseID, Revision: domain.NewID("ipp_"), Enabled: in.Enabled, Entries: entries, UpdatedBy: actor, UpdatedAt: time.Now().UTC()}
		lockout := next.Enforced() && !(set && next.Allows(address))
		if lockout && (!in.ConfirmLockout || !ready) {
			if !ready {
				return domain.IPPolicyView{}, fmt.Errorf("%w (%s); add it, or prepare and save an owner recovery code (Identity → Owner recovery) before confirming a list without it", domain.ErrIPPolicyLockout, shown)
			}
			return domain.IPPolicyView{}, fmt.Errorf("%w (%s); add it, or confirm that you will come back with your owner recovery code", domain.ErrIPPolicyLockout, shown)
		}
		if next.Enabled && !old.Enabled {
			if err := s.requireEnterpriseSettings(ctx, enterpriseID); err != nil {
				return domain.IPPolicyView{}, err
			}
		}
		if err := st.PutEnterpriseIPPolicy(ctx, next); err != nil {
			return domain.IPPolicyView{}, err
		}
		// The log says what changed: the new revision, and the address of
		// a confirmed lockout or repair. The list is read from the page.
		type entry struct{ action, target string }
		audit := []entry{}
		switch {
		case next.Enabled && !old.Enabled:
			audit = append(audit, entry{"enterprise.ip_allowlist.enabled", next.Revision})
		case !next.Enabled && old.Enabled:
			audit = append(audit, entry{"enterprise.ip_allowlist.disabled", next.Revision})
		default:
			audit = append(audit, entry{"enterprise.ip_allowlist.changed", next.Revision})
		}
		if allowAll {
			audit = append(audit, entry{"enterprise.ip_allowlist.allow_all_confirmed", next.Revision})
		}
		if lockout {
			audit = append(audit, entry{"enterprise.ip_allowlist.lockout_confirmed", shown})
		}
		if repaired {
			audit = append(audit, entry{"enterprise.ip_allowlist.repaired", shown})
		}
		for _, e := range audit {
			if err := s.enterpriseAudit(ctx, enterpriseID, actor, e.action, e.target); err != nil {
				return domain.IPPolicyView{}, err
			}
		}
		return ipPolicyView(next, ctx, true, ready, repairUntil), nil
	})
}
