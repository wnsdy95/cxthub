package domain

import (
	"regexp"
	"time"
)

// A custom contract is an Enterprise plan an enterprise pays for by invoice
// instead of at PayPal. The operator records it with cxt-admin
// billing-contract, sends each invoice by hand outside CXTHub, and records
// when it is paid. The plan itself is an operator grant (provider
// "operator", tier enterprise, interval annual) whose CurrentPeriodEnd is the
// end of the contract's term; BillingContract holds what a grant does not.
const (
	// BillingContractMinBundles is the smallest contract: five bundles of
	// ten people. Fewer people buy Enterprise at PayPal.
	BillingContractMinBundles = 5
	// BillingContractLongestTerm bounds how far ahead a contract's term may
	// end when it is recorded or renewed.
	BillingContractLongestTerm = 3 * 366 * 24 * time.Hour
	// BillingInvoiceNetTerms is when an invoice is due after it is issued
	// (net 30).
	BillingInvoiceNetTerms = 30 * 24 * time.Hour
	// BillingInvoiceOverdueGrace is how long past its due date an unpaid
	// invoice leaves the enterprise's settings open. After it they freeze,
	// as for a lapsed plan: sign-ins and data are untouched.
	BillingInvoiceOverdueGrace = 30 * 24 * time.Hour
	// BillingPlanContract is the plan ID of a contract's grant.
	BillingPlanContract = "contract"
)

// BillingContract is the contract of one operator grant.
type BillingContract struct {
	SubscriptionID string `json:"subscription_id"`
	// Reference is the contract or purchase order number the invoices quote.
	Reference string `json:"reference"`
	// StorageBytes is the storage agreed for the enterprise, 0 when none
	// was. Enterprise has no storage limit: the agreed storage only moves
	// the operator's alert, which otherwise fires past
	// EnterpriseAlertBytesPerBundle for each bundle.
	StorageBytes int64     `json:"storage_bytes,omitempty"`
	CreatedBy    string    `json:"created_by"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	// Invoices are the contract's invoices, latest issued first.
	Invoices []BillingInvoice `json:"invoices"`
}

// BillingInvoice is one invoice the operator sent for a contract.
type BillingInvoice struct {
	ID             string `json:"id"`
	SubscriptionID string `json:"subscription_id"`
	// Reference is the invoice's number, as sent.
	Reference   string     `json:"reference"`
	AmountCents int64      `json:"amount_cents"`
	IssuedAt    time.Time  `json:"issued_at"`
	DueAt       time.Time  `json:"due_at"`
	PaidAt      *time.Time `json:"paid_at"`
	RecordedBy  string     `json:"recorded_by"`
	// PaidRecordedBy is the operator who recorded the payment.
	PaidRecordedBy string    `json:"paid_recorded_by,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// Overdue says whether the invoice is unpaid past its due date and the
// grace after it, which freezes the enterprise's settings.
func (i BillingInvoice) Overdue(now time.Time) bool {
	return i.PaidAt == nil && !now.Before(i.DueAt.Add(BillingInvoiceOverdueGrace))
}

// PastDue says whether the invoice is unpaid past its due date.
func (i BillingInvoice) PastDue(now time.Time) bool {
	return i.PaidAt == nil && !now.Before(i.DueAt)
}

// Overdue says whether one of the contract's invoices freezes the
// enterprise's settings.
func (c BillingContract) Overdue(now time.Time) bool {
	for _, i := range c.Invoices {
		if i.Overdue(now) {
			return true
		}
	}
	return false
}

// BillingContractView is a contract as the billing page shows it to the
// enterprise's owners: its reference, its agreed storage and its unpaid
// invoices.
type BillingContractView struct {
	Reference    string                  `json:"reference"`
	StorageBytes int64                   `json:"storage_bytes,omitempty"`
	Unpaid       []BillingInvoiceSummary `json:"unpaid"`
}

// BillingInvoiceSummary is an unpaid invoice on the billing page.
type BillingInvoiceSummary struct {
	Reference   string    `json:"reference"`
	AmountCents int64     `json:"amount_cents"`
	IssuedAt    time.Time `json:"issued_at"`
	DueAt       time.Time `json:"due_at"`
	// PastDue: unpaid past its due date; Overdue: past the grace after it
	// too, so the enterprise's settings are frozen.
	PastDue bool `json:"past_due"`
	Overdue bool `json:"overdue"`
}

// View answers what the billing page shows of the contract at now.
func (c BillingContract) View(now time.Time) BillingContractView {
	out := BillingContractView{Reference: c.Reference, StorageBytes: c.StorageBytes, Unpaid: []BillingInvoiceSummary{}}
	for _, i := range c.Invoices {
		if i.PaidAt != nil {
			continue
		}
		out.Unpaid = append(out.Unpaid, BillingInvoiceSummary{Reference: i.Reference, AmountCents: i.AmountCents, IssuedAt: i.IssuedAt, DueAt: i.DueAt, PastDue: i.PastDue(now), Overdue: i.Overdue(now)})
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
