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

// BillingGrant is a plan the operator gives without payment, with cxt-admin
// billing-grant: the operator's own accounts before billing is turned on,
// say. A grant follows the rules of a checkout: a repository is given Basic,
// a personal space or an organization Pro, an enterprise account Enterprise, and a subject
// a plan already covers from above is given nothing. It is stored as a
// subscription of provider "operator" that the server never asks a provider
// about. It counts as the subject's one active subscription: a checkout is
// refused while it lasts, except for a trial (BillingPlanTrial).
type BillingGrant struct {
	Subject domain.BillingSubject
	// Tier is the unit's tier; empty means that one. Another is refused.
	Tier domain.BillingTier
	// Quantity is Basic's or Pro's seats, or Enterprise's bundles; at least what the
	// subject's people need, so 0 means that.
	Quantity int
	// Until is when the grant ends; nil: no end.
	Until *time.Time
	// Actor is the operator who granted it.
	Actor string
}

// GrantBilling stores an operator grant and puts the resulting storage
// plans on the subject's spaces, in one transaction.
func GrantBilling(ctx context.Context, store outbound.BillingStore, grant BillingGrant, now time.Time) (domain.BillingSubscription, error) {
	sub, err := planBillingGrant(ctx, store, grant, now, 0)
	if err != nil {
		return domain.BillingSubscription{}, err
	}
	var saved domain.BillingSubscription
	err = store.WithinBilling(ctx, func(ctx context.Context) error {
		subs, err := store.ListBillingSubscriptions(ctx, grant.Subject)
		if err != nil {
			return err
		}
		for _, s := range subs {
			if !s.IsPlanTrial() || s.Status != domain.BillingActive {
				continue
			}
			if s.Entitles(now) {
				return trialRuns(s, "granting a plan")
			}
			if _, err := endTrial(ctx, store, s.Subject, now); err != nil {
				return err
			}
		}
		if saved, err = store.SaveBillingSubscription(ctx, sub); err != nil {
			return err
		}
		subject := grant.Subject
		_, err = store.ApplyBillingPolicies(ctx, &subject, now)
		return err
	})
	return saved, err
}

// planBillingGrant checks a grant and answers the subscription that stores
// it, without storing anything. maxQuantity bounds its seats or bundles; 0
// means the tier's own bound (what PayPal sells).
func planBillingGrant(ctx context.Context, store outbound.BillingStore, grant BillingGrant, now time.Time, maxQuantity int) (domain.BillingSubscription, error) {
	switch {
	case !grant.Subject.Valid():
		return domain.BillingSubscription{}, fmt.Errorf("%w: name a repository, a space or an enterprise", domain.ErrValidation)
	case strings.TrimSpace(grant.Actor) == "":
		return domain.BillingSubscription{}, fmt.Errorf("%w: name the operator who grants it", domain.ErrValidation)
	case grant.Until != nil && !grant.Until.After(now):
		return domain.BillingSubscription{}, fmt.Errorf("%w: a grant ends in the future", domain.ErrValidation)
	}
	info, err := store.BillingDescribeSubject(ctx, grant.Subject)
	if err != nil {
		return domain.BillingSubscription{}, err
	}
	tier, ok := domain.BillingKindTier(info.Kind)
	if !ok {
		return domain.BillingSubscription{}, fmt.Errorf("%w: %s is given no plan", domain.ErrValidation, billingKindName(info.Kind))
	}
	if grant.Tier != "" && grant.Tier != tier {
		return domain.BillingSubscription{}, fmt.Errorf("%w: %s is given %s, not %s", domain.ErrValidation, billingKindName(info.Kind), tier, grant.Tier)
	}
	if covered, err := store.BillingCoveredBy(ctx, grant.Subject, now); err != nil {
		return domain.BillingSubscription{}, err
	} else if covered.Lasting != "" {
		return domain.BillingSubscription{}, fmt.Errorf("%w: %s already covers this %s", domain.ErrConflict, covered.Lasting, info.Kind)
	}
	grant.Tier = tier
	terms, _ := domain.BillingTerms(grant.Tier)
	if grant.Quantity < 0 {
		return domain.BillingSubscription{}, fmt.Errorf("%w: the quantity cannot be negative", domain.ErrValidation)
	}
	people, err := store.BillingPeople(ctx, grant.Subject)
	if err != nil {
		return domain.BillingSubscription{}, err
	}
	// A grant covers its people up to the provider's maximum; a contract
	// (maxQuantity set) counts every person, up to its own maximum.
	needed := terms.QuantityFor(people)
	if maxQuantity == 0 {
		maxQuantity = terms.MaxQuantity
	} else {
		needed = terms.PeopleQuantity(people)
	}
	if needed > maxQuantity {
		return domain.BillingSubscription{}, fmt.Errorf("%w: its %d people need %d %ss; at most %d", domain.ErrValidation, people, needed, terms.Unit, maxQuantity)
	}
	quantity := max(needed, grant.Quantity)
	if quantity > maxQuantity {
		return domain.BillingSubscription{}, fmt.Errorf("%w: at most %d %ss", domain.ErrValidation, maxQuantity, terms.Unit)
	}
	return domain.BillingSubscription{Provider: domain.BillingProviderOperator, SubscriptionID: domain.NewID("grant-"), Subject: grant.Subject, CreatedBy: grant.Actor,
		PlanID: "operator", Tier: grant.Tier, Interval: domain.BillingMonthly, Quantity: quantity, Status: domain.BillingActive,
		CurrentPeriodEnd: grant.Until, ActivatedAt: &now, CreatedAt: now, UpdatedAt: now}, nil
}

