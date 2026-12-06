package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// Custom contracts (cxt-admin billing-contract): an enterprise's Enterprise
// plan paid by invoice under a contract for at least 5 bundles (50 seats)
// and an annual term. Each change has a Plan function, the dry run, which
// makes every check the change makes and stores nothing, and a function
// that makes it: the checks again, the change, the contract's history and
// the enterprise's audit log, in one transaction.

// billingPendingApproval is how long a PayPal checkout may still be
// approved: billing's refresh reads pending subscriptions this long.
const billingPendingApproval = 72 * time.Hour

// BillingContractInput is a contract the operator records.
type BillingContractInput struct {
	// Subject is the enterprise. Only an enterprise has a contract.
	Subject domain.BillingSubject
	// Reference is the contract or purchase order number.
	Reference string
	// Bundles of ten seats; at least domain.BillingContractMinBundles and
	// what the enterprise's people need, so 0 means the larger of the two.
	Bundles int
	// From is when the term began; zero means now. It may be up to
	// domain.BillingContractLateStart before now.
	From time.Time
	// Until is the end of the term: at least twelve months after From.
	Until time.Time
	// StorageBytes is the storage agreed, 0 for none.
	StorageBytes int64
	Actor        string
}

// BillingContractPlan is what recording a contract stores, and what the
// operator should know first.
type BillingContractPlan struct {
	Subscription domain.BillingSubscription `json:"subscription"`
	Contract     domain.BillingContract     `json:"contract"`
	// Expire are the enterprise's operator grants past their end that are
	// marked ended, keeping their end, so that the contract can be the
	// enterprise's one active subscription.
	Expire   []domain.BillingSubscription `json:"expire,omitempty"`
	Warnings []string                     `json:"warnings,omitempty"`
}

