package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// BillingGrant is a plan the operator gives without payment, with cxt-admin
// billing-grant: the operator's own accounts before billing is turned on,
// say. A grant follows the billing units, as a checkout does: a repository is
// given Basic, an organization Pro, an enterprise account Enterprise; a
// personal space is given nothing, and neither is a subject a plan already
// covers from above. It is stored as a
// subscription of provider "operator" that the server never asks a provider
// about. It counts as the subject's one active subscription: a checkout is
// refused while it lasts.
type BillingGrant struct {
	Subject domain.BillingSubject
	// Tier is the unit's tier; empty means that one. Another is refused.
	Tier domain.BillingTier
	// Bundles is the number of Enterprise bundles (1 TiB each); other
	// tiers hold one.
	Bundles int
	// Until is when the grant ends; nil: no end.
	Until *time.Time
	// Actor is the operator who granted it.
	Actor string
}

// GrantBilling stores an operator grant and puts the resulting storage
// plans on the subject's spaces, in one transaction.
func GrantBilling(ctx context.Context, store outbound.BillingStore, grant BillingGrant, now time.Time) (domain.BillingSubscription, error) {
	switch {
	case !grant.Subject.Valid():
		return domain.BillingSubscription{}, fmt.Errorf("%w: name an organization or an enterprise", domain.ErrValidation)
	case strings.TrimSpace(grant.Actor) == "":
		return domain.BillingSubscription{}, fmt.Errorf("%w: name the operator who grants it", domain.ErrValidation)
	case grant.Until != nil && !grant.Until.After(now):
		return domain.BillingSubscription{}, fmt.Errorf("%w: a grant ends in the future", domain.ErrValidation)
	}
	info, err := store.BillingDescribeSubject(ctx, grant.Subject)
	if err != nil {
		return domain.BillingSubscription{}, err
	}
	tier, ok := domain.BillingUnitTier(info.Kind)
	if !ok {
		return domain.BillingSubscription{}, fmt.Errorf("%w: a personal space is given no plan: Basic is for one of its repositories, Pro for an organization", domain.ErrValidation)
	}
	if grant.Tier != "" && grant.Tier != tier {
		return domain.BillingSubscription{}, fmt.Errorf("%w: an %s is given %s, not %s", domain.ErrValidation, info.Kind, tier, grant.Tier)
	}
	if covered, err := store.BillingCoveredBy(ctx, grant.Subject, now); err != nil {
		return domain.BillingSubscription{}, err
	} else if covered != "" {
		return domain.BillingSubscription{}, fmt.Errorf("%w: %s already covers this %s", domain.ErrConflict, covered, info.Kind)
	}
	grant.Tier = tier
	terms, _ := domain.BillingTerms(grant.Tier)
	quantity := 1
	if terms.Unit == "bundle" {
		quantity = max(grant.Bundles, 1)
		if quantity > terms.MaxQuantity {
			return domain.BillingSubscription{}, fmt.Errorf("%w: at most %d bundles", domain.ErrValidation, terms.MaxQuantity)
		}
	} else if grant.Bundles > 1 {
		return domain.BillingSubscription{}, fmt.Errorf("%w: only Enterprise is granted in bundles", domain.ErrValidation)
	}
	sub := domain.BillingSubscription{Provider: domain.BillingProviderOperator, SubscriptionID: domain.NewID("grant-"), Subject: grant.Subject, CreatedBy: grant.Actor,
		PlanID: "operator", Tier: grant.Tier, Interval: domain.BillingMonthly, Quantity: quantity, Status: domain.BillingActive,
		CurrentPeriodEnd: grant.Until, ActivatedAt: &now, CreatedAt: now, UpdatedAt: now}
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

// RevokeBillingGrant ends an operator grant now and puts the subject's plans
// back on its spaces.
func RevokeBillingGrant(ctx context.Context, store outbound.BillingStore, id string, now time.Time) (domain.BillingSubscription, error) {
	var saved domain.BillingSubscription
	err := store.WithinBilling(ctx, func(ctx context.Context) error {
		grant, err := store.GetBillingSubscription(ctx, domain.BillingProviderOperator, id)
		if err != nil {
			return err
		}
		if grant.Status != domain.BillingActive {
			return fmt.Errorf("%w: the grant has already ended", domain.ErrConflict)
		}
		grant.Status, grant.CurrentPeriodEnd, grant.UpdatedAt = domain.BillingCancelled, &now, now
		if saved, err = store.SaveBillingSubscription(ctx, grant); err != nil {
			return err
		}
		subject := grant.Subject
		_, err = store.ApplyBillingPolicies(ctx, &subject, now)
		return err
	})
	return saved, err
}
