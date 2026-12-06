package domain

import (
	"encoding/json"
	"regexp"
	"time"
)

// A custom contract is an Enterprise plan an enterprise pays for by invoice
// instead of at PayPal: a contract for at least five bundles (50 seats) and
// an annual term. The operator records it with cxt-admin billing-contract,
// sends each invoice by hand outside CXTHub, and records when it is paid.
// The plan itself is an operator grant (provider "operator", plan
// "contract", tier enterprise, interval annual) whose CurrentPeriodEnd is the
// end of the contract's term; BillingContract holds what a grant does not.
const (
	// BillingContractMinBundles is the smallest contract: five bundles of
	// ten seats. Fewer people buy Enterprise at PayPal.
	BillingContractMinBundles = 5
	// BillingContractMaxBundles is the largest contract, the most bundles a
	// subscription holds (PayPal sells at most 100).
	BillingContractMaxBundles = 1000
	// BillingContractLongestTerm bounds how far ahead a contract's term may
	// end when it is recorded or renewed.
	BillingContractLongestTerm = 3 * 366 * 24 * time.Hour
	// BillingContractLateStart is how long before it is recorded a
	// contract's term may have begun: a contract signed a few weeks before.
	BillingContractLateStart = 31 * 24 * time.Hour
	// BillingInvoiceEarliest is how long before its contract's term began an
	// invoice may have been issued: a contract invoiced in advance, not a
	// date typed in the wrong year.
	BillingInvoiceEarliest = 366 * 24 * time.Hour
	// BillingInvoiceNetTerms is when an invoice is due after it is issued
	// (net 30).
	BillingInvoiceNetTerms = 30 * 24 * time.Hour
	// BillingInvoiceOverdueGrace is how long past its due date an unpaid
	// invoice leaves the enterprise's settings open. After it they freeze,
	// as for a lapsed plan: sign-ins and data are untouched.
	BillingInvoiceOverdueGrace = 30 * 24 * time.Hour
	// BillingPlanContract is the plan ID of a contract's grant.
	BillingPlanContract = "contract"
	// BillingMaxAgreedStorage bounds the storage a contract may agree on.
	BillingMaxAgreedStorage = 1 << 20 * GiB
)

// BillingContractShortestEnd is the earliest end of a contract's first term
// that began at start: an annual term lasts at least twelve months.
func BillingContractShortestEnd(start time.Time) time.Time { return start.AddDate(1, 0, 0) }

