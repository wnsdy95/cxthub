package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// SCIM 2.0 provisioning of an enterprise. Its owners create bearer tokens for
// the identity provider, which then provisions identities: the provider's
// subject for a person (externalId) and user name. A provisioned identity is
// not an account. It is linked to the CXTHub account whose OIDC or SAML
// binding in the enterprise has that same verified subject, and that account
// is a member of the enterprise while the identity is active. Matching e-mail
// or user name never links an account. Deactivating or deleting an identity
// removes its account's memberships in the enterprise and its organizations
// and revokes the account's CLI and MCP identity approvals for the
// enterprise; the account and its data stay. Every change commits with its
// audit events in the identity transaction.

// scimIdentitiesShown is how many identities the settings page lists.
const scimIdentitiesShown = 200

type scimConfig struct {
	origin string
}

// WithSCIM serves SCIM; origin is the public origin of the API and web app,
// from which the enterprises' SCIM base URLs are formed.
func (s *IdentityService) WithSCIM(origin string) *IdentityService {
	s.scim = &scimConfig{origin: strings.TrimRight(origin, "/")}
	return s
}

func (s *IdentityService) scimStore() (outbound.EnterpriseSCIMStore, error) {
	st, ok := s.repositories.(outbound.EnterpriseSCIMStore)
	if !ok || s.scim == nil {
		return nil, domain.ErrSCIMUnavailable
	}
	return st, nil
}

// SCIMBaseURL is the enterprise's SCIM service base URL.
func (s *IdentityService) SCIMBaseURL(enterpriseID string) string {
	if s.scim == nil {
		return ""
	}
	return s.scim.origin + "/api/v1/scim/v2/enterprises/" + enterpriseID
}

// SCIMTokenCreated is a new token: Token appears in this answer only.
type SCIMTokenCreated struct {
	Token  string           `json:"token"`
	Record domain.SCIMToken `json:"record"`
}

// GetSCIMView answers the enterprise's SCIM settings to its owners and
// admins: the tokens (never the tokens themselves) and the provisioned
// identities with their link state.
func (s *IdentityService) GetSCIMView(ctx context.Context, actor, enterpriseID string) (domain.SCIMView, error) {
	if err := s.requireEnterpriseAdmin(ctx, actor, enterpriseID); err != nil {
		return domain.SCIMView{}, err
	}
	view := domain.SCIMView{Tokens: []domain.SCIMToken{}, Identities: []domain.SCIMIdentityView{}}
	st, err := s.scimStore()
	if err != nil {
		return view, nil
	}
	enterprises, err := s.enterpriseStore()
	if err != nil {
		return view, err
	}
	e, err := enterprises.GetEnterprise(ctx, enterpriseID)
	if err != nil {
		return view, err
	}
	view.Available, view.BaseURL = true, s.SCIMBaseURL(enterpriseID)
	view.JoinURL = s.scim.origin + "/enterprises/" + e.Slug + "/join"
	tokens, err := st.ListSCIMTokens(ctx, enterpriseID)
	if err != nil {
		return view, err
	}
	view.Tokens = append(view.Tokens, tokens...)
	users, total, err := st.ListSCIMUsers(ctx, enterpriseID, domain.SCIMFilter{}, 0, scimIdentitiesShown)
	if err != nil {
		return view, err
	}
	view.Total = total
	for _, u := range users {
		item := domain.SCIMIdentityView{ID: u.ID, UserName: u.UserName, DisplayName: u.Profile.DisplayName, Active: u.Active, LinkedAt: u.LinkedAt,
			DeprovisionedAt: u.DeprovisionedAt, UpdatedAt: u.UpdatedAt}
		switch {
		case !u.Active:
			item.State = "deactivated"
		case u.LinkedUserID != "":
			item.State = "linked"
		default:
			item.State = "pending"
		}
		if u.LinkedUserID != "" {
			if user, err := s.repositories.GetUser(ctx, u.LinkedUserID); err == nil {
				user.Email = ""
				item.LinkedUser = &user
			}
			if !u.Active {
				if item.RemainingAccess, err = s.scimRemainingAccess(ctx, enterpriseID, u.LinkedUserID); err != nil {
					return view, err
				}
			}
		}
		view.Identities = append(view.Identities, item)
	}
	return view, nil
}

