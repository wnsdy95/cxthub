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

// BillingContractInput is a custom contract the operator records with
// cxt-admin billing-contract: an enterprise's Enterprise plan, paid by
// invoice for an annual term instead of at PayPal.
type BillingContractInput struct {
	// Subject is the enterprise. Only an enterprise has a contract.
	Subject domain.BillingSubject
	// Reference is the contract or purchase order number.
	Reference string
	// Bundles of ten people; at least domain.BillingContractMinBundles and
	// what the enterprise's people need, so 0 means the larger of the two.
	Bundles int
	// Until is the end of the contract's term.
	Until time.Time
	// StorageBytes is the storage agreed, 0 for none.
	StorageBytes int64
	Actor        string
}

// PlanBillingContract checks a contract and answers the grant and the
// contract that record it, without storing anything: the dry run of
// cxt-admin billing-contract.
func PlanBillingContract(ctx context.Context, store outbound.BillingStore, in BillingContractInput, now time.Time) (domain.BillingSubscription, domain.BillingContract, error) {
	switch {
	case in.Subject.Kind != domain.BillingSubjectEnterprise:
		return domain.BillingSubscription{}, domain.BillingContract{}, fmt.Errorf("%w: a contract is for an enterprise", domain.ErrValidation)
	case !domain.ValidBillingReference(in.Reference):
		return domain.BillingSubscription{}, domain.BillingContract{}, fmt.Errorf("%w: a contract's reference is 1 to 64 letters, digits, '.', '_', '/' and '-'", domain.ErrValidation)
	case in.StorageBytes < 0:
		return domain.BillingSubscription{}, domain.BillingContract{}, fmt.Errorf("%w: the agreed storage cannot be negative", domain.ErrValidation)
	}
	if err := checkContractTerm(in.Until, now); err != nil {
		return domain.BillingSubscription{}, domain.BillingContract{}, err
	}
	until := in.Until.UTC()
	sub, err := planBillingGrant(ctx, store, BillingGrant{Subject: in.Subject, Tier: domain.BillingTierEnterprise, Quantity: max(in.Bundles, domain.BillingContractMinBundles), Until: &until, Actor: in.Actor}, now)
	if err != nil {
		return domain.BillingSubscription{}, domain.BillingContract{}, err
	}
	sub.SubscriptionID, sub.PlanID, sub.Interval = domain.NewID("contract-"), domain.BillingPlanContract, domain.BillingAnnual
	contract := domain.BillingContract{SubscriptionID: sub.SubscriptionID, Reference: in.Reference, StorageBytes: in.StorageBytes, CreatedBy: in.Actor,
		CreatedAt: now, UpdatedAt: now, Invoices: []domain.BillingInvoice{}}
	return sub, contract, nil
}

// checkContractTerm refuses a term that has ended or that ends further ahead
// than a contract may be recorded for.
func checkContractTerm(until, now time.Time) error {
	switch {
	case !until.After(now):
		return fmt.Errorf("%w: a contract's term ends in the future", domain.ErrValidation)
	case until.After(now.Add(domain.BillingContractLongestTerm)):
		return fmt.Errorf("%w: a contract's term ends within three years", domain.ErrValidation)
	}
	return nil
}

// RecordBillingContract stores a contract and its grant, and puts the
// Enterprise plan on the enterprise's organizations, in one transaction. The
// grant is the enterprise's one active subscription: a checkout is refused
// while it lasts, and one in place refuses the contract.
func RecordBillingContract(ctx context.Context, store outbound.BillingStore, in BillingContractInput, now time.Time) (domain.BillingSubscription, domain.BillingContract, error) {
	sub, contract, err := PlanBillingContract(ctx, store, in, now)
	if err != nil {
		return domain.BillingSubscription{}, domain.BillingContract{}, err
	}
	var saved domain.BillingSubscription
	err = store.WithinBilling(ctx, func(ctx context.Context) error {
		var err error
		if saved, err = store.SaveBillingSubscription(ctx, sub); err != nil {
			return err
		}
		if err = store.SaveBillingContract(ctx, contract); err != nil {
			return err
		}
		subject := in.Subject
		_, err = store.ApplyBillingPolicies(ctx, &subject, now)
		return err
	})
	return saved, contract, err
}

// BillingContractRenewal changes a contract that is in force: a later end of
// its term, and optionally its bundles, reference and agreed storage.
type BillingContractRenewal struct {
	SubscriptionID string
	// Until is the new end of the term; zero keeps it.
	Until time.Time
	// Bundles; 0 keeps them. Never fewer than the minimum or than what the
	// enterprise's people need.
	Bundles int
	// Reference; empty keeps it.
	Reference string
	// StorageBytes; nil keeps it, 0 clears it.
	StorageBytes *int64
	Actor        string
}

