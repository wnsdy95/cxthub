package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// SpaceDeletionBilling stops, at the payment provider, a paid plan of a
// repository, organization or enterprise being deleted. BillingService is
// one; without one, nothing with a live PayPal subscription can be deleted.
type SpaceDeletionBilling interface {
	// PauseForDeletion suspends a subscription, recorded as pause; false
	// when it has ended or was never active, and nothing can come back.
	PauseForDeletion(ctx context.Context, subscriptionID string, pause domain.BillingPause) (bool, error)
	// ReleaseForDeletion lets go on what was suspended for a deletion that
	// was not committed.
	ReleaseForDeletion(ctx context.Context, deletionID string) error
}

// SetSpaceDeletionBilling sets what stops the paid plans of what is
// deleted.
func (s *IdentityService) SetSpaceDeletionBilling(billing SpaceDeletionBilling) {
	s.deletionBilling = billing
}

// deletionScope is what one deletion deletes: an enterprise with its
// organizations, an organization with its repositories, or one repository.
// The billing subjects are those of each, whose subscriptions end.
type deletionScope struct {
	enterprise    *domain.Enterprise
	organizations []domain.Organization
	// enterpriseOf is the enterprise of the deleted organization, when it
	// is in one and is not deleted with it.
	enterpriseOf   *domain.Enterprise
	repositories   []domain.Repository
	organizationOf map[string]string
	subjects       []domain.BillingSubject
}

func (s *IdentityService) spaceDeletionStore() (outbound.SpaceDeletionStore, bool) {
	st, ok := s.repositories.(outbound.SpaceDeletionStore)
	if !ok {
		return nil, false
	}
	_, transactional := s.repositories.(outbound.IdentityTransactions)
	return st, transactional
}

// repositoryDeletionAuthority reads what an account holds over a repository
// that decides whether it may delete it (domain.CanDeleteRepository).
func (s *IdentityService) repositoryDeletionAuthority(ctx context.Context, actor string, repository domain.Repository) (domain.RepositoryDeletionAuthority, error) {
	var authority domain.RepositoryDeletionAuthority
	if actor == "" {
		return authority, domain.ErrUnauthorized
	}
	var namespace domain.Namespace
	if repository.OwnerNamespaceID != "" && s.organization != nil {
		ns, err := s.organization.GetNamespace(ctx, repository.OwnerNamespaceID)
		if err != nil {
			return authority, err
		}
		namespace = ns
	}
	if namespace.Kind != domain.NamespaceOrganization {
		authority.Personal = true
		authority.SpaceUser = namespace.Kind == domain.NamespaceUser && namespace.UserID == actor ||
			namespace.ID == "" && repository.OwnerID == actor
		return authority, nil
	}
	authority.RepositoryOwner = s.IsOwner(ctx, repository.ID, actor)
	if role, ok := s.OrganizationRoleOf(ctx, namespace.OrganizationID, actor); ok {
		authority.OrganizationRole = role
	}
	if enterprise, err := s.organizationEnterprise(ctx, namespace.OrganizationID); err != nil {
		return authority, err
	} else if enterprise != nil {
		if role, ok := s.EnterpriseRoleOf(ctx, enterprise.ID, actor); ok {
			authority.EnterpriseRole = role
		}
	}
	member, err := s.repositories.IsMember(ctx, repository.ID, actor)
	if err != nil {
		return authority, err
	}
	authority.RepositoryMember = member
	return authority, nil
}