// CreateSCIMToken creates a token for the identity provider, for the
// enterprise's owners, while it has the Enterprise subscription.
func (s *IdentityService) CreateSCIMToken(ctx context.Context, actor, enterpriseID, name string) (SCIMTokenCreated, error) {
	if err := s.requireEnterpriseOwner(ctx, actor, enterpriseID); err != nil {
		return SCIMTokenCreated{}, err
	}
	st, err := s.scimStore()
	if err != nil {
		return SCIMTokenCreated{}, err
	}
	name, err = domain.NormalizeSCIMTokenName(name)
	if err != nil {
		return SCIMTokenCreated{}, err
	}
	return identityResult(ctx, s, func(ctx context.Context) (SCIMTokenCreated, error) {
		if err := s.requireEnterpriseOwner(ctx, actor, enterpriseID); err != nil {
			return SCIMTokenCreated{}, err
		}
		if err := s.requireEnterpriseSettings(ctx, enterpriseID); err != nil {
			return SCIMTokenCreated{}, err
		}
		tokens, err := st.ListSCIMTokens(ctx, enterpriseID)
		if err != nil {
			return SCIMTokenCreated{}, err
		}
		active := 0
		for _, t := range tokens {
			if t.RevokedAt == nil {
				active++
			}
		}
		if active >= domain.SCIMActiveTokens {
			return SCIMTokenCreated{}, fmt.Errorf("%w: an enterprise holds at most %d SCIM tokens; revoke one first", domain.ErrConflict, domain.SCIMActiveTokens)
		}
		raw, token := domain.NewSCIMToken(enterpriseID, name, actor, time.Now().UTC())
		if err := st.CreateSCIMToken(ctx, token); err != nil {
			return SCIMTokenCreated{}, err
		}
		if err := s.enterpriseAudit(ctx, enterpriseID, actor, "enterprise.scim.token_created", token.ID); err != nil {
			return SCIMTokenCreated{}, err
		}
		return SCIMTokenCreated{Token: raw, Record: token}, nil
	})
}

// RevokeSCIMToken revokes a token, for the enterprise's owners, with or
// without the subscription. The token never works again.
func (s *IdentityService) RevokeSCIMToken(ctx context.Context, actor, enterpriseID, tokenID string) error {
	if err := s.requireEnterpriseOwner(ctx, actor, enterpriseID); err != nil {
		return err
	}
	st, err := s.scimStore()
	if err != nil {
		return err
	}
	if domain.ValidateSCIMTokenID(tokenID) != nil {
		return domain.ErrNotFound
	}
	return s.withIdentity(ctx, func(ctx context.Context) error {
		if err := s.requireEnterpriseOwner(ctx, actor, enterpriseID); err != nil {
			return err
		}
		if err := st.RevokeSCIMToken(ctx, enterpriseID, tokenID, actor, time.Now().UTC()); err != nil {
			return err
		}
		return s.enterpriseAudit(ctx, enterpriseID, actor, "enterprise.scim.token_revoked", tokenID)
	})
}