// PlanBillingContract checks a contract and answers what recording it
// stores, without storing anything.
func PlanBillingContract(ctx context.Context, store outbound.BillingStore, in BillingContractInput, now time.Time) (BillingContractPlan, error) {
	from := in.From
	if from.IsZero() {
		from = now
	}
	from, until := from.UTC(), in.Until.UTC()
	switch {
	case in.Subject.Kind != domain.BillingSubjectEnterprise:
		return BillingContractPlan{}, fmt.Errorf("%w: a contract is for an enterprise", domain.ErrValidation)
	case !domain.ValidBillingReference(in.Reference):
		return BillingContractPlan{}, fmt.Errorf("%w: a contract's reference is 1 to 64 letters, digits, '.', '_', '/' and '-'", domain.ErrValidation)
	case in.StorageBytes < 0 || in.StorageBytes > domain.BillingMaxAgreedStorage:
		return BillingContractPlan{}, fmt.Errorf("%w: the agreed storage is between 0 and 1 PiB", domain.ErrValidation)
	case from.After(now) || from.Before(now.Add(-domain.BillingContractLateStart)):
		return BillingContractPlan{}, fmt.Errorf("%w: a contract's term began at most 31 days ago, and not in the future", domain.ErrValidation)
	case until.Before(domain.BillingContractShortestEnd(from)):
		return BillingContractPlan{}, fmt.Errorf("%w: a contract's term is annual: it ends at least twelve months after it began (%s)", domain.ErrValidation, domain.BillingContractShortestEnd(from).Format(time.RFC3339))
	case until.After(now.Add(domain.BillingContractLongestTerm)):
		return BillingContractPlan{}, fmt.Errorf("%w: a contract's term ends within three years", domain.ErrValidation)
	case in.Bundles < 0 || in.Bundles > domain.BillingContractMaxBundles:
		return BillingContractPlan{}, fmt.Errorf("%w: a contract holds 5 to %d bundles", domain.ErrValidation, domain.BillingContractMaxBundles)
	}
	plan := BillingContractPlan{}
	subs, err := store.ListBillingSubscriptions(ctx, in.Subject)
	if err != nil {
		return BillingContractPlan{}, err
	}
	for _, s := range subs {
		switch {
		case s.Provider == domain.BillingProviderPayPal && (s.Status == domain.BillingActive || s.Status == domain.BillingApproved || s.Status == domain.BillingSuspended):
			return BillingContractPlan{}, fmt.Errorf("%w: PayPal subscription %s is %s; cancel it at PayPal before recording a contract", domain.ErrSubscriptionExists, s.SubscriptionID, s.Status)
		case s.Provider == domain.BillingProviderPayPal && s.Status == domain.BillingApprovalPending && s.CreatedAt.After(now.Add(-billingPendingApproval)):
			return BillingContractPlan{}, fmt.Errorf("%w: PayPal checkout %s, started %s, may still be approved; record the contract after %s", domain.ErrSubscriptionExists,
				s.SubscriptionID, s.CreatedAt.UTC().Format(time.RFC3339), s.CreatedAt.Add(billingPendingApproval).UTC().Format(time.RFC3339))
		case s.Provider == domain.BillingProviderPayPal && s.Status == domain.BillingApprovalPending:
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("PayPal checkout %s, started %s, is past the %s in which it is followed; if the payer still approves it, PayPal charges it while the contract runs: refund that payment and cancel it at PayPal",
				s.SubscriptionID, s.CreatedAt.UTC().Format(time.RFC3339), billingPendingApproval))
		case s.Provider == domain.BillingProviderPayPal && s.Entitles(now) && s.CurrentPeriodEnd != nil:
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("PayPal subscription %s is %s but paid until %s: the contract overlaps that period", s.SubscriptionID, s.Status, s.CurrentPeriodEnd.UTC().Format(time.RFC3339)))
		case s.Provider == domain.BillingProviderOperator && s.Status == domain.BillingActive && s.Entitles(now):
			return BillingContractPlan{}, fmt.Errorf("%w: operator grant %s is active; end it before recording a contract", domain.ErrSubscriptionExists, s.SubscriptionID)
		case s.Provider == domain.BillingProviderOperator && s.Status == domain.BillingActive:
			plan.Expire = append(plan.Expire, s)
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("operator grant %s ended %s; it is marked ended", s.SubscriptionID, s.CurrentPeriodEnd.UTC().Format(time.RFC3339)))
		}
	}
	plan.Subscription, err = planBillingGrant(ctx, store, BillingGrant{Subject: in.Subject, Tier: domain.BillingTierEnterprise, Quantity: max(in.Bundles, domain.BillingContractMinBundles),
		Until: &until, Actor: in.Actor}, now, domain.BillingContractMaxBundles)
	if err != nil {
		return BillingContractPlan{}, err
	}
	plan.Subscription.SubscriptionID, plan.Subscription.PlanID, plan.Subscription.Interval = domain.NewID("contract-"), domain.BillingPlanContract, domain.BillingAnnual
	plan.Contract = domain.BillingContract{SubscriptionID: plan.Subscription.SubscriptionID, Reference: in.Reference, StorageBytes: in.StorageBytes, TermStart: from,
		CreatedBy: in.Actor, CreatedAt: now, UpdatedAt: now, Invoices: []domain.BillingInvoice{}}
	return plan, nil
}