// organizationEnterprise answers the enterprise an organization is in, nil
// when none.
func (s *IdentityService) organizationEnterprise(ctx context.Context, organizationID string) (*domain.Enterprise, error) {
	st, err := s.enterpriseStore()
	if err != nil {
		return nil, nil
	}
	enterprise, err := st.OrganizationEnterprise(ctx, organizationID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &enterprise, nil
}

// repositoryDeletionName is the name typed to confirm a repository's
// deletion: its space's slug and its own.
func (s *IdentityService) repositoryDeletionName(ctx context.Context, repository domain.Repository) string {
	space := repository.OwnerUsername
	if repository.OwnerNamespaceID != "" && s.organization != nil {
		if ns, err := s.organization.GetNamespace(ctx, repository.OwnerNamespaceID); err == nil {
			space = ns.Slug
		}
	}
	return space + "/" + repository.Slug
}

// CanDeleteRepository says whether an account may delete a repository.
func (s *IdentityService) CanDeleteRepository(ctx context.Context, repositoryID, actor string) bool {
	if _, ok := s.spaceDeletionStore(); !ok {
		return false
	}
	repository, err := s.repositories.GetRepository(ctx, repositoryID)
	if err != nil {
		return false
	}
	authority, err := s.repositoryDeletionAuthority(ctx, actor, repository)
	return err == nil && domain.CanDeleteRepository(authority)
}

// CanDeleteOrganization says whether an account may delete an organization.
func (s *IdentityService) CanDeleteOrganization(ctx context.Context, organizationID, actor string) bool {
	if _, ok := s.spaceDeletionStore(); !ok || s.organization == nil || actor == "" {
		return false
	}
	_, err := s.organizationDeletionScope(ctx, actor, organizationID, nil)
	return err == nil
}

// CanDeleteEnterprise says whether an account may delete an enterprise.
func (s *IdentityService) CanDeleteEnterprise(ctx context.Context, enterpriseID, actor string) bool {
	if _, ok := s.spaceDeletionStore(); !ok || actor == "" {
		return false
	}
	_, err := s.enterpriseDeletionScope(ctx, actor, enterpriseID, nil)
	return err == nil
}

// repositoryDeletionScope decides whether actor may delete a repository, and
// whether confirm, when given, is its name.
func (s *IdentityService) repositoryDeletionScope(ctx context.Context, actor, repositoryID string, confirm *string) (deletionScope, error) {
	repository, err := s.repositories.GetRepository(ctx, repositoryID)
	if err != nil {
		return deletionScope{}, err
	}
	authority, err := s.repositoryDeletionAuthority(ctx, actor, repository)
	if err != nil {
		return deletionScope{}, err
	}
	if !domain.CanDeleteRepository(authority) {
		return deletionScope{}, domain.ErrForbidden
	}
	if confirm != nil && !domain.ConfirmsDeletion(*confirm, s.repositoryDeletionName(ctx, repository)) &&
		(repository.OwnerUsername == "" || !domain.ConfirmsDeletion(*confirm, repository.OwnerUsername+"/"+repository.Slug)) {
		// The web shows a repository's address as owner_username/slug; that
		// form confirms it too, should the handle lag its space's slug.
		return deletionScope{}, domain.ErrConfirmationMismatch
	}
	scope := deletionScope{repositories: []domain.Repository{repository}, organizationOf: map[string]string{}}
	if !authority.Personal {
		ns, err := s.organization.GetNamespace(ctx, repository.OwnerNamespaceID)
		if err != nil {
			return deletionScope{}, err
		}
		scope.organizationOf[repository.ID] = ns.OrganizationID
		if scope.enterpriseOf, err = s.organizationEnterprise(ctx, ns.OrganizationID); err != nil {
			return deletionScope{}, err
		}
	}
	scope.subjects = []domain.BillingSubject{{Kind: domain.BillingSubjectRepository, ID: repository.ID}}
	return scope, nil
}

// organizationDeletionScope decides whether actor may delete an
// organization, and whether confirm, when given, is its slug. Its
// repositories go with it.
func (s *IdentityService) organizationDeletionScope(ctx context.Context, actor, organizationID string, confirm *string) (deletionScope, error) {
	if s.organization == nil {
		return deletionScope{}, domain.ErrForbidden
	}
	organization, err := s.organization.GetOrganization(ctx, organizationID)
	if err != nil {
		return deletionScope{}, err
	}
	enterprise, err := s.organizationEnterprise(ctx, organizationID)
	if err != nil {
		return deletionScope{}, err
	}
	role, _ := s.OrganizationRoleOf(ctx, organizationID, actor)
	var enterpriseRole domain.EnterpriseRole
	if enterprise != nil {
		enterpriseRole, _ = s.EnterpriseRoleOf(ctx, enterprise.ID, actor)
	}
	if !domain.CanDeleteOrganization(role, enterprise != nil, enterpriseRole) {
		return deletionScope{}, domain.ErrForbidden
	}
	if confirm != nil && !domain.ConfirmsDeletion(*confirm, organization.Slug) {
		return deletionScope{}, domain.ErrConfirmationMismatch
	}
	scope := deletionScope{enterpriseOf: enterprise, organizationOf: map[string]string{}}
	if err := s.addOrganizationToDeletion(ctx, &scope, organization); err != nil {
		return deletionScope{}, err
	}
	return scope, nil
}

func (s *IdentityService) addOrganizationToDeletion(ctx context.Context, scope *deletionScope, organization domain.Organization) error {
	repositories, err := s.organization.ListRepositoriesForNamespace(ctx, organization.NamespaceID)
	if err != nil {
		return err
	}
	scope.organizations = append(scope.organizations, organization)
	scope.subjects = append(scope.subjects, domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: organization.NamespaceID})
	for _, repository := range repositories {
		scope.repositories = append(scope.repositories, repository)
		scope.organizationOf[repository.ID] = organization.ID
		scope.subjects = append(scope.subjects, domain.BillingSubject{Kind: domain.BillingSubjectRepository, ID: repository.ID})
	}
	return nil
}