// AuthenticateSCIM answers the token a SCIM request carries, which must be
// an unrevoked token of that enterprise, and records its use. Any other
// token, including another enterprise's, is unauthorized.
func (s *IdentityService) AuthenticateSCIM(ctx context.Context, enterpriseID, raw string) (domain.SCIMToken, error) {
	st, err := s.scimStore()
	if err != nil {
		return domain.SCIMToken{}, err
	}
	if !domain.ValidSCIMTokenSyntax(raw) || domain.ValidateEnterpriseID(enterpriseID) != nil {
		return domain.SCIMToken{}, domain.ErrUnauthorized
	}
	token, err := st.SCIMTokenByHash(ctx, domain.HashToken(raw))
	if errors.Is(err, domain.ErrNotFound) {
		return domain.SCIMToken{}, domain.ErrUnauthorized
	}
	if err != nil {
		return domain.SCIMToken{}, err
	}
	if token.EnterpriseID != enterpriseID || token.RevokedAt != nil {
		return domain.SCIMToken{}, domain.ErrUnauthorized
	}
	enterprises, err := s.enterpriseStore()
	if err != nil {
		return domain.SCIMToken{}, err
	}
	if _, err := enterprises.GetEnterprise(ctx, enterpriseID); errors.Is(err, domain.ErrNotFound) {
		return domain.SCIMToken{}, domain.ErrUnauthorized
	} else if err != nil {
		return domain.SCIMToken{}, err
	}
	if err := st.TouchSCIMToken(ctx, token.ID, time.Now().UTC()); err != nil {
		return domain.SCIMToken{}, err
	}
	return token, nil
}

// scimActor is who a SCIM change is recorded as: the token in the
// enterprise's audit log, and the owner who created it where an account
// must be named (an organization's audit log).
type scimActor struct{ audit, account string }

func scimActorOf(token domain.SCIMToken) scimActor {
	return scimActor{audit: token.Actor(), account: token.CreatedBy}
}

// scimToken checks again, inside a transaction, that the token is current.
func (s *IdentityService) scimToken(ctx context.Context, st outbound.EnterpriseSCIMStore, token domain.SCIMToken) error {
	current, err := st.SCIMTokenByHash(ctx, token.Hash)
	if err != nil || current.ID != token.ID || current.EnterpriseID != token.EnterpriseID || current.RevokedAt != nil {
		return domain.ErrUnauthorized
	}
	return nil
}

// ListSCIMUsers answers a page of the enterprise's identities: startIndex
// is 1-based, count at most SCIMMaxResults.
func (s *IdentityService) ListSCIMUsers(ctx context.Context, token domain.SCIMToken, filter domain.SCIMFilter, startIndex, count int) ([]domain.SCIMUser, int, error) {
	st, err := s.scimStore()
	if err != nil {
		return nil, 0, err
	}
	if filter.Attribute == "id" && domain.ValidateSCIMUserID(filter.Value) != nil {
		return []domain.SCIMUser{}, 0, nil
	}
	return st.ListSCIMUsers(ctx, token.EnterpriseID, filter, max(startIndex, 1)-1, min(max(count, 0), domain.SCIMMaxResults))
}

func (s *IdentityService) GetSCIMUser(ctx context.Context, token domain.SCIMToken, id string) (domain.SCIMUser, error) {
	st, err := s.scimStore()
	if err != nil {
		return domain.SCIMUser{}, err
	}
	return st.GetSCIMUser(ctx, token.EnterpriseID, id)
}

// scimUniqueness turns a unique-constraint conflict into SCIM's 409.
func scimUniqueness(err error) error {
	if errors.Is(err, domain.ErrConflict) && strings.Contains(err.Error(), "unique") {
		return &domain.SCIMError{Status: 409, Type: "uniqueness", Detail: "another identity of this enterprise has this userName or externalId"}
	}
	return err
}

// CreateSCIMUser provisions an identity. If an OIDC or SAML binding of the
// enterprise already has its subject, the binding's account is linked and
// joins the enterprise.
func (s *IdentityService) CreateSCIMUser(ctx context.Context, token domain.SCIMToken, in domain.SCIMUser) (domain.SCIMUser, error) {
	st, err := s.scimStore()
	if err != nil {
		return domain.SCIMUser{}, err
	}
	if err := in.Validate(); err != nil {
		return domain.SCIMUser{}, err
	}
	return identityResult(ctx, s, func(ctx context.Context) (domain.SCIMUser, error) {
		if err := s.scimToken(ctx, st, token); err != nil {
			return domain.SCIMUser{}, err
		}
		now := time.Now().UTC()
		next := domain.SCIMUser{ID: domain.NewID("scimu_"), EnterpriseID: token.EnterpriseID, ExternalID: in.ExternalID, UserName: in.UserName, Active: in.Active,
			Profile: in.Profile, Version: 1, CreatedAt: now, UpdatedAt: now}
		if err := s.reconcileSCIMLink(ctx, st, scimActorOf(token), domain.SCIMUser{}, &next, now); err != nil {
			return domain.SCIMUser{}, err
		}
		if err := st.PutSCIMUser(ctx, next); err != nil {
			return domain.SCIMUser{}, scimUniqueness(err)
		}
		if err := s.enterpriseAudit(ctx, token.EnterpriseID, token.Actor(), "enterprise.scim.user_provisioned", next.ID); err != nil {
			return domain.SCIMUser{}, err
		}
		return next, s.auditSCIMLink(ctx, token.Actor(), domain.SCIMUser{}, next)
	})
}

