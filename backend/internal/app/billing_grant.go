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
// refused while it lasts.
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
		var err error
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
	} else if covered != "" {
		return domain.BillingSubscription{}, fmt.Errorf("%w: %s already covers this %s", domain.ErrConflict, covered, info.Kind)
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
	if maxQuantity == 0 {
		maxQuantity = terms.MaxQuantity
	}
	quantity := max(terms.QuantityFor(people), grant.Quantity)
	if quantity > maxQuantity {
		return domain.BillingSubscription{}, fmt.Errorf("%w: at most %d %ss", domain.ErrValidation, maxQuantity, terms.Unit)
	}
	return domain.BillingSubscription{Provider: domain.BillingProviderOperator, SubscriptionID: domain.NewID("grant-"), Subject: grant.Subject, CreatedBy: grant.Actor,
		PlanID: "operator", Tier: grant.Tier, Interval: domain.BillingMonthly, Quantity: quantity, Status: domain.BillingActive,
		CurrentPeriodEnd: grant.Until, ActivatedAt: &now, CreatedAt: now, UpdatedAt: now}, nil
}

// RevokeBillingGrant ends an operator grant now and puts the subject's plans
// back on its spaces. A grant whose end has already passed is marked ended
// at that end. A contract is ended with EndBillingContract, which records
// who ended it.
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
// active subscription, keeping their end. It says whether it ended any.
func expireStaleGrants(ctx context.Context, store outbound.BillingStore, subs []domain.BillingSubscription, now time.Time) (bool, error) {
	expired := false
	for _, s := range subs {
		if s.Provider != domain.BillingProviderOperator || s.Status != domain.BillingActive || s.Entitles(now) {
			continue
		}
		s.Status, s.UpdatedAt = domain.BillingExpired, now
		if _, err := store.SaveBillingSubscription(ctx, s); err != nil {
			return false, err
		}
		expired = true
	}
	return expired, nil
}
