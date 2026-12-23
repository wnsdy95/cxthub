package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// AccountRemovalRequest is the operator deleting an account on request.
type AccountRemovalRequest struct {
	UserID string
	// Confirm is the account's handle.
	Confirm string
	// Answered is the day the person answered the message sent to the
	// account's address.
	Answered string
	// Meeting is the day of an online meeting: needed when such an answer is
	// not enough, and for what was deleted less than three months before.
	Meeting string
	// SignInDeletedAt is when the account was deleted at the identity
	// provider.
	SignInDeletedAt time.Time
	// DoneOn repeats, after a backup was restored, a deletion that was done
	// on that day. It stands for the answer, the meeting and the time.
	DoneOn string
}

// AccountRemovalBilling cancels at PayPal what a person pays for.
type AccountRemovalBilling interface {
	CancelForDeletion(ctx context.Context, subscriptionID string) error
}

// AccountRemovalPlan is what the deletion of an account does, and what
// refuses it.
type AccountRemovalPlan struct {
	domain.AccountRemoval
	// EndedDeletions are waiting deletions that nobody else could restore,
	// deleted for good with the account.
	EndedDeletions []AccountRemovalDeletion `json:"waiting_deletions_that_end"`
	// MeetingNeeded says that one of them ends before its three months.
	MeetingNeeded bool     `json:"meeting_needed"`
	Refusals      []string `json:"refused_by"`
}

// AccountRemovalDeletion is a waiting deletion an account's removal ends.
type AccountRemovalDeletion struct {
	ID         string           `json:"id"`
	Kind       domain.SpaceKind `json:"kind"`
	Name       string           `json:"name"`
	DeletedAt  time.Time        `json:"deleted_at"`
	LegalHolds int              `json:"legal_holds"`
}

// early says whether only an online meeting ends the deletion now.
func (d AccountRemovalDeletion) early(now time.Time) bool {
	return now.Before(domain.DeletionGraceEnds(d.DeletedAt))
}

func (s *IdentityService) accountRemovalStore() (outbound.AccountRemovalStore, outbound.SpaceDeletionStore, error) {
	removals, ok := s.repositories.(outbound.AccountRemovalStore)
	if !ok {
		return nil, nil, fmt.Errorf("%w: accounts are deleted on PostgreSQL only", domain.ErrForbidden)
	}
	deletions, err := s.deletionStore()
	return removals, deletions, err
}

// PlanAccountRemoval reads what the deletion of an account would do. It
// changes nothing.
func (s *IdentityService) PlanAccountRemoval(ctx context.Context, userID string) (AccountRemovalPlan, error) {
	var plan AccountRemovalPlan
	removals, deletions, err := s.accountRemovalStore()
	if err != nil {
		return plan, err
	}
	if plan.AccountRemoval, err = removals.ReadAccountRemoval(ctx, userID); err != nil {
		return plan, err
	}
	now := time.Now().UTC()
	plan.Subscriptions = slices.DeleteFunc(plan.Subscriptions, func(sub domain.AccountRemovalSubscription) bool {
		return !liveBillingStatus(sub.Status) && !sub.Entitles(now)
	})
	refuse := func(format string, args ...any) { plan.Refusals = append(plan.Refusals, fmt.Sprintf(format, args...)) }
	plan.Refusals = []string{}
	if plan.User.AccountRemoved() {
		refuse("the account was already deleted")
	}
	for _, space := range plan.OnlyOwnerOf {
		refuse("%s %s has no other owner: hand it over or delete it first", space.Kind, space.Name)
	}
	for _, repository := range plan.OrganizationRepositories {
		refuse("repository %s belongs to an organization and to this account: transfer it first", repository.Name)
	}
	if billing, ok := s.repositories.(outbound.BillingStore); ok {
		for _, sub := range plan.Subscriptions {
			if !sub.Own {
				continue
			}
			contract, err := liveContract(ctx, billing, sub.BillingSubscription, now)
			if err != nil {
				return plan, err
			}
			if contract {
				refuse("an operator contract pays for %s: end it first", sub.Subject)
			}
		}
	}
	if plan.EndedDeletions, err = s.deletionsOnlyFor(ctx, deletions, userID, nil); err != nil {
		return plan, err
	}
	plan.MeetingNeeded = slices.ContainsFunc(plan.EndedDeletions, func(d AccountRemovalDeletion) bool { return d.early(now) })
	for _, d := range plan.EndedDeletions {
		if d.LegalHolds > 0 {
			refuse("a legal hold keeps %s %s", d.Kind, d.Name)
		}
	}
	return plan, nil
}