// ReplaceSCIMUser replaces an identity's attributes (PUT).
func (s *IdentityService) ReplaceSCIMUser(ctx context.Context, token domain.SCIMToken, id, ifMatch string, in domain.SCIMUser) (domain.SCIMUser, error) {
	if err := in.Validate(); err != nil {
		return domain.SCIMUser{}, err
	}
	return s.changeSCIMUser(ctx, token, id, ifMatch, func(old domain.SCIMUser) (domain.SCIMUser, error) {
		next := old
		next.ExternalID, next.UserName, next.Active, next.Profile = in.ExternalID, in.UserName, in.Active, in.Profile
		return next, nil
	})
}

// PatchSCIMUser applies a PATCH, all of it or nothing.
func (s *IdentityService) PatchSCIMUser(ctx context.Context, token domain.SCIMToken, id, ifMatch string, ops []domain.SCIMPatchOperation) (domain.SCIMUser, error) {
	return s.changeSCIMUser(ctx, token, id, ifMatch, func(old domain.SCIMUser) (domain.SCIMUser, error) {
		return domain.ApplySCIMPatch(old, ops)
	})
}

func (s *IdentityService) changeSCIMUser(ctx context.Context, token domain.SCIMToken, id, ifMatch string, change func(domain.SCIMUser) (domain.SCIMUser, error)) (domain.SCIMUser, error) {
	st, err := s.scimStore()
	if err != nil {
		return domain.SCIMUser{}, err
	}
	return identityResult(ctx, s, func(ctx context.Context) (domain.SCIMUser, error) {
		if err := s.scimToken(ctx, st, token); err != nil {
			return domain.SCIMUser{}, err
		}
		old, err := st.GetSCIMUser(ctx, token.EnterpriseID, id)
		if err != nil {
			return domain.SCIMUser{}, err
		}
		if !old.MatchesETag(ifMatch) {
			return domain.SCIMUser{}, domain.ErrSCIMPrecondition
		}
		next, err := change(old)
		if err != nil {
			return domain.SCIMUser{}, err
		}
		if next.ExternalID == old.ExternalID && next.UserName == old.UserName && next.Active == old.Active && scimSameProfile(next.Profile, old.Profile) {
			return old, nil
		}
		now := time.Now().UTC()
		next.Version, next.UpdatedAt = old.Version+1, now
		if err := s.reconcileSCIMLink(ctx, st, scimActorOf(token), old, &next, now); err != nil {
			return domain.SCIMUser{}, err
		}
		if err := st.PutSCIMUser(ctx, next); err != nil {
			return domain.SCIMUser{}, scimUniqueness(err)
		}
		action := "enterprise.scim.user_updated"
		switch {
		case old.Active && !next.Active:
			action = "enterprise.scim.user_deactivated"
		case !old.Active && next.Active:
			action = "enterprise.scim.user_reactivated"
		}
		if err := s.enterpriseAudit(ctx, token.EnterpriseID, token.Actor(), action, next.ID); err != nil {
			return domain.SCIMUser{}, err
		}
		if err := s.auditSCIMLink(ctx, token.Actor(), old, next); err != nil {
			return domain.SCIMUser{}, err
		}
		if next.Active && next.LinkedUserID != "" && (!old.Active || next.LinkedUserID != old.LinkedUserID) {
			return next, s.personGroupAccess(ctx, token.EnterpriseID, scimActorOf(token), next.LinkedUserID, false)
		}
		return next, nil
	})
}

