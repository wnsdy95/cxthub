package app

import (
	"context"
	"errors"
	"fmt"
	"html"
	"slices"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// deletionPlans is what a deletion did about the paid plans of what it
// deletes before it is committed, by subscription ID.
type deletionPlans struct {
	deletionID string
	// ended are cancelled at PayPal, or were not live there any more.
	ended map[string]bool
	// paused are suspended there, or were already.
	paused map[string]bool
}

// stopDeletedPlans stops, at PayPal, every live subscription of what a
// deletion deletes: nothing is charged from here on.
func (s *IdentityService) stopDeletedPlans(ctx context.Context, plans deletionPlans, live []domain.BillingSubscription) error {
	for _, sub := range live {
		pause, err := s.newBillingPause(ctx, plans.deletionID, sub.Subject)
		if err != nil {
			return err
		}
		paused, err := s.deletionBilling.PauseForDeletion(ctx, sub.SubscriptionID, pause)
		if err != nil {
			return err
		}
		if paused {
			plans.paused[sub.SubscriptionID] = true
		} else {
			plans.ended[sub.SubscriptionID] = true
		}
	}
	return nil
}

// releaseDeletedPlans lets go on what was suspended and is not deleted.
func (s *IdentityService) releaseDeletedPlans(ctx context.Context, plans deletionPlans) error {
	// The request may be over; the payments still go on.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	return s.deletionBilling.ReleaseForDeletion(ctx, plans.deletionID)
}

func (s *IdentityService) newBillingPause(ctx context.Context, deletionID string, subject domain.BillingSubject) (domain.BillingPause, error) {
	kind, name, err := s.billingSubjectName(ctx, subject)
	return domain.BillingPause{DeletionID: deletionID, Kind: kind, Name: name}, err
}

// billingSubjectName is what a plan is for, as people know it.
func (s *IdentityService) billingSubjectName(ctx context.Context, subject domain.BillingSubject) (domain.SpaceKind, string, error) {
	switch subject.Kind {
	case domain.BillingSubjectRepository:
		repository, err := s.repositories.GetRepository(ctx, subject.ID)
		if err != nil {
			return "", "", err
		}
		return domain.SpaceRepository, s.repositoryDeletionName(ctx, repository), nil
	case domain.BillingSubjectNamespace:
		namespace, err := s.organization.GetNamespace(ctx, subject.ID)
		return domain.SpaceOrganization, namespace.Slug, err
	case domain.BillingSubjectEnterprise:
		store, err := s.enterpriseStore()
		if err != nil {
			return "", "", err
		}
		enterprise, err := store.GetEnterprise(ctx, subject.ID)
		return domain.SpaceEnterprise, enterprise.Slug, err
	}
	return "", "", domain.ErrValidation
}

// pauseDeleted ends one subscription in the deletion's transaction, and
// records how a restore brings it back.
func (s *IdentityService) pauseDeleted(ctx context.Context, store outbound.BillingStore, plans deletionPlans, sub domain.BillingSubscription, now time.Time) error {
	pause, err := store.OpenBillingPause(ctx, sub.Provider, sub.SubscriptionID)
	fresh := errors.Is(err, domain.ErrNotFound)
	if err != nil && !fresh {
		return err
	}
	ours := !fresh && pause.DeletionID == plans.deletionID && pause.State == domain.BillingPauseSuspending
	if plans.paused[sub.SubscriptionID] && !ours || !fresh && pause.Leased(now) {
		return domain.ErrDeletionPlanBusy
	}
	if !ours {
		// Cancelled with paid time left, or the operator's grant.
		next, err := s.newBillingPause(ctx, plans.deletionID, sub.Subject)
		if err != nil {
			return err
		}
		next.ID, next.Version, next.CreatedAt = pause.ID, pause.Version, pause.CreatedAt
		next.Provider, next.SubscriptionID, next.PeriodEnd = sub.Provider, sub.SubscriptionID, sub.CurrentPeriodEnd
		next.Renews = sub.Provider == domain.BillingProviderOperator && sub.Status == domain.BillingActive
		pause = next
	}
	switch {
	case sub.Provider == domain.BillingProviderOperator:
		sub.Status = domain.BillingCancelled
	case sub.Status == domain.BillingActive:
		sub.Status = domain.BillingSuspended
	}
	ended := now
	sub.EndedAt, sub.UpdatedAt = &ended, now
	saved, err := store.SaveBillingSubscription(ctx, sub)
	if err != nil {
		return err
	}
	pause.State, pause.EndedAt, pause.UpdatedAt = domain.BillingPausePaused, saved.EndedAt, now
	pause.NextAttempt, pause.LeasedUntil = pause.DueWhilePaused(now), nil
	if fresh {
		pause.ID, pause.CreatedAt = domain.NewID("bps_"), now
		return store.AddBillingPause(ctx, pause)
	}
	err = store.ChangeBillingPause(ctx, pause)
	if errors.Is(err, domain.ErrBillingPauseMoved) {
		return domain.ErrDeletionPlanBusy
	}
	return err
}

// pausedPlan is a plan a deletion stopped, and whether its payments go on
// when it is restored.
type pausedPlan struct {
	pause  domain.BillingPause
	sub    domain.BillingSubscription
	renews bool
	// with is the buyer, when leaving them out ends the renewal.
	with string
	// gone says that they would, but the buyer has no access.
	gone bool
}

// pausedPlans answers the plans a restore of a deletion that waits brings
// back now. Those whose period is over are not among them.
func (s *IdentityService) pausedPlans(ctx context.Context, detail domain.DeletionDetail, without []string, now time.Time) ([]pausedPlan, error) {
	store, ok := s.repositories.(outbound.BillingStore)
	if !ok {
		return nil, nil
	}
	pauses, err := store.ListBillingPauses(ctx, detail.ID)
	if err != nil {
		return nil, err
	}
	deletions, err := s.deletionStore()
	if err != nil {
		return nil, err
	}
	base, err := s.membersGetRepository(ctx, deletions, detail)
	if err != nil {
		return nil, err
	}
	var plans []pausedPlan
	for _, pause := range pauses {
		if pause.State != domain.BillingPausePaused || pause.Over(now) {
			continue
		}
		plan := pausedPlan{pause: pause}
		if plan.sub, err = store.GetBillingSubscription(ctx, pause.Provider, pause.SubscriptionID); err != nil {
			return nil, err
		}
		if pause.Renews && pause.Provider == domain.BillingProviderPayPal && pause.InTimeToRenew(now) {
			buyer := plan.sub.CreatedBy
			accounts, err := deletions.DeletionAccounts(ctx, detail.ID, buyer)
			if err != nil {
				return nil, err
			}
			var account *domain.DeletionAccount
			if len(accounts) == 1 {
				account = &accounts[0]
			}
			plan.renews = domain.BuyerReturns(detail, buyer, account, base, without)
			plan.gone = !plan.renews
			if plan.renews && !domain.BuyerReturns(detail, buyer, account, base, []string{buyer}) {
				plan.with = buyer
			}
		}
		plans = append(plans, plan)
	}
	return plans, nil
}

// deletionPlansView is pausedPlans as those see it who may restore.
func (s *IdentityService) deletionPlansView(ctx context.Context, detail domain.DeletionDetail, now time.Time) ([]domain.DeletionPlan, error) {
	views := []domain.DeletionPlan{}
	if detail.State != "waiting" {
		return views, nil
	}
	plans, err := s.pausedPlans(ctx, detail, nil, now)
	for _, p := range plans {
		// One PayPal had suspended before gave nothing, and gives nothing.
		if p.sub.Status == domain.BillingSuspended && !p.pause.Renews {
			continue
		}
		views = append(views, domain.DeletionPlan{Kind: p.pause.Kind, Name: p.pause.Name, Tier: p.sub.Tier, Until: p.pause.PeriodEnd, Renews: p.renews, RenewsWith: p.with, PayerGone: p.gone})
	}
	return views, err
}

// membersGetRepository says whether a deleted repository is in an organization
// that gives each of its members a role in its repositories.
func (s *IdentityService) membersGetRepository(ctx context.Context, deletions outbound.SpaceDeletionStore, detail domain.DeletionDetail) (bool, error) {
	if detail.Kind != domain.SpaceRepository {
		return false, nil
	}
	organization, _, err := deletions.DeletionParents(ctx, detail.ID)
	if err != nil || organization == "" {
		return false, err
	}
	policy, err := s.organization.GetOrganizationPolicy(ctx, organization)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	return domain.ValidRole(policy.DefaultRepositoryRole), err
}

// buyerReaches says whether the account that pays holds a role in what its
// plan is for, now that it is back, directly or through the space above. A
// failed read is an error, never a no: a no cancels the subscription, and
// PayPal cannot take that back.
func (s *IdentityService) buyerReaches(ctx context.Context, subject domain.BillingSubject, buyer string) (bool, error) {
	switch subject.Kind {
	case domain.BillingSubjectRepository:
		repository, err := s.repositories.GetRepository(ctx, subject.ID)
		if err != nil {
			return false, err
		}
		_, ok, err := repositoryRoleFor(ctx, s.repositories, repository, buyer)
		return ok, err
	case domain.BillingSubjectNamespace:
		namespace, err := s.organization.GetNamespace(ctx, subject.ID)
		if err != nil {
			return false, err
		}
		member, err := s.organization.GetOrganizationMembership(ctx, namespace.OrganizationID, buyer)
		if err == nil && domain.ValidOrganizationRole(member.Role) {
			return true, nil
		}
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return false, err
		}
		enterprise, err := s.organizationEnterprise(ctx, namespace.OrganizationID)
		if err != nil || enterprise == nil {
			return false, err
		}
		return s.enterpriseMember(ctx, enterprise.ID, buyer)
	case domain.BillingSubjectEnterprise:
		return s.enterpriseMember(ctx, subject.ID, buyer)
	}
	return false, domain.ErrValidation
}