// RecordBillingContract stores a contract and its grant, marks ended the
// enterprise's grants past their end, and puts the Enterprise plan on the
// enterprise's organizations, in one transaction. The grant is the
// enterprise's one active subscription: a checkout is refused while it lasts.
func RecordBillingContract(ctx context.Context, store outbound.BillingStore, in BillingContractInput, now time.Time) (BillingContractPlan, error) {
	var plan BillingContractPlan
	err := store.WithinBilling(ctx, func(ctx context.Context) error {
		var err error
		if plan, err = PlanBillingContract(ctx, store, in, now); err != nil {
			return err
		}
		if _, err = expireStaleGrants(ctx, store, plan.Expire, now, in.Actor); err != nil {
			return err
		}
		if plan.Subscription, err = store.SaveBillingSubscription(ctx, plan.Subscription); err != nil {
			return err
		}
		if err = store.SaveBillingContract(ctx, plan.Contract); err != nil {
			return err
		}
		terms := contractTerms(plan.Subscription, plan.Contract)
		if err = contractEvent(ctx, store, plan.Contract.SubscriptionID, "", domain.BillingContractRecorded, in.Actor, nil, terms, now); err != nil {
			return err
		}
		if err = contractAudit(ctx, store, plan.Subscription, in.Actor, "enterprise.contract.recorded", plan.Contract.SubscriptionID, now); err != nil {
			return err
		}
		subject := in.Subject
		_, err = store.ApplyBillingPolicies(ctx, &subject, now)
		return err
	})
	return plan, err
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

// BillingContractChange is a contract's grant and contract after a change,
// and its terms before and after.
type BillingContractChange struct {
	Subscription domain.BillingSubscription  `json:"subscription"`
	Contract     domain.BillingContract      `json:"contract"`
	Before       domain.BillingContractTerms `json:"before"`
	After        domain.BillingContractTerms `json:"after"`
}

// PlanBillingContractRenewal checks a renewal and answers what it stores.
func PlanBillingContractRenewal(ctx context.Context, store outbound.BillingStore, r BillingContractRenewal, now time.Time) (BillingContractChange, error) {
	if strings.TrimSpace(r.Actor) == "" {
		return BillingContractChange{}, fmt.Errorf("%w: name the operator who renews it", domain.ErrValidation)
	}
	sub, contract, err := activeContract(ctx, store, r.SubscriptionID, now)
	if err != nil {
		return BillingContractChange{}, err
	}
	change := BillingContractChange{Before: contractTerms(sub, contract)}
	if !r.Until.IsZero() {
		until := r.Until.UTC()
		switch {
		case until.After(now.Add(domain.BillingContractLongestTerm)):
			return BillingContractChange{}, fmt.Errorf("%w: a contract's term ends within three years", domain.ErrValidation)
		case sub.CurrentPeriodEnd != nil && !until.After(*sub.CurrentPeriodEnd):
			return BillingContractChange{}, fmt.Errorf("%w: a renewal ends the term later than %s", domain.ErrValidation, sub.CurrentPeriodEnd.UTC().Format(time.RFC3339))
		}
		sub.CurrentPeriodEnd = &until
	}
	if r.Bundles < 0 || r.Bundles > domain.BillingContractMaxBundles {
		return BillingContractChange{}, fmt.Errorf("%w: a contract holds 5 to %d bundles", domain.ErrValidation, domain.BillingContractMaxBundles)
	}
	terms, _ := domain.BillingTerms(domain.BillingTierEnterprise)
	people, err := store.BillingPeople(ctx, sub.Subject)
	if err != nil {
		return BillingContractChange{}, err
	}
	bundles := sub.Quantity
	if r.Bundles > 0 {
		bundles = r.Bundles
	}
	// A contract counts every person, past PayPal's 100 bundles.
	needed := terms.PeopleQuantity(people)
	if needed > domain.BillingContractMaxBundles {
		return BillingContractChange{}, fmt.Errorf("%w: the enterprise's %d people need %d bundles; a contract holds at most %d", domain.ErrValidation, people, needed, domain.BillingContractMaxBundles)
	}
	sub.Quantity = max(bundles, domain.BillingContractMinBundles, needed)
	if r.Reference != "" {
		if !domain.ValidBillingReference(r.Reference) {
			return BillingContractChange{}, fmt.Errorf("%w: a contract's reference is 1 to 64 letters, digits, '.', '_', '/' and '-'", domain.ErrValidation)
		}
		contract.Reference = r.Reference
	}
	if r.StorageBytes != nil {
		if *r.StorageBytes < 0 || *r.StorageBytes > domain.BillingMaxAgreedStorage {
			return BillingContractChange{}, fmt.Errorf("%w: the agreed storage is between 0 and 1 PiB", domain.ErrValidation)
		}
		contract.StorageBytes = *r.StorageBytes
	}
	sub.UpdatedAt, contract.UpdatedAt = now, now
	change.Subscription, change.Contract, change.After = sub, contract, contractTerms(sub, contract)
	return change, nil
}

// RenewBillingContract stores a renewal, its history and audit entry, and
// puts the resulting plans on the enterprise's organizations, in one
// transaction.
func RenewBillingContract(ctx context.Context, store outbound.BillingStore, r BillingContractRenewal, now time.Time) (BillingContractChange, error) {
	var change BillingContractChange
	err := store.WithinBilling(ctx, func(ctx context.Context) error {
		var err error
		if change, err = PlanBillingContractRenewal(ctx, store, r, now); err != nil {
			return err
		}
		if change.Subscription, err = store.SaveBillingSubscription(ctx, change.Subscription); err != nil {
			return err
		}
		if err = store.SaveBillingContract(ctx, change.Contract); err != nil {
			return err
		}
		if err = contractEvent(ctx, store, r.SubscriptionID, "", domain.BillingContractRenewed, r.Actor, change.Before, change.After, now); err != nil {
			return err
		}
		if err = contractAudit(ctx, store, change.Subscription, r.Actor, "enterprise.contract.renewed", r.SubscriptionID, now); err != nil {
			return err
		}
		subject := change.Subscription.Subject
		_, err = store.ApplyBillingPolicies(ctx, &subject, now)
		return err
	})
	return change, err
}

// PlanEndBillingContract checks ending a contract now and answers what it
// stores: a contract in force ends now; one whose term has passed is marked
// ended at its end, which stays.
func PlanEndBillingContract(ctx context.Context, store outbound.BillingStore, id, actor string, now time.Time) (BillingContractChange, error) {
	if strings.TrimSpace(actor) == "" {
		return BillingContractChange{}, fmt.Errorf("%w: name the operator who ends it", domain.ErrValidation)
	}
	sub, err := store.GetBillingSubscription(ctx, domain.BillingProviderOperator, id)
	if err != nil {
		return BillingContractChange{}, err
	}
	contract, err := store.GetBillingContract(ctx, id)
	if err != nil {
		return BillingContractChange{}, err
	}
	if sub.Status != domain.BillingActive {
		return BillingContractChange{}, fmt.Errorf("%w: the contract has already ended", domain.ErrConflict)
	}
	change := BillingContractChange{Before: contractTerms(sub, contract)}
	endGrant(&sub, now)
	change.Subscription, change.Contract, change.After = sub, contract, contractTerms(sub, contract)
	return change, nil
}

// EndBillingContract ends a contract, records who ended it, and puts the
// enterprise's organizations back on their own plans, in one transaction.
// Its invoices stay: those still owed are shown and, past their grace,
// freeze the enterprise's settings until they are paid or voided.
func EndBillingContract(ctx context.Context, store outbound.BillingStore, id, actor string, now time.Time) (BillingContractChange, error) {
	var change BillingContractChange
	err := store.WithinBilling(ctx, func(ctx context.Context) error {
		var err error
		if change, err = PlanEndBillingContract(ctx, store, id, actor, now); err != nil {
			return err
		}
		if change.Subscription, err = store.SaveBillingSubscription(ctx, change.Subscription); err != nil {
			return err
		}
		if err = contractEvent(ctx, store, id, "", domain.BillingContractEnded, actor, change.Before, change.After, now); err != nil {
			return err
		}
		if err = contractAudit(ctx, store, change.Subscription, actor, "enterprise.contract.ended", id, now); err != nil {
			return err
		}
		subject := change.Subscription.Subject
		_, err = store.ApplyBillingPolicies(ctx, &subject, now)
		return err
	})
	return change, err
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

// BillingInvoicePlan is the invoice a change stores, and what the operator
// should know first.
type BillingInvoicePlan struct {
	Invoice  domain.BillingInvoice `json:"invoice"`
	Warnings []string              `json:"warnings,omitempty"`
}

// PlanBillingInvoice checks an invoice and answers the record it would
// store. The contract may have ended: its last invoice is often sent after.
func PlanBillingInvoice(ctx context.Context, store outbound.BillingStore, in BillingInvoiceInput, now time.Time) (BillingInvoicePlan, error) {
	switch {
	case !domain.ValidBillingReference(in.Reference):
		return BillingInvoicePlan{}, fmt.Errorf("%w: an invoice's reference is 1 to 64 letters, digits, '.', '_', '/' and '-'", domain.ErrValidation)
	case in.AmountCents <= 0:
		return BillingInvoicePlan{}, fmt.Errorf("%w: an invoice is for an amount", domain.ErrValidation)
	case in.IssuedAt.IsZero() || in.IssuedAt.After(now):
		return BillingInvoicePlan{}, fmt.Errorf("%w: record an invoice once it is issued", domain.ErrValidation)
	case strings.TrimSpace(in.Actor) == "":
		return BillingInvoicePlan{}, fmt.Errorf("%w: name the operator who records it", domain.ErrValidation)
	}
	contract, err := store.GetBillingContract(ctx, in.SubscriptionID)
	if err != nil {
		return BillingInvoicePlan{}, err
	}
	if earliest := contract.TermStart.Add(-domain.BillingInvoiceEarliest); in.IssuedAt.Before(earliest) {
		return BillingInvoicePlan{}, fmt.Errorf("%w: an invoice of this contract is issued after %s, a year before its term began", domain.ErrValidation, earliest.UTC().Format(time.RFC3339))
	}
	for _, i := range contract.Invoices {
		if i.Reference == in.Reference {
			return BillingInvoicePlan{}, fmt.Errorf("%w: the contract already has invoice %s (%s)", domain.ErrConflict, in.Reference, i.ID)
		}
	}
	issued := in.IssuedAt.UTC()
	plan := BillingInvoicePlan{Invoice: domain.BillingInvoice{ID: domain.NewID("inv_"), SubscriptionID: in.SubscriptionID, ContractReference: contract.Reference, Reference: in.Reference,
		AmountCents: in.AmountCents, IssuedAt: issued, DueAt: issued.Add(domain.BillingInvoiceNetTerms), RecordedBy: in.Actor, CreatedAt: now}}
	switch {
	case plan.Invoice.Overdue(now):
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("issued %s, the invoice is already more than 30 days past its due date (%s): it freezes the enterprise's settings at once; check --issued",
			issued.Format(time.RFC3339), plan.Invoice.DueAt.Format(time.RFC3339)))
	case plan.Invoice.PastDue(now):
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("issued %s, the invoice is already past its due date (%s); check --issued", issued.Format(time.RFC3339), plan.Invoice.DueAt.Format(time.RFC3339)))
	}
	return plan, nil
}