// deletionsOnlyFor answers the waiting deletions that end with an account:
// those of its personal space and of repositories, and those no other
// account owns. What is inside another waiting deletion follows that one.
func (s *IdentityService) deletionsOnlyFor(ctx context.Context, store outbound.SpaceDeletionStore, userID string, repositories []string) ([]AccountRemovalDeletion, error) {
	mine, err := store.DeletionAccounts(ctx, "", userID)
	if err != nil {
		return nil, err
	}
	ended := []AccountRemovalDeletion{}
	for _, account := range mine {
		detail, err := store.ReadDeletion(ctx, account.DeletionID)
		if err != nil {
			return nil, err
		}
		if detail.State != "waiting" || detail.ParentDeleted || !account.MayDecideDeletion(detail.Kind) {
			continue
		}
		if !account.Personal && !slices.Contains(repositories, detail.SubjectID) {
			everybody, err := store.DeletionAccounts(ctx, account.DeletionID, "")
			if err != nil {
				return nil, err
			}
			if slices.ContainsFunc(everybody, func(a domain.DeletionAccount) bool { return a.UserID != userID && a.Owns(detail.Kind) }) {
				continue
			}
		}
		ended = append(ended, AccountRemovalDeletion{ID: detail.ID, Kind: detail.Kind, Name: detail.Name, DeletedAt: detail.DeletedAt, LegalHolds: len(detail.Holds)})
	}
	return ended, nil
}

// NotReady answers what must be solved before the account is deleted at the
// identity provider: the person cannot sign in to solve it afterwards.
// cancels says whether the command can cancel at PayPal.
func (p AccountRemovalPlan) NotReady(cancels bool) []string {
	open := slices.Clone(p.Refusals)
	for _, sub := range p.Subscriptions {
		if !cancels && renewsAtPayPal(sub) {
			open = append(open, fmt.Sprintf("subscription %s still renews: cancel it at PayPal", sub.ID))
		}
	}
	return open
}

func renewsAtPayPal(sub domain.AccountRemovalSubscription) bool {
	return sub.Provider == domain.BillingProviderPayPal && liveBillingStatus(sub.Status)
}

func (r AccountRemovalRequest) check(plan AccountRemovalPlan, now time.Time) error {
	if len(plan.Refusals) > 0 {
		return fmt.Errorf("%w: %s", domain.ErrConflict, strings.Join(plan.Refusals, "; "))
	}
	if r.Confirm == "" || r.Confirm != plan.User.Username {
		return domain.ErrConfirmationMismatch
	}
	if r.DoneOn != "" {
		if day, err := time.Parse(time.DateOnly, r.DoneOn); err != nil || day.After(now) {
			return fmt.Errorf("%w: the day it was done is a past day, as 2026-12-31", domain.ErrValidation)
		} else if !plan.User.CreatedAt.Before(day) {
			return fmt.Errorf("%w: the account is not older than that day, so it cannot have been deleted on it", domain.ErrConflict)
		}
		return nil
	}
	if r.Answered == "" && r.Meeting == "" {
		return fmt.Errorf("%w: the person answers the message to the account's address, or comes to an online meeting", domain.ErrValidation)
	}
	for _, proof := range []string{r.Answered, r.Meeting} {
		if day, err := time.Parse(time.DateOnly, proof); proof != "" && (err != nil || day.After(now.AddDate(0, 0, 1))) {
			return fmt.Errorf("%w: the day of the answer or the meeting is a past day, as 2026-12-31", domain.ErrValidation)
		}
	}
	if r.SignInDeletedAt.IsZero() || r.SignInDeletedAt.After(now.Add(-domain.AccountRemovalWait)) {
		return fmt.Errorf("%w: delete the account at the identity provider first, and wait %s: a sign-in until then would fill it again", domain.ErrConflict, domain.AccountRemovalWait)
	}
	// What was deleted later, this command deleted.
	for _, d := range plan.EndedDeletions {
		if r.Meeting == "" && d.early(now) && d.DeletedAt.Before(r.SignInDeletedAt) {
			return fmt.Errorf("%w: %s %s was deleted less than three months ago: ending that needs an online meeting", domain.ErrConflict, d.Kind, d.Name)
		}
	}
	return nil
}