// enterpriseDeletionScope decides whether actor may delete an enterprise,
// and whether confirm, when given, is its slug. Its organizations, and
// theirs repositories, go with it.
func (s *IdentityService) enterpriseDeletionScope(ctx context.Context, actor, enterpriseID string, confirm *string) (deletionScope, error) {
	st, err := s.enterpriseStore()
	if err != nil {
		return deletionScope{}, err
	}
	enterprise, err := st.GetEnterprise(ctx, enterpriseID)
	if err != nil {
		return deletionScope{}, err
	}
	role, _ := s.EnterpriseRoleOf(ctx, enterpriseID, actor)
	if !domain.CanDeleteEnterprise(role) {
		return deletionScope{}, domain.ErrForbidden
	}
	if confirm != nil && !domain.ConfirmsDeletion(*confirm, enterprise.Slug) {
		return deletionScope{}, domain.ErrConfirmationMismatch
	}
	scope := deletionScope{enterprise: &enterprise, organizationOf: map[string]string{}}
	scope.subjects = []domain.BillingSubject{{Kind: domain.BillingSubjectEnterprise, ID: enterprise.ID}}
	organizations, err := st.ListEnterpriseOrganizations(ctx, enterpriseID)
	if err != nil {
		return deletionScope{}, err
	}
	if len(organizations) > 0 && s.organization == nil {
		return deletionScope{}, domain.ErrForbidden
	}
	for _, organization := range organizations {
		if err := s.addOrganizationToDeletion(ctx, &scope, organization); err != nil {
			return deletionScope{}, err
		}
	}
	return scope, nil
}

// DeleteRepository deletes a repository, with its content, members and
// paid plan. confirm is its name, <space slug>/<repository slug>.
func (s *IdentityService) DeleteRepository(ctx context.Context, actor, repositoryID, confirm string) error {
	return s.deleteSpace(ctx, actor, func(ctx context.Context) (deletionScope, error) {
		return s.repositoryDeletionScope(ctx, actor, repositoryID, &confirm)
	})
}

// DeleteOrganization deletes an organization with its repositories, members,
// teams and paid plans. confirm is its slug.
func (s *IdentityService) DeleteOrganization(ctx context.Context, actor, organizationID, confirm string) error {
	return s.deleteSpace(ctx, actor, func(ctx context.Context) (deletionScope, error) {
		return s.organizationDeletionScope(ctx, actor, organizationID, &confirm)
	})
}

// DeleteEnterprise deletes an enterprise with its organizations, their
// repositories, and every paid plan of them. confirm is its slug.
func (s *IdentityService) DeleteEnterprise(ctx context.Context, actor, enterpriseID, confirm string) error {
	return s.deleteSpace(ctx, actor, func(ctx context.Context) (deletionScope, error) {
		return s.enterpriseDeletionScope(ctx, actor, enterpriseID, &confirm)
	})
}