func scimSameProfile(a, b domain.SCIMProfile) bool {
	if a.DisplayName != b.DisplayName || a.Name != b.Name || len(a.Emails) != len(b.Emails) {
		return false
	}
	for i := range a.Emails {
		if a.Emails[i] != b.Emails[i] {
			return false
		}
	}
	return true
}

// DeleteSCIMUser deletes an identity: its account's access in the
// enterprise is removed first, as for deactivation, and it leaves its
// groups.
func (s *IdentityService) DeleteSCIMUser(ctx context.Context, token domain.SCIMToken, id, ifMatch string) error {
	st, groups, err := s.scimGroupStore()
	if err != nil {
		return err
	}
	return s.withIdentity(ctx, func(ctx context.Context) error {
		if err := s.scimToken(ctx, st, token); err != nil {
			return err
		}
		old, err := st.GetSCIMUser(ctx, token.EnterpriseID, id)
		if err != nil {
			return err
		}
		if !old.MatchesETag(ifMatch) {
			return domain.ErrSCIMPrecondition
		}
		if old.Active && old.LinkedUserID != "" {
			if err := s.deprovisionSCIMAccount(ctx, token.EnterpriseID, scimActorOf(token), old.ID, old.LinkedUserID); err != nil {
				return err
			}
		}
		if err := groups.RemoveIdentityGroupSubject(ctx, token.EnterpriseID, domain.IdentityGroupSCIM, id, time.Now().UTC()); err != nil {
			return err
		}
		if err := st.DeleteSCIMUser(ctx, token.EnterpriseID, id); err != nil {
			return err
		}
		return s.enterpriseAudit(ctx, token.EnterpriseID, token.Actor(), "enterprise.scim.user_deleted", id)
	})
}

// reconcileSCIMLink sets next's link and grants or removes the access that
// the change from old to next implies. The link follows the verified
// binding whose subject is next's externalId; an account already linked to
// another identity of the enterprise is not linked twice.
func (s *IdentityService) reconcileSCIMLink(ctx context.Context, st outbound.EnterpriseSCIMStore, by scimActor, old domain.SCIMUser, next *domain.SCIMUser, now time.Time) error {
	if next.ExternalID != old.ExternalID || old.LinkedUserID == "" {
		next.LinkedUserID, next.LinkedAt = "", nil
		account, err := s.scimBindingAccount(ctx, st, next.EnterpriseID, next.ExternalID, next.ID)
		if err != nil {
			return err
		}
		if account != "" {
			next.LinkedUserID, next.LinkedAt = account, &now
		}
	}
	if old.Active && old.LinkedUserID != "" && (!next.Active || next.LinkedUserID != old.LinkedUserID) {
		if err := s.deprovisionSCIMAccount(ctx, next.EnterpriseID, by, next.ID, old.LinkedUserID); err != nil {
			return err
		}
		next.DeprovisionedAt = &now
	}
	if next.Active && next.LinkedUserID != "" && (!old.Active || next.LinkedUserID != old.LinkedUserID) {
		return s.grantSCIMAccount(ctx, next.EnterpriseID, by.audit, next.LinkedUserID)
	}
	return nil
}