// RecordBillingInvoice stores an invoice of a contract, its history and
// audit entry, in one transaction.
func RecordBillingInvoice(ctx context.Context, store outbound.BillingStore, in BillingInvoiceInput, now time.Time) (BillingInvoicePlan, error) {
	var plan BillingInvoicePlan
	err := store.WithinBilling(ctx, func(ctx context.Context) error {
		var err error
		if plan, err = PlanBillingInvoice(ctx, store, in, now); err != nil {
			return err
		}
		if err = store.AddBillingInvoice(ctx, plan.Invoice); err != nil {
			return err
		}
		return invoiceHistory(ctx, store, plan.Invoice, domain.BillingContractInvoiceRecorded, "enterprise.contract.invoice_recorded", in.Actor, nil, now)
	})
	return plan, err
}

// PlanCloseBillingInvoice checks recording an invoice as paid at at, or
// (void) as owed no more, and answers the invoice as it stands.
func PlanCloseBillingInvoice(ctx context.Context, store outbound.BillingStore, id string, void bool, at time.Time, actor string, now time.Time) (domain.BillingInvoice, error) {
	invoice, err := store.GetBillingInvoice(ctx, id)
	switch {
	case err != nil:
		return domain.BillingInvoice{}, err
	case strings.TrimSpace(actor) == "":
		return domain.BillingInvoice{}, fmt.Errorf("%w: name the operator who records it", domain.ErrValidation)
	case invoice.PaidAt != nil:
		return domain.BillingInvoice{}, fmt.Errorf("%w: the invoice was paid %s", domain.ErrConflict, invoice.PaidAt.UTC().Format(time.RFC3339))
	case invoice.VoidedAt != nil:
		return domain.BillingInvoice{}, fmt.Errorf("%w: the invoice was voided %s", domain.ErrConflict, invoice.VoidedAt.UTC().Format(time.RFC3339))
	case !void && (at.After(now) || at.Before(invoice.IssuedAt)):
		return domain.BillingInvoice{}, fmt.Errorf("%w: an invoice is paid after it is issued (%s), and no later than now", domain.ErrValidation, invoice.IssuedAt.UTC().Format(time.RFC3339))
	}
	return invoice, nil
}