// deleteSpace deletes what decide answers: it decides once to find the paid
// plans, suspends the live PayPal subscriptions at PayPal (no refund), then
// decides again in the identity transaction, where it ends the plans and
// deletes. A subscription bought in between refuses the deletion, which is
// then tried again. Whatever fails lets the payments go on.
// deletionRepositoryLimit is how many repositories one deletion deletes at
// most. They are all deleted in one transaction under the exclusive identity
// lock, which every upload waits for.
const deletionRepositoryLimit = 500

// checkDeletionSize refuses a deletion of more repositories than
// deletionRepositoryLimit (or the limit a test sets).
func (s *IdentityService) checkDeletionSize(scope deletionScope) error {
	limit := s.deletionRepositoryLimit
	if limit <= 0 {
		limit = deletionRepositoryLimit
	}
	if len(scope.repositories) > limit {
		return fmt.Errorf("%w: %w", domain.ErrConflict, domain.ErrDeletionTooLarge)
	}
	return nil
}

func (s *IdentityService) deleteSpace(ctx context.Context, actor string, decide func(context.Context) (deletionScope, error)) error {
	store, transactional := s.spaceDeletionStore()
	if store == nil || !transactional {
		return domain.ErrForbidden
	}
	scope, err := decide(ctx)
	if err != nil {
		return err
	}
	// Before anything is stopped at PayPal.
	if err := s.checkDeletionSize(scope); err != nil {
		return err
	}
	now := time.Now().UTC()
	live, err := s.deletionBillingPreflight(ctx, scope, now)
	if err != nil {
		return err
	}
	if len(live) > 0 && s.deletionBilling == nil {
		return fmt.Errorf("%w: PayPal is not configured, and a paid plan of what this deletes must be stopped there first", domain.ErrBillingUnavailable)
	}
	plans := deletionPlans{deletionID: domain.NewID("del_"), ended: map[string]bool{}, paused: map[string]bool{}}
	if err := s.stopDeletedPlans(ctx, plans, live); err != nil {
		if release := s.releaseDeletedPlans(ctx, plans); release != nil {
			log.Printf("deletions: nothing was deleted; the paused payments go on when PayPal answers: %v", release)
		}
		return err
	}
	var stays string
	err = s.withIdentity(ctx, func(ctx context.Context) error {
		scope, err := decide(ctx)
		if err != nil {
			return err
		}
		if err := s.checkDeletionSize(scope); err != nil {
			return err
		}
		now := time.Now().UTC()
		if err := s.endDeletionBilling(ctx, scope, plans, now); err != nil {
			return err
		}
		if len(scope.organizations) == 0 && scope.enterprise == nil && len(scope.repositories) == 1 {
			stays = scope.repositories[0].OwnerNamespaceID
		}
		return s.applyDeletion(ctx, store, plans.deletionID, actor, scope, now)
	})
	if err == nil && stays != "" {
		// Counting can take a second for a large space, so it does not hold
		// the identity lock; the daily count would correct it too.
		s.recountSpace(ctx, store, stays, "")
	}
	if len(plans.paused) > 0 {
		// After a deletion, what left its scope meanwhile; after a refusal,
		// everything.
		if release := s.releaseDeletedPlans(ctx, plans); release != nil {
			log.Printf("deletions: the paused payments of what is not deleted go on when PayPal answers: %v", release)
		}
	}
	return err
}

// liveBillingStatus is a PayPal subscription that renews, or may: it is
// stopped at PayPal before what it pays for is deleted.
func liveBillingStatus(status domain.BillingStatus) bool {
	return status == domain.BillingActive || status == domain.BillingApproved || status == domain.BillingSuspended
}