// scimBindingAccount answers the account whose binding in the enterprise has
// subject, unless another identity (not self) is linked to it already.
func (s *IdentityService) scimBindingAccount(ctx context.Context, st outbound.EnterpriseSCIMStore, enterpriseID, subject, self string) (string, error) {
	bindings, err := st.FederationIdentitiesBySubject(ctx, enterpriseID, subject)
	if err != nil {
		return "", err
	}
	for _, b := range bindings {
		other, err := st.SCIMUserByLinkedUser(ctx, enterpriseID, b.UserID)
		if errors.Is(err, domain.ErrNotFound) || err == nil && other.ID == self {
			return b.UserID, nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", nil
}

func (s *IdentityService) auditSCIMLink(ctx context.Context, actor string, old, next domain.SCIMUser) error {
	if next.LinkedUserID == "" || next.LinkedUserID == old.LinkedUserID {
		return nil
	}
	return s.enterpriseAudit(ctx, next.EnterpriseID, actor, "enterprise.scim.user_linked", next.ID+":"+next.LinkedUserID)
}

// grantSCIMAccount makes the account a member of the enterprise, keeping a
// role it already holds.
func (s *IdentityService) grantSCIMAccount(ctx context.Context, enterpriseID, actor, user string) error {
	if _, member := s.EnterpriseRoleOf(ctx, enterpriseID, user); member {
		return nil
	}
	enterprises, err := s.enterpriseStore()
	if err != nil {
		return err
	}
	if err := enterprises.PutEnterpriseMember(ctx, domain.EnterpriseMembership{EnterpriseID: enterpriseID, UserID: user, Role: domain.EnterpriseMember, CreatedAt: time.Now().UTC()}); err != nil {
		return err
	}
	return s.enterpriseAudit(ctx, enterpriseID, actor, "enterprise.scim.member_added", user)
}

// deprovisionSCIMAccount removes the account's access in the enterprise:
// its memberships in the enterprise's organizations (with their teams and
// its direct grants on their repositories), its membership in the
// enterprise, and its CLI and MCP identity approvals for the enterprise.
// The last owner of the enterprise or of an organization keeps that role,
// and the creator of an organization repository keeps that repository:
// both are recorded (enterprise.scim.deprovision_kept) and shown in
// settings, so that an owner resolves them. Nothing of the account or its
// data is deleted.
//
// Organization audit events name an account as their actor: the owner who
// created the token, with the token in the reason.
func (s *IdentityService) deprovisionSCIMAccount(ctx context.Context, enterpriseID string, by scimActor, identityID, user string) error {
	actor := by.audit
	enterprises, err := s.enterpriseStore()
	if err != nil {
		return err
	}
	orgs, err := enterprises.ListEnterpriseOrganizations(ctx, enterpriseID)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	for _, org := range orgs {
		role, member := s.OrganizationRoleOf(ctx, org.ID, user)
		repositories, err := s.organization.ListRepositoriesForNamespace(ctx, org.NamespaceID)
		if err != nil {
			return err
		}
		for _, repository := range repositories {
			if repository.OwnerID == user {
				if err := s.enterpriseAudit(ctx, enterpriseID, actor, "enterprise.scim.deprovision_kept", "repository:"+repository.ID+":"+user); err != nil {
					return err
				}
				continue
			}
			if ok, err := s.repositories.IsMember(ctx, repository.ID, user); err != nil {
				return err
			} else if ok {
				if err := s.repositories.RemoveMember(ctx, repository.ID, user); err != nil {
					return err
				}
			}
		}
		if !member {
			continue
		}
		if role == domain.OrganizationOwner {
			last, err := s.lastOrganizationOwner(ctx, org.ID)
			if err != nil {
				return err
			}
			if last {
				if err := s.enterpriseAudit(ctx, enterpriseID, actor, "enterprise.scim.deprovision_kept", "organization:"+org.ID+":"+user); err != nil {
					return err
				}
				continue
			}
		}
		if err := s.checkOrganizationDocumentIdentities(ctx, org.ID); err != nil {
			return err
		}
		audit := organizationAudit(ctx, org.ID, by.account, "organization.member.removed", "user", user, "deprovisioned by SCIM ("+by.audit+") in enterprise "+enterpriseID, now)
		if err := s.organization.RemoveOrganizationMemberWithAudit(ctx, org.ID, user, audit); err != nil {
			return err
		}
	}
	// What was deleted in the enterprise and may be restored forgets the
	// account too.
	if store, err := s.deletionStore(); err == nil {
		created, err := store.ForgetArchivedAccount(ctx, enterpriseID, user)
		if err != nil {
			return err
		}
		for _, what := range created {
			action, target := "enterprise.scim.deprovision_kept", user
			if what.Heir != "" {
				action, target = "enterprise.scim.deleted_repository_moved", what.Heir
			}
			if err := s.enterpriseAudit(ctx, enterpriseID, actor, action, string(what.Kind)+":"+what.ID+":"+target); err != nil {
				return err
			}
		}
	}
	if role, member := s.EnterpriseRoleOf(ctx, enterpriseID, user); member {
		kept := false
		if role == domain.EnterpriseOwner {
			members, err := enterprises.ListEnterpriseMembers(ctx, enterpriseID)
			if err != nil {
				return err
			}
			owners := 0
			for _, m := range members {
				if m.Role == domain.EnterpriseOwner {
					owners++
				}
			}
			kept = owners <= 1
		}
		if kept {
			if err := s.enterpriseAudit(ctx, enterpriseID, actor, "enterprise.scim.deprovision_kept", "enterprise:"+enterpriseID+":"+user); err != nil {
				return err
			}
		} else {
			if err := enterprises.RemoveEnterpriseMember(ctx, enterpriseID, user); err != nil {
				return err
			}
			if err := s.invalidateOwnerRecovery(ctx, enterpriseID, user); err != nil {
				return err
			}
		}
	}
	if assurances, ok := s.repositories.(outbound.CredentialAssurances); ok {
		approvals, err := assurances.ListCredentialAssurances(ctx, enterpriseID, user)
		if err != nil {
			return err
		}
		for _, a := range approvals {
			if a.RevokedAt != nil {
				continue
			}
			a.RevokedAt = &now
			if err := assurances.PutCredentialAssurance(ctx, a); err != nil {
				return err
			}
			if err := s.enterpriseAudit(ctx, enterpriseID, actor, "enterprise.credential.revoked", a.CredentialID); err != nil {
				return err
			}
		}
	}
	return s.enterpriseAudit(ctx, enterpriseID, actor, "enterprise.scim.deprovisioned", identityID+":"+user)
}

func (s *IdentityService) lastOrganizationOwner(ctx context.Context, organizationID string) (bool, error) {
	members, err := s.organization.ListOrganizationMembers(ctx, organizationID)
	if err != nil {
		return false, err
	}
	owners := 0
	for _, m := range members {
		if m.Role == domain.OrganizationOwner {
			owners++
		}
	}
	return owners <= 1, nil
}

// scimRemainingAccess lists what the account still holds in the enterprise.
func (s *IdentityService) scimRemainingAccess(ctx context.Context, enterpriseID, user string) ([]string, error) {
	var out []string
	if role, ok := s.EnterpriseRoleOf(ctx, enterpriseID, user); ok {
		out = append(out, "enterprise:"+string(role))
	}
	enterprises, err := s.enterpriseStore()
	if err != nil {
		return nil, err
	}
	orgs, err := enterprises.ListEnterpriseOrganizations(ctx, enterpriseID)
	if err != nil {
		return nil, err
	}
	for _, org := range orgs {
		if role, ok := s.OrganizationRoleOf(ctx, org.ID, user); ok {
			out = append(out, "organization:"+org.Slug+":"+string(role))
		}
		repositories, err := s.organization.ListRepositoriesForNamespace(ctx, org.NamespaceID)
		if err != nil {
			return nil, err
		}
		for _, repository := range repositories {
			if repository.OwnerID == user {
				out = append(out, "repository:"+org.Slug+"/"+repository.Slug+":creator")
			}
		}
	}
	return out, nil
}

// linkSCIMBinding runs in the identity transaction that stores a verified
// OIDC or SAML binding: an active identity of the enterprise with the
// binding's subject is linked to the binding's account, which joins the
// enterprise. A server without SCIM, or a subject no identity has, links
// nothing.
func (s *IdentityService) linkSCIMBinding(ctx context.Context, binding domain.FederationIdentity) error {
	st, err := s.scimStore()
	if err != nil {
		return nil
	}
	u, err := st.SCIMUserByExternalID(ctx, binding.EnterpriseID, binding.Subject)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if u.LinkedUserID != "" {
		return nil
	}
	if _, err := st.SCIMUserByLinkedUser(ctx, binding.EnterpriseID, binding.UserID); err == nil {
		return nil
	} else if !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	now := time.Now().UTC()
	old := u
	u.LinkedUserID, u.LinkedAt, u.Version, u.UpdatedAt = binding.UserID, &now, u.Version+1, now
	if u.Active {
		if err := s.grantSCIMAccount(ctx, binding.EnterpriseID, binding.UserID, binding.UserID); err != nil {
			return err
		}
	}
	if err := st.PutSCIMUser(ctx, u); err != nil {
		return err
	}
	if err := s.auditSCIMLink(ctx, binding.UserID, old, u); err != nil || !u.Active {
		return err
	}
	return s.personGroupAccess(ctx, binding.EnterpriseID, scimActor{audit: binding.UserID, account: binding.UserID}, binding.UserID, false)
}

// federationAdmits says whether the account may start or complete an OIDC
// or SAML verification in the enterprise: a member of it or of one of its
// organizations, or anyone while the enterprise has an active provisioned
// identity no account is linked to yet. Completion then admits the latter
// only if the verified subject links them (scimLinkAdmits).
func (s *IdentityService) federationAdmits(ctx context.Context, enterpriseID, user string) bool {
	if s.canReadEnterprise(ctx, enterpriseID, user) {
		return true
	}
	st, err := s.scimStore()
	if err != nil {
		return false
	}
	pending, err := st.HasPendingSCIMUsers(ctx, enterpriseID)
	return err == nil && pending
}

// SCIMJoin is what a person signed in to CXTHub, who is not yet a member,
// learns of an enterprise whose identity provider provisions people: enough
// to verify with it.
type SCIMJoin struct {
	EnterpriseID string `json:"enterprise_id"`
	Name         string `json:"name"`
	Slug         string `json:"slug"`
	Member       bool   `json:"member"`
	OIDC         bool   `json:"oidc"`
	SAML         bool   `json:"saml"`
}

// GetSCIMJoin answers the join page of an enterprise: to its members, and
// to anyone while it has a provisioned identity waiting for its account.
func (s *IdentityService) GetSCIMJoin(ctx context.Context, actor, slug string) (SCIMJoin, error) {
	enterprises, err := s.enterpriseStore()
	if err != nil {
		return SCIMJoin{}, err
	}
	e, err := enterprises.GetEnterpriseBySlug(ctx, slug)
	if err != nil {
		return SCIMJoin{}, domain.ErrNotFound
	}
	member := s.canReadEnterprise(ctx, e.ID, actor)
	if !member && !s.federationAdmits(ctx, e.ID, actor) {
		return SCIMJoin{}, domain.ErrNotFound
	}
	out := SCIMJoin{EnterpriseID: e.ID, Name: e.Name, Slug: e.Slug, Member: member}
	if st, ok := s.repositories.(outbound.FederationStore); ok && s.federation != nil {
		_, err := st.GetOIDCConnection(ctx, e.ID)
		out.OIDC = err == nil
	}
	if st, ok := s.repositories.(outbound.SAMLStore); ok && s.saml != nil {
		_, err := st.GetSAMLConnection(ctx, e.ID)
		out.SAML = err == nil
	}
	return out, nil
}

// admitFederationBinding runs after a verified binding is stored: it links
// a provisioned identity with the binding's subject, and then refuses (and
// so rolls back) a binding whose account is still neither a member of the
// enterprise nor of one of its organizations.
func (s *IdentityService) admitFederationBinding(ctx context.Context, binding domain.FederationIdentity) error {
	if err := s.linkSCIMBinding(ctx, binding); err != nil {
		return err
	}
	if !s.canReadEnterprise(ctx, binding.EnterpriseID, binding.UserID) {
		return domain.ErrForbidden
	}
	return nil
}