// PlanBillingContractRenewal checks a renewal and answers the grant and the
// contract it would store.
func PlanBillingContractRenewal(ctx context.Context, store outbound.BillingStore, r BillingContractRenewal, now time.Time) (domain.BillingSubscription, domain.BillingContract, error) {
	if strings.TrimSpace(r.Actor) == "" {
		return domain.BillingSubscription{}, domain.BillingContract{}, fmt.Errorf("%w: name the operator who renews it", domain.ErrValidation)
	}
	sub, contract, err := activeContract(ctx, store, r.SubscriptionID, now)
	if err != nil {
		return domain.BillingSubscription{}, domain.BillingContract{}, err
	}
	if !r.Until.IsZero() {
		if err := checkContractTerm(r.Until, now); err != nil {
			return domain.BillingSubscription{}, domain.BillingContract{}, err
		}
		if sub.CurrentPeriodEnd != nil && !r.Until.After(*sub.CurrentPeriodEnd) {
			return domain.BillingSubscription{}, domain.BillingContract{}, fmt.Errorf("%w: a renewal ends the term later than %s", domain.ErrValidation, sub.CurrentPeriodEnd.Format(time.RFC3339))
		}
		until := r.Until.UTC()
		sub.CurrentPeriodEnd = &until
	}
	if r.Bundles < 0 {
		return domain.BillingSubscription{}, domain.BillingContract{}, fmt.Errorf("%w: the bundles cannot be negative", domain.ErrValidation)
	}
	terms, _ := domain.BillingTerms(domain.BillingTierEnterprise)
	people, err := store.BillingPeople(ctx, sub.Subject)
	if err != nil {
		return domain.BillingSubscription{}, domain.BillingContract{}, err
	}
	bundles := sub.Quantity
	if r.Bundles > 0 {
		bundles = r.Bundles
	}
	sub.Quantity = max(bundles, domain.BillingContractMinBundles, terms.QuantityFor(people))
	if sub.Quantity > terms.MaxQuantity {
		return domain.BillingSubscription{}, domain.BillingContract{}, fmt.Errorf("%w: at most %d bundles", domain.ErrValidation, terms.MaxQuantity)
	}
	if r.Reference != "" {
		if !domain.ValidBillingReference(r.Reference) {
			return domain.BillingSubscription{}, domain.BillingContract{}, fmt.Errorf("%w: a contract's reference is 1 to 64 letters, digits, '.', '_', '/' and '-'", domain.ErrValidation)
		}
		contract.Reference = r.Reference
	}
	if r.StorageBytes != nil {
		if *r.StorageBytes < 0 {
			return domain.BillingSubscription{}, domain.BillingContract{}, fmt.Errorf("%w: the agreed storage cannot be negative", domain.ErrValidation)
		}
		contract.StorageBytes = *r.StorageBytes
	}
	sub.UpdatedAt, contract.UpdatedAt = now, now
	return sub, contract, nil
}

// RenewBillingContract stores a renewal and puts the resulting plans on the
// enterprise's organizations, in one transaction.
func RenewBillingContract(ctx context.Context, store outbound.BillingStore, r BillingContractRenewal, now time.Time) (domain.BillingSubscription, domain.BillingContract, error) {
	var saved domain.BillingSubscription
	var contract domain.BillingContract
	err := store.WithinBilling(ctx, func(ctx context.Context) error {
		sub, planned, err := PlanBillingContractRenewal(ctx, store, r, now)
		if err != nil {
			return err
		}
		if saved, err = store.SaveBillingSubscription(ctx, sub); err != nil {
			return err
		}
		if err = store.SaveBillingContract(ctx, planned); err != nil {
			return err
		}
		contract = planned
		subject := sub.Subject
		_, err = store.ApplyBillingPolicies(ctx, &subject, now)
		return err
	})
	return saved, contract, err
}

// activeContract answers a contract's grant, which must still be in force,
// and the contract.
func activeContract(ctx context.Context, store outbound.BillingStore, id string, now time.Time) (domain.BillingSubscription, domain.BillingContract, error) {
	sub, err := store.GetBillingSubscription(ctx, domain.BillingProviderOperator, id)
	if err != nil {
		return domain.BillingSubscription{}, domain.BillingContract{}, err
	}
	contract, err := store.GetBillingContract(ctx, id)
	if err != nil {
		return domain.BillingSubscription{}, domain.BillingContract{}, err
	}
	if sub.Status != domain.BillingActive || !sub.Entitles(now) {
		return domain.BillingSubscription{}, domain.BillingContract{}, fmt.Errorf("%w: the contract has ended; record a new one", domain.ErrConflict)
	}
	return sub, contract, nil
}