// RemoveAccount deletes an account: its payments end, its personal
// repositories are deleted for good, and its row is emptied. Every step can
// be repeated, so after a failure the same request goes on where it ended.
// environment is the PayPal environment billing is of. Without billing a
// subscription that still renews is refused.
func (s *IdentityService) RemoveAccount(ctx context.Context, request AccountRemovalRequest, billing AccountRemovalBilling, environment string) (string, error) {
	removals, deletions, err := s.accountRemovalStore()
	if err != nil {
		return "", err
	}
	plan, err := s.PlanAccountRemoval(ctx, request.UserID)
	if err != nil {
		return "", err
	}
	now := time.Now().UTC()
	if err := request.check(plan, now); err != nil {
		return "", err
	}
	if err := s.endAccountSubscriptions(ctx, plan.Subscriptions, billing, environment, now); err != nil {
		return "", err
	}
	// Signed out first, so that no upload names a computer again.
	if err := s.withIdentity(ctx, func(ctx context.Context) error { return removals.SignOutAccount(ctx, request.UserID) }); err != nil {
		return "", err
	}
	if _, err := removals.ForgetAccountComputers(ctx, request.UserID); err != nil {
		return "", err
	}
	// Owners of organizations read it: how the person was checked is not
	// theirs to know.
	reason := "account deleted on request"
	if request.DoneOn != "" {
		reason += ", repeated after a backup was restored"
	}
	var deleted []string
	for _, repository := range plan.PersonalRepositories {
		if err := s.DeleteRepository(ctx, request.UserID, repository.ID, repository.Name); err != nil {
			return "", fmt.Errorf("repository %s: %w", repository.Name, err)
		}
		deleted = append(deleted, repository.ID)
	}
	handle := domain.NewDeletedAccountHandle()
	return handle, s.withIdentity(ctx, func(ctx context.Context) error {
		// Decided again: people may have left an organization since.
		plan, err := s.PlanAccountRemoval(ctx, request.UserID)
		if err != nil {
			return err
		}
		if err := request.check(plan, now); err != nil {
			return err
		}
		if len(plan.PersonalRepositories) > 0 || slices.ContainsFunc(plan.Subscriptions, func(sub domain.AccountRemovalSubscription) bool {
			return renewsAtPayPal(sub) || sub.Own
		}) {
			return fmt.Errorf("%w: a repository or a subscription appeared meanwhile; run it again", domain.ErrConflict)
		}
		ended, err := s.deletionsOnlyFor(ctx, deletions, request.UserID, deleted)
		if err != nil {
			return err
		}
		for _, d := range ended {
			detail, err := deletions.ReadDeletion(ctx, d.ID)
			if err != nil {
				return err
			}
			if detail.State != "waiting" {
				continue // it was inside one before it
			}
			if len(detail.Holds) > 0 {
				return domain.ErrDeletionHeld
			}
			if err := s.finalizeDeletion(ctx, deletions, detail, domain.DeletionByOperator, deletionByOperator, "deleted for good: "+reason, now); err != nil {
				return err
			}
		}
		for _, organization := range plan.OrganizationIDs {
			if err := s.organization.AppendOrganizationAudit(ctx, organizationAudit(ctx, organization, deletionByOperator, "organization.member.removed", "user", request.UserID, reason, now)); err != nil {
				return err
			}
		}
		for _, enterprise := range plan.EnterpriseIDs {
			if err := s.enterpriseAudit(ctx, enterprise, deletionByOperator, "enterprise.member.removed", request.UserID); err != nil {
				return err
			}
		}
		return removals.EmptyAccount(ctx, request.UserID, handle)
	})
}

// endAccountSubscriptions cancels at PayPal what the person pays for. A plan
// of another space goes on until the period that was paid; one of the
// person's own space ends now.
func (s *IdentityService) endAccountSubscriptions(ctx context.Context, subscriptions []domain.AccountRemovalSubscription, billing AccountRemovalBilling, environment string, now time.Time) error {
	if len(subscriptions) == 0 {
		return nil
	}
	store, ok := s.repositories.(outbound.BillingStore)
	if !ok {
		return domain.ErrBillingUnavailable
	}
	for _, sub := range subscriptions {
		if !renewsAtPayPal(sub) {
			continue
		}
		if billing == nil {
			return fmt.Errorf("%w: subscription %s still renews: cancel it at PayPal first", domain.ErrBillingUnavailable, sub.ID)
		}
		// PayPal does not know a subscription of its other environment, and
		// one it does not know counts as cancelled.
		if made := sub.Environment; made != environment && (made != "" || environment != "live") {
			return fmt.Errorf("%w: subscription %s was not made in PayPal's %q environment", domain.ErrConflict, sub.ID, environment)
		}
	}
	for _, sub := range subscriptions {
		if renewsAtPayPal(sub) {
			if err := billing.CancelForDeletion(ctx, sub.ID); err != nil {
				return err
			}
		} else if !sub.Own {
			continue
		}
		if err := store.WithinBilling(ctx, func(ctx context.Context) error {
			current, err := store.GetBillingSubscription(ctx, sub.Provider, sub.ID)
			if errors.Is(err, domain.ErrNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			if liveBillingStatus(current.Status) {
				current.Status = domain.BillingCancelled
			}
			if sub.Own && current.EndedAt == nil {
				current.EndedAt = &now
			}
			current.UpdatedAt = now
			_, err = store.SaveBillingSubscription(ctx, current)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}