// BillingContract is the contract of one operator grant.
type BillingContract struct {
	SubscriptionID string `json:"subscription_id"`
	// Reference is the contract or purchase order number the invoices quote.
	Reference string `json:"reference"`
	// StorageBytes is the storage agreed for the enterprise, 0 when none
	// was. Enterprise has no storage limit: the agreed storage only moves
	// the operator's alert, which otherwise fires past
	// EnterpriseAlertBytesPerBundle for each bundle.
	StorageBytes int64 `json:"storage_bytes,omitempty"`
	// TermStart is when the contract's first term began.
	TermStart time.Time `json:"term_start"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// Invoices are the contract's invoices, latest issued first.
	Invoices []BillingInvoice `json:"invoices"`
}

// BillingInvoice is one invoice the operator sent for a contract. Partial
// payments are not recorded: an invoice is unpaid until it is paid in full,
// or voided.
type BillingInvoice struct {
	ID             string `json:"id"`
	SubscriptionID string `json:"subscription_id"`
	// ContractReference is the reference of the invoice's contract.
	ContractReference string `json:"contract_reference,omitempty"`
	// Reference is the invoice's number, as sent.
	Reference   string     `json:"reference"`
	AmountCents int64      `json:"amount_cents"`
	IssuedAt    time.Time  `json:"issued_at"`
	DueAt       time.Time  `json:"due_at"`
	PaidAt      *time.Time `json:"paid_at"`
	// PaidRecordedBy is the operator who recorded the payment.
	PaidRecordedBy string `json:"paid_recorded_by,omitempty"`
	// VoidedAt is when the operator voided the invoice: it is owed no
	// more, and freezes nothing.
	VoidedAt   *time.Time `json:"voided_at,omitempty"`
	VoidedBy   string     `json:"voided_by,omitempty"`
	RecordedBy string     `json:"recorded_by"`
	CreatedAt  time.Time  `json:"created_at"`
}

// Open says whether the invoice is still owed: neither paid nor voided.
func (i BillingInvoice) Open() bool { return i.PaidAt == nil && i.VoidedAt == nil }

// PastDue says whether the invoice is owed past its due date.
func (i BillingInvoice) PastDue(now time.Time) bool {
	return i.Open() && !now.Before(i.DueAt)
}

// Overdue says whether the invoice is owed past its due date and the grace
// after it, which freezes the enterprise's settings.
func (i BillingInvoice) Overdue(now time.Time) bool {
	return i.Open() && !now.Before(i.DueAt.Add(BillingInvoiceOverdueGrace))
}

// BillingInvoicesOverdue says whether one of an enterprise's invoices, of
// any of its contracts, freezes its settings.
func BillingInvoicesOverdue(invoices []BillingInvoice, now time.Time) bool {
	for _, i := range invoices {
		if i.Overdue(now) {
			return true
		}
	}
	return false
}

// Billing contract event actions.
const (
	BillingContractRecorded        = "recorded"
	BillingContractRenewed         = "renewed"
	BillingContractEnded           = "ended"
	BillingContractInvoiceRecorded = "invoice_recorded"
	BillingContractInvoicePaid     = "invoice_paid"
	BillingContractInvoiceVoided   = "invoice_voided"
)

// BillingContractEvent is one change of a contract, as its append-only
// history keeps it: who made it, and the contract or invoice before and
// after.
type BillingContractEvent struct {
	ID             string          `json:"id"`
	SubscriptionID string          `json:"subscription_id"`
	InvoiceID      string          `json:"invoice_id,omitempty"`
	Action         string          `json:"action"`
	Actor          string          `json:"actor"`
	Before         json.RawMessage `json:"before,omitempty"`
	After          json.RawMessage `json:"after"`
	CreatedAt      time.Time       `json:"created_at"`
}

// BillingContractTerms is what a contract's events record of its grant and
// contract.
type BillingContractTerms struct {
	Reference    string     `json:"reference"`
	Bundles      int        `json:"bundles"`
	TermStart    time.Time  `json:"term_start"`
	TermEnd      *time.Time `json:"term_end"`
	StorageBytes int64      `json:"storage_bytes,omitempty"`
	Status       string     `json:"status"`
}

// BillingContractView is a contract as the billing page shows it to the
// enterprise's owners.
type BillingContractView struct {
	Reference    string    `json:"reference"`
	StorageBytes int64     `json:"storage_bytes,omitempty"`
	TermStart    time.Time `json:"term_start"`
}

// BillingInvoiceSummary is an owed invoice on the billing page, of any of
// the enterprise's contracts.
type BillingInvoiceSummary struct {
	Contract    string    `json:"contract"`
	Reference   string    `json:"reference"`
	AmountCents int64     `json:"amount_cents"`
	IssuedAt    time.Time `json:"issued_at"`
	DueAt       time.Time `json:"due_at"`
	// PastDue: owed past its due date; Overdue: past the grace after it
	// too, so the enterprise's settings are frozen.
	PastDue bool `json:"past_due"`
	Overdue bool `json:"overdue"`
}

// BillingOpenInvoices answers the owed invoices of an enterprise's contracts
// as the billing page shows them, oldest due first.
func BillingOpenInvoices(invoices []BillingInvoice, now time.Time) []BillingInvoiceSummary {
	out := []BillingInvoiceSummary{}
	for _, i := range invoices {
		if !i.Open() {
			continue
		}
		out = append(out, BillingInvoiceSummary{Contract: i.ContractReference, Reference: i.Reference, AmountCents: i.AmountCents, IssuedAt: i.IssuedAt, DueAt: i.DueAt,
			PastDue: i.PastDue(now), Overdue: i.Overdue(now)})
	}
	return out
}

var billingReference = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,63}$`)

// ValidBillingReference says whether a contract's or an invoice's number may
// be recorded: 1 to 64 letters, digits, '.', '_', '/' and '-', starting
// with a letter or a digit.
func ValidBillingReference(reference string) bool {
	return billingReference.MatchString(reference)
}

func ValidateBillingInvoiceID(id string) error { return validatePrefixedHexID(id, "inv_", 32) }