// BillingInvoiceInput is an invoice the operator sent by hand for a
// contract. It is due domain.BillingInvoiceNetTerms after it was issued.
type BillingInvoiceInput struct {
	SubscriptionID string
	// Reference is the invoice's number, as sent.
	Reference   string
	AmountCents int64
	IssuedAt    time.Time
	Actor       string
}

// PlanBillingInvoice checks an invoice and answers the record it would
// store. The contract may have ended: its last invoice is often sent after.
func PlanBillingInvoice(ctx context.Context, store outbound.BillingStore, in BillingInvoiceInput, now time.Time) (domain.BillingInvoice, error) {
	switch {
	case !domain.ValidBillingReference(in.Reference):
		return domain.BillingInvoice{}, fmt.Errorf("%w: an invoice's reference is 1 to 64 letters, digits, '.', '_', '/' and '-'", domain.ErrValidation)
	case in.AmountCents <= 0:
		return domain.BillingInvoice{}, fmt.Errorf("%w: an invoice is for an amount", domain.ErrValidation)
	case in.IssuedAt.IsZero() || in.IssuedAt.After(now):
		return domain.BillingInvoice{}, fmt.Errorf("%w: record an invoice once it is issued", domain.ErrValidation)
	case strings.TrimSpace(in.Actor) == "":
		return domain.BillingInvoice{}, fmt.Errorf("%w: name the operator who records it", domain.ErrValidation)
	}
	contract, err := store.GetBillingContract(ctx, in.SubscriptionID)
	if err != nil {
		return domain.BillingInvoice{}, err
	}
	for _, i := range contract.Invoices {
		if i.Reference == in.Reference {
			return domain.BillingInvoice{}, fmt.Errorf("%w: the contract already has invoice %s (%s)", domain.ErrConflict, in.Reference, i.ID)
		}
	}
	issued := in.IssuedAt.UTC()
	return domain.BillingInvoice{ID: domain.NewID("inv_"), SubscriptionID: in.SubscriptionID, Reference: in.Reference, AmountCents: in.AmountCents,
		IssuedAt: issued, DueAt: issued.Add(domain.BillingInvoiceNetTerms), RecordedBy: in.Actor, CreatedAt: now}, nil
}

// RecordBillingInvoice stores an invoice of a contract.
func RecordBillingInvoice(ctx context.Context, store outbound.BillingStore, in BillingInvoiceInput, now time.Time) (domain.BillingInvoice, error) {
	invoice, err := PlanBillingInvoice(ctx, store, in, now)
	if err != nil {
		return domain.BillingInvoice{}, err
	}
	return invoice, store.AddBillingInvoice(ctx, invoice)
}

// PayBillingInvoice records that an invoice was paid at paidAt; an
// enterprise whose settings an overdue invoice froze has them open again.
func PayBillingInvoice(ctx context.Context, store outbound.BillingStore, id string, paidAt time.Time, actor string, now time.Time) (domain.BillingInvoice, error) {
	invoice, err := store.GetBillingInvoice(ctx, id)
	switch {
	case err != nil:
		return domain.BillingInvoice{}, err
	case strings.TrimSpace(actor) == "":
		return domain.BillingInvoice{}, fmt.Errorf("%w: name the operator who records it", domain.ErrValidation)
	case paidAt.After(now) || paidAt.Before(invoice.IssuedAt):
		return domain.BillingInvoice{}, fmt.Errorf("%w: an invoice is paid after it is issued, and no later than now", domain.ErrValidation)
	case invoice.PaidAt != nil:
		return domain.BillingInvoice{}, fmt.Errorf("%w: the invoice is already paid", domain.ErrConflict)
	}
	return store.PayBillingInvoice(ctx, id, paidAt.UTC(), actor)
}

// enterpriseContract answers the contract of an enterprise's entitling
// grant, and false when it has none.
func (b *BillingService) enterpriseContract(ctx context.Context, sub domain.BillingSubscription) (domain.BillingContract, bool, error) {
	if sub.Provider != domain.BillingProviderOperator || sub.Subject.Kind != domain.BillingSubjectEnterprise {
		return domain.BillingContract{}, false, nil
	}
	contract, err := b.store.GetBillingContract(ctx, sub.SubscriptionID)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.BillingContract{}, false, nil
	}
	return contract, err == nil, err
}