// liveContract says whether a subscription is an entitling operator grant
// that a contract pays for, which the operator ends first.
func liveContract(ctx context.Context, store outbound.BillingStore, sub domain.BillingSubscription, now time.Time) (bool, error) {
	if sub.Provider != domain.BillingProviderOperator || sub.Status != domain.BillingActive || !sub.Entitles(now) {
		return false, nil
	}
	_, err := store.GetBillingContract(ctx, sub.SubscriptionID)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// deletionBillingPreflight answers the live PayPal subscriptions of what a
// deletion deletes, and refuses one that a live operator contract pays for.
func (s *IdentityService) deletionBillingPreflight(ctx context.Context, scope deletionScope, now time.Time) ([]domain.BillingSubscription, error) {
	store, ok := s.repositories.(outbound.BillingStore)
	if !ok {
		return nil, nil
	}
	var live []domain.BillingSubscription
	err := store.WithinBilling(ctx, func(ctx context.Context) error {
		live = nil
		for _, subject := range scope.subjects {
			subs, err := store.ListBillingSubscriptions(ctx, subject)
			if err != nil {
				return err
			}
			for _, sub := range subs {
				if sub.EndedAt != nil && !now.Before(*sub.EndedAt) {
					continue
				}
				if contract, err := liveContract(ctx, store, sub, now); err != nil {
					return err
				} else if contract {
					return fmt.Errorf("%w: %w", domain.ErrConflict, domain.ErrDeletionContract)
				}
				if sub.Provider == domain.BillingProviderPayPal && liveBillingStatus(sub.Status) {
					live = append(live, sub)
				}
			}
		}
		return nil
	})
	return live, err
}

// endDeletionBilling ends, in the deletion's transaction, every subscription
// of what it deletes that still entitles or renews, and records what a
// restore brings back: the PayPal ones were suspended at PayPal, and the
// operator's grants end. The rows stay as history. A live PayPal subscription
// that was not stopped was bought after the preflight, and a contract
// recorded since then still refuses.
func (s *IdentityService) endDeletionBilling(ctx context.Context, scope deletionScope, plans deletionPlans, now time.Time) error {
	store, ok := s.repositories.(outbound.BillingStore)
	if !ok {
		return nil
	}
	return store.WithinBilling(ctx, func(ctx context.Context) error {
		for _, subject := range scope.subjects {
			subs, err := store.ListBillingSubscriptions(ctx, subject)
			if err != nil {
				return err
			}
			for _, sub := range subs {
				if sub.EndedAt != nil && !now.Before(*sub.EndedAt) {
					continue
				}
				if contract, err := liveContract(ctx, store, sub, now); err != nil {
					return err
				} else if contract {
					return fmt.Errorf("%w: %w", domain.ErrConflict, domain.ErrDeletionContract)
				}
				live, stopped := liveBillingStatus(sub.Status), plans.ended[sub.SubscriptionID]
				if sub.Provider == domain.BillingProviderPayPal && live && !stopped && !plans.paused[sub.SubscriptionID] {
					return fmt.Errorf("%w: %w", domain.ErrConflict, domain.ErrDeletionSubscriptionAppeared)
				}
				if plans.paused[sub.SubscriptionID] || sub.Entitles(now) && !(live && stopped) {
					if err := s.pauseDeleted(ctx, store, plans, sub, now); err != nil {
						return err
					}
					continue
				}
				if !live {
					continue
				}
				if sub.IsPlanTrial() {
					// Past its end, but not closed yet: as the next pass would.
					if _, err := endTrial(ctx, store, subject, now); err != nil {
						return err
					}
					continue
				}
				ended := now
				sub.Status, sub.EndedAt, sub.UpdatedAt = domain.BillingCancelled, &ended, now
				if _, err := store.SaveBillingSubscription(ctx, sub); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// applyDeletion writes the audit events, cancels the pending transfers,
// ends the GitHub bindings and deletes, in the identity transaction: the
// repositories first, then the organizations, then the enterprise.
func (s *IdentityService) applyDeletion(ctx context.Context, store outbound.SpaceDeletionStore, id, actor string, scope deletionScope, now time.Time) error {
	repositories := map[string]bool{}
	for _, repository := range scope.repositories {
		repositories[repository.ID] = true
	}
	namespaces := map[string]bool{}
	for _, organization := range scope.organizations {
		namespaces[organization.NamespaceID] = true
	}
	if err := s.archiveDeletion(ctx, store, id, actor, scope, now); err != nil {
		return err
	}
	if err := s.cancelDeletedTransfers(ctx, actor, scope, namespaces, now); err != nil {
		return err
	}
	if err := s.unbindDeletedRepositories(ctx, actor, repositories, namespaces, now); err != nil {
		return err
	}
	enterpriseAudit := func(enterprise *domain.Enterprise, action, target string) error {
		if enterprise == nil {
			return nil
		}
		return s.enterpriseAudit(ctx, enterprise.ID, actor, action, target)
	}
	parent := scope.enterpriseOf
	if scope.enterprise != nil {
		parent = scope.enterprise
	}
	for _, repository := range scope.repositories {
		if organization := scope.organizationOf[repository.ID]; organization != "" {
			name := s.repositoryDeletionName(ctx, repository)
			if err := s.organization.AppendOrganizationAudit(ctx, organizationAudit(ctx, organization, actor, "repository.deleted", "repository", repository.ID, name, now)); err != nil {
				return err
			}
			if len(scope.organizations) == 0 {
				if err := enterpriseAudit(parent, "repository.deleted", repository.ID); err != nil {
					return err
				}
			}
		}
		if err := store.DeleteRepositoryRecord(ctx, repository.ID, actor, now); err != nil {
			return err
		}
	}
	for _, organization := range scope.organizations {
		if err := s.organization.AppendOrganizationAudit(ctx, organizationAudit(ctx, organization.ID, actor, "organization.deleted", "organization", organization.ID, organization.Slug, now)); err != nil {
			return err
		}
		if err := enterpriseAudit(parent, "organization.deleted", organization.ID); err != nil {
			return err
		}
		if err := store.DeleteOrganizationRecord(ctx, organization.ID, now); err != nil {
			return err
		}
	}
	if scope.enterprise != nil {
		if err := enterpriseAudit(scope.enterprise, "enterprise.deleted", scope.enterprise.ID); err != nil {
			return err
		}
		if err := store.DeleteEnterpriseRecord(ctx, scope.enterprise.ID, now); err != nil {
			return err
		}
	}
	return nil
}

// archiveDeletion keeps what a deletion is about to take away.
func (s *IdentityService) archiveDeletion(ctx context.Context, store outbound.SpaceDeletionStore, id, actor string, scope deletionScope, now time.Time) error {
	deletion := domain.SpaceDeletion{ID: id, DeletedBy: actor, DeletedAt: now}
	switch {
	case scope.enterprise != nil:
		deletion.Kind, deletion.SubjectID, deletion.Name = domain.SpaceEnterprise, scope.enterprise.ID, scope.enterprise.Slug
	case len(scope.organizations) == 1:
		deletion.Kind, deletion.SubjectID, deletion.Name = domain.SpaceOrganization, scope.organizations[0].ID, scope.organizations[0].Slug
	case len(scope.repositories) == 1:
		deletion.Kind, deletion.SubjectID, deletion.Name = domain.SpaceRepository, scope.repositories[0].ID, s.repositoryDeletionName(ctx, scope.repositories[0])
	default:
		return fmt.Errorf("%w: a deletion deletes one thing", domain.ErrIntegrity)
	}
	repositories := make([]string, 0, len(scope.repositories))
	for _, repository := range scope.repositories {
		repositories = append(repositories, repository.ID)
	}
	organizations := make([]string, 0, len(scope.organizations))
	for _, organization := range scope.organizations {
		organizations = append(organizations, organization.ID)
	}
	if err := store.ArchiveDeletion(ctx, deletion, repositories, organizations); err != nil {
		return err
	}
	_, err := s.queueDeletionMail(ctx, store, deletion, domain.DeletionMailDeleted, "", now, domain.DeletionYearEnds(deletion.DeletedAt))
	return err
}

// cancelDeletedTransfers cancels the pending transfer requests of the
// deleted repositories, and those that would move a repository into a
// deleted organization. Requests are never deleted.
func (s *IdentityService) cancelDeletedTransfers(ctx context.Context, actor string, scope deletionScope, namespaces map[string]bool, now time.Time) error {
	st, ok := s.repositories.(outbound.RepositoryTransferStore)
	if !ok {
		return nil
	}
	var pending []domain.RepositoryTransfer
	for _, repository := range scope.repositories {
		transfers, err := st.ListRepositoryTransfers(ctx, repository.ID, nil, time.Time{})
		if err != nil {
			return err
		}
		pending = append(pending, transfers...)
	}
	if len(namespaces) > 0 {
		ids := make([]string, 0, len(namespaces))
		for id := range namespaces {
			ids = append(ids, id)
		}
		transfers, err := st.ListRepositoryTransfers(ctx, "", ids, time.Time{})
		if err != nil {
			return err
		}
		pending = append(pending, transfers...)
	}
	seen := map[string]bool{}
	for _, t := range pending {
		if seen[t.ID] || t.Status != domain.RepositoryTransferPending || !now.Before(t.ExpiresAt) {
			continue
		}
		seen[t.ID] = true
		t.Status, t.ResolvedBy, t.UpdatedAt = domain.RepositoryTransferCancelled, actor, now
		if err := st.PutRepositoryTransfer(ctx, t); err != nil {
			return err
		}
	}
	return nil
}

// unbindDeletedRepositories ends the GitHub bindings of the deleted
// repositories in the connections of the spaces that stay. The connection
// of a deleted organization goes with it.
func (s *IdentityService) unbindDeletedRepositories(ctx context.Context, actor string, repositories, namespaces map[string]bool, now time.Time) error {
	github, ok := s.repositories.(outbound.GitHubStore)
	if !ok || len(repositories) == 0 {
		return nil
	}
	connections, err := github.ListGitHubConnections(ctx)
	if err != nil {
		return err
	}
	for _, c := range connections {
		if namespaces[c.NamespaceID] {
			continue
		}
		kept := make([]domain.GitHubBinding, 0, len(c.Bindings))
		for _, b := range c.Bindings {
			if !repositories[b.RepositoryID] {
				kept = append(kept, b)
			}
		}
		if len(kept) == len(c.Bindings) {
			continue
		}
		c.Bindings = kept
		c.Generation++
		if err := github.PutGitHubConnection(ctx, c); err != nil {
			return err
		}
		ns, err := s.organization.GetNamespace(ctx, c.NamespaceID)
		if err != nil {
			return err
		}
		if ns.Kind == domain.NamespaceOrganization {
			if err := s.organization.AppendOrganizationAudit(ctx, organizationAudit(ctx, ns.OrganizationID, actor, "github.unbind", "namespace", ns.ID, "a bound repository was deleted", now)); err != nil {
				return err
			}
		}
	}
	return nil
}

// CancelForDeletion cancels a subscription that was never active at PayPal,
// because what it would pay for is being deleted. One PayPal cannot cancel any
// more (already cancelled, or never approved) or does not know is done. Any
// other failure, or a subscription PayPal still holds active, refuses the
// deletion.
func (b *BillingService) CancelForDeletion(ctx context.Context, subscriptionID string) error {
	return ProviderDeletionBilling{b.provider}.CancelForDeletion(ctx, subscriptionID)
}

// ProviderDeletionBilling cancels at the provider without the rest of the
// billing service, for the operator's command.
type ProviderDeletionBilling struct{ Provider outbound.BillingProvider }

// CancelForDeletion is BillingService.CancelForDeletion.
func (b ProviderDeletionBilling) CancelForDeletion(ctx context.Context, subscriptionID string) error {
	err := b.Provider.CancelSubscription(ctx, subscriptionID, "Deleted on CXTHub")
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return nil
	case err != nil && !errors.Is(err, domain.ErrConflict):
		return err
	}
	read, err := b.Provider.GetSubscription(ctx, subscriptionID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if liveBillingStatus(read.Status) {
		return fmt.Errorf("%w: paypal still holds subscription %s %s", domain.ErrBillingProvider, subscriptionID, strings.ToLower(string(read.Status)))
	}
	return nil
}