// PayBillingInvoice records that an invoice was paid at paidAt, with its
// history and audit entry; an enterprise whose settings it froze has them
// open again.
func PayBillingInvoice(ctx context.Context, store outbound.BillingStore, id string, paidAt time.Time, actor string, now time.Time) (domain.BillingInvoice, error) {
	return closeBillingInvoice(ctx, store, id, false, paidAt.UTC(), actor, now)
}

// VoidBillingInvoice records that an invoice is owed no more (sent in
// error, replaced, credited), with its history and audit entry: it no longer
// shows or freezes anything.
func VoidBillingInvoice(ctx context.Context, store outbound.BillingStore, id, actor string, now time.Time) (domain.BillingInvoice, error) {
	return closeBillingInvoice(ctx, store, id, true, now, actor, now)
}

func closeBillingInvoice(ctx context.Context, store outbound.BillingStore, id string, void bool, at time.Time, actor string, now time.Time) (domain.BillingInvoice, error) {
	var closed domain.BillingInvoice
	err := store.WithinBilling(ctx, func(ctx context.Context) error {
		before, err := PlanCloseBillingInvoice(ctx, store, id, void, at, actor, now)
		if err != nil {
			return err
		}
		action, audit := domain.BillingContractInvoicePaid, "enterprise.contract.invoice_paid"
		if void {
			action, audit = domain.BillingContractInvoiceVoided, "enterprise.contract.invoice_voided"
			closed, err = store.VoidBillingInvoice(ctx, id, at, actor)
		} else {
			closed, err = store.PayBillingInvoice(ctx, id, at, actor)
		}
		if err != nil {
			return err
		}
		return invoiceHistory(ctx, store, closed, action, audit, actor, &before, now)
	})
	return closed, err
}