func (s *IdentityService) enterpriseMember(ctx context.Context, enterprise, account string) (bool, error) {
	store, err := s.enterpriseStore()
	if err != nil {
		return false, err
	}
	members, err := store.ListEnterpriseMembers(ctx, enterprise)
	return slices.ContainsFunc(members, func(m domain.EnterpriseMembership) bool {
		return m.UserID == account && domain.ValidEnterpriseRole(m.Role)
	}), err
}

// restorePlans brings back, in the restore's transaction, the plans whose
// period is not over: they entitle at once, and the worker lets the payments
// go on at PayPal. plans was read before the restore.
func (s *IdentityService) restorePlans(ctx context.Context, plans []pausedPlan, now time.Time) error {
	store, ok := s.repositories.(outbound.BillingStore)
	if !ok {
		return nil
	}
	return store.WithinBilling(ctx, func(ctx context.Context) error {
		for _, plan := range plans {
			if err := s.restorePlan(ctx, store, plan, now); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *IdentityService) restorePlan(ctx context.Context, store outbound.BillingStore, plan pausedPlan, now time.Time) error {
	pause, sub := plan.pause, plan.sub
	if pause.Leased(now) {
		return domain.ErrDeletionPlanBusy
	}
	kind, name, err := s.billingSubjectName(ctx, sub.Subject)
	if err != nil {
		return err
	}
	pause.Kind, pause.Name = kind, name
	renews := plan.renews
	if renews {
		if renews, err = s.buyerReaches(ctx, sub.Subject, sub.CreatedBy); err != nil {
			return err
		}
	}
	status, state := sub.Status, domain.BillingPauseCancelling
	switch {
	case pause.Provider == domain.BillingProviderOperator:
		state = domain.BillingPauseDone
		if pause.Renews {
			status = domain.BillingActive
		}
	case pause.Renews && renews:
		status, state = domain.BillingActive, domain.BillingPauseActivating
	case pause.Renews:
		status = domain.BillingCancelled
	case sub.Status == domain.BillingSuspended:
		// As PayPal had it before the deletion: the buyer may still pay.
		state = domain.BillingPauseDone
	}
	reopen := true
	if status == domain.BillingActive {
		others, err := store.ListBillingSubscriptions(ctx, sub.Subject)
		if err != nil {
			return err
		}
		for _, other := range others {
			if other.Status == domain.BillingActive && (other.Provider != sub.Provider || other.SubscriptionID != sub.SubscriptionID) {
				reopen, state = false, domain.BillingPauseCancelling
				if pause.Provider == domain.BillingProviderOperator {
					state = domain.BillingPauseDone
				}
			}
		}
	}
	if reopen {
		reopened, err := store.ReopenBillingSubscription(ctx, pause, status, now)
		if err != nil {
			return err
		}
		if reopened {
			pause.RestoredAt = &now
		} else if pause.Provider == domain.BillingProviderPayPal {
			state = domain.BillingPauseCancelling
		}
	}
	pause.State, pause.NextAttempt, pause.Attempts, pause.AlertedAt, pause.LastError, pause.UpdatedAt = state, &now, 0, nil, "", now
	if err := store.ChangeBillingPause(ctx, pause); errors.Is(err, domain.ErrBillingPauseMoved) {
		return domain.ErrDeletionPlanBusy
	} else if err != nil {
		return err
	}
	subject := sub.Subject
	_, err = store.ApplyBillingPolicies(ctx, &subject, now)
	return err
}

// QueueBillingPauseNotice tells the buyer that the payments of a restored
// plan go on, with the next one, or that they do not.
func (s *IdentityService) QueueBillingPauseNotice(ctx context.Context, pause domain.BillingPause, sub domain.BillingSubscription, next *time.Time) error {
	if s.invitationEmail == nil || pause.RestoredAt == nil {
		return nil
	}
	user, err := s.repositories.GetUser(ctx, sub.CreatedBy)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	address, err := domain.NormalizeInvitationEmail(user.Email)
	if err != nil {
		return nil // no address to tell
	}
	day := func(at time.Time) string { return at.UTC().Format("2 January 2006") }
	what := fmt.Sprintf("%s %s", pause.Kind, pause.Name)
	plan := strings.ToUpper(string(sub.Tier)[:1]) + string(sub.Tier)[1:]
	restored := fmt.Sprintf("The %s was restored on %s.", what, day(*pause.RestoredAt))
	var subject string
	var text []string
	if next != nil {
		subject = "CXTHub: payments for " + pause.Name + " continue"
		text = []string{
			fmt.Sprintf("%s Its %s plan goes on, and so does its automatic payment by PayPal. The next payment is on %s. Nothing was charged while it was deleted.", restored, plan, day(*next)),
			fmt.Sprintf("To stop the payments, cancel the plan under Settings > Billing: %s. If you no longer have access to %s, cancel it in your PayPal account under automatic payments.", s.invitationEmail.baseURL+"/settings/billing", pause.Name),
		}
	} else {
		subject = "CXTHub: payments for " + pause.Name + " have ended"
		stays := fmt.Sprintf("Its %s plan is not renewed", plan)
		if sub.CurrentPeriodEnd != nil {
			stays = fmt.Sprintf("Its %s plan, paid for until %s, is not renewed", plan, day(*sub.CurrentPeriodEnd))
		}
		text = []string{fmt.Sprintf("%s %s. The automatic payment by PayPal is cancelled, and nothing more will be charged.", restored, stays)}
	}
	body := "<h1>" + html.EscapeString(subject) + "</h1>"
	for _, paragraph := range text {
		body += "<p>" + html.EscapeString(paragraph) + "</p>"
	}
	return s.queueNotice(ctx, "billing-pause/"+pause.ID+"/"+pause.DeletionID, domain.EmailMessage{From: s.invitationEmail.from, To: []string{address}, Subject: subject, Text: strings.Join(text, "\n\n"), HTML: body})
}