// grantName names an operator's row in a message or a log line.
func grantName(s domain.BillingSubscription) string {
	if s.IsPlanTrial() {
		return "trial"
	}
	return "operator grant"
}

// trialRuns refuses what the operator does while a trial runs: it is the
// subject's one active plan, and only the operator ends it early.
func trialRuns(s domain.BillingSubscription, before string) error {
	return fmt.Errorf("%w: trial %s runs until %s; end it with cxt-admin billing-grant --revoke %s before %s", domain.ErrSubscriptionExists,
		s.SubscriptionID, s.CurrentPeriodEnd.UTC().Format(time.RFC3339), s.SubscriptionID, before)
}

// endTrial closes a subject's trial, at its end or now, and puts the
// resulting storage plans on what it covered, in one transaction. What is
// past its limit then has the grace of a first limit. It says whether there
// was a trial to close.
func endTrial(ctx context.Context, store outbound.BillingStore, subject domain.BillingSubject, now time.Time) (bool, error) {
	ended := false
	err := store.WithinBilling(ctx, func(ctx context.Context) error {
		var err error
		if ended, err = store.EndBillingTrial(ctx, subject, now); err != nil || !ended {
			return err
		}
		_, err = store.ApplyBillingPolicies(ctx, &subject, now)
		return err
	})
	return ended && err == nil, err
}

// RevokeBillingGrant ends an operator grant, or a trial, now and puts the
// subject's plans back on its spaces. A grant whose end has already passed is
// marked ended at that end. A contract is ended with EndBillingContract,
// which records who ended it.
func RevokeBillingGrant(ctx context.Context, store outbound.BillingStore, id string, now time.Time) (domain.BillingSubscription, error) {
	var saved domain.BillingSubscription
	err := store.WithinBilling(ctx, func(ctx context.Context) error {
		grant, err := store.GetBillingSubscription(ctx, domain.BillingProviderOperator, id)
		if err != nil {
			return err
		}
		if _, err := store.GetBillingContract(ctx, id); err == nil {
			return fmt.Errorf("%w: %s is a contract; end it with cxt-admin billing-contract --end", domain.ErrConflict, id)
		} else if !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		if grant.Status != domain.BillingActive {
			return fmt.Errorf("%w: the grant has already ended", domain.ErrConflict)
		}
		if grant.IsPlanTrial() {
			if ended, err := endTrial(ctx, store, grant.Subject, now); err != nil {
				return err
			} else if !ended {
				return fmt.Errorf("%w: the trial has already ended", domain.ErrConflict)
			}
			saved, err = store.GetBillingSubscription(ctx, grant.Provider, id)
			return err
		}
		endGrant(&grant, now)
		if saved, err = store.SaveBillingSubscription(ctx, grant); err != nil {
			return err
		}
		subject := grant.Subject
		_, err = store.ApplyBillingPolicies(ctx, &subject, now)
		return err
	})
	return saved, err
}

// endGrant ends an active operator grant at now, or, when its end has
// already passed, marks it ended at that end, which stays as it was.
func endGrant(grant *domain.BillingSubscription, now time.Time) {
	if !grant.Entitles(now) {
		grant.Status, grant.UpdatedAt = domain.BillingExpired, now
		return
	}
	grant.Status, grant.CurrentPeriodEnd, grant.UpdatedAt = domain.BillingCancelled, &now, now
}

// expireStaleGrants marks ended the operator grants among subs that are
// still active past their end, so that they no longer hold the subject's one
// active subscription, keeping their end. A contract's ended event names
// actor, the operator, or "system" when actor is "". A trial is closed with
// the policies it decided (endTrial). It says whether it ended any.
func expireStaleGrants(ctx context.Context, store outbound.BillingStore, subs []domain.BillingSubscription, now time.Time, actor string) (bool, error) {
	expired := false
	for _, s := range subs {
		if s.Provider != domain.BillingProviderOperator || s.Status != domain.BillingActive || s.Entitles(now) {
			continue
		}
		if s.IsPlanTrial() {
			if _, err := endTrial(ctx, store, s.Subject, now); err != nil {
				return false, err
			}
			expired = true
			continue
		}
		err := store.WithinBilling(ctx, func(ctx context.Context) error {
			before := s
			s.Status, s.UpdatedAt = domain.BillingExpired, now
			if _, err := store.SaveBillingSubscription(ctx, s); err != nil {
				return err
			}
			// A contract's history and the enterprise's audit log say that
			// its term passed, and who marked it ended: the operator
			// recording the next contract, or the server ("system").
			contract, err := store.GetBillingContract(ctx, s.SubscriptionID)
			if errors.Is(err, domain.ErrNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			eventActor, auditActor := actor, "operator:"+actor
			if actor == "" {
				eventActor, auditActor = "system", "system"
			}
			if err := contractEvent(ctx, store, s.SubscriptionID, "", domain.BillingContractEnded, eventActor, contractTerms(before, contract), contractTerms(s, contract), now); err != nil {
				return err
			}
			return appendEnterpriseAudit(ctx, store, s, auditActor, "enterprise.contract.ended", s.SubscriptionID, now)
		})
		if err != nil {
			return false, err
		}
		expired = true
	}
	return expired, nil
}