// invoiceHistory records an invoice's change in its contract's history and
// the enterprise's audit log.
func invoiceHistory(ctx context.Context, store outbound.BillingStore, invoice domain.BillingInvoice, action, audit, actor string, before *domain.BillingInvoice, now time.Time) error {
	var was any
	if before != nil {
		was = before
	}
	if err := contractEvent(ctx, store, invoice.SubscriptionID, invoice.ID, action, actor, was, invoice, now); err != nil {
		return err
	}
	sub, err := store.GetBillingSubscription(ctx, domain.BillingProviderOperator, invoice.SubscriptionID)
	if err != nil {
		return err
	}
	return contractAudit(ctx, store, sub, actor, audit, invoice.ID, now)
}

func contractTerms(sub domain.BillingSubscription, contract domain.BillingContract) domain.BillingContractTerms {
	return domain.BillingContractTerms{Reference: contract.Reference, Bundles: sub.Quantity, TermStart: contract.TermStart, TermEnd: sub.CurrentPeriodEnd,
		StorageBytes: contract.StorageBytes, Status: string(sub.Status)}
}

// contractEvent adds a change to a contract's append-only history.
func contractEvent(ctx context.Context, store outbound.BillingStore, id, invoice, action, actor string, before, after any, now time.Time) error {
	event := domain.BillingContractEvent{ID: domain.NewID("cev_"), SubscriptionID: id, InvoiceID: invoice, Action: action, Actor: actor, CreatedAt: now}
	var err error
	if before != nil {
		if event.Before, err = json.Marshal(before); err != nil {
			return err
		}
	}
	if event.After, err = json.Marshal(after); err != nil {
		return err
	}
	return store.AppendBillingContractEvent(ctx, event)
}

type enterpriseAuditAppender interface {
	AppendEnterpriseAudit(context.Context, domain.EnterpriseAuditEvent) error
}

// contractAudit writes a contract's change to its enterprise's audit log:
// what the enterprise may do changed. The actor is the operator, by name.
func contractAudit(ctx context.Context, store outbound.BillingStore, sub domain.BillingSubscription, actor, action, target string, now time.Time) error {
	return appendEnterpriseAudit(ctx, store, sub, "operator:"+actor, action, target, now)
}

// appendEnterpriseAudit writes a contract's change to its enterprise's audit
// log, by actor as the log names it.
func appendEnterpriseAudit(ctx context.Context, store outbound.BillingStore, sub domain.BillingSubscription, actor, action, target string, now time.Time) error {
	if sub.Subject.Kind != domain.BillingSubjectEnterprise {
		return nil
	}
	audit, ok := store.(enterpriseAuditAppender)
	if !ok {
		return errors.New("billing: the enterprise audit log is unavailable")
	}
	return audit.AppendEnterpriseAudit(ctx, domain.EnterpriseAuditEvent{ID: domain.NewID("aud_"), EnterpriseID: sub.Subject.ID, ActorID: actor,
		Action: action, TargetID: target, CreatedAt: now})
}

// enterpriseContract answers the contract of an enterprise's grant, and
// false when it has none.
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
