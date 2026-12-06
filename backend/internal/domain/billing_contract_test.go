package domain

import (
	"testing"
	"time"
)

// An invoice is past due from its due date on, and freezes the settings from
// exactly 30 days after it on; a paid or voided one does neither.
func TestBillingInvoiceDueBoundaries(t *testing.T) {
	issued := time.Date(2027, 1, 15, 9, 0, 0, 0, time.UTC)
	i := BillingInvoice{IssuedAt: issued, DueAt: issued.Add(BillingInvoiceNetTerms)}
	frozen := i.DueAt.Add(BillingInvoiceOverdueGrace)
	for _, c := range []struct {
		at               time.Time
		pastDue, overdue bool
	}{
		{i.DueAt.Add(-time.Nanosecond), false, false},
		{i.DueAt, true, false},
		{frozen.Add(-time.Nanosecond), true, false},
		{frozen, true, true},
	} {
		if i.PastDue(c.at) != c.pastDue || i.Overdue(c.at) != c.overdue {
			t.Fatalf("at %s: past due %v overdue %v", c.at, i.PastDue(c.at), i.Overdue(c.at))
		}
	}
	paid, voided := i, i
	paid.PaidAt, voided.VoidedAt = &issued, &issued
	for _, closed := range []BillingInvoice{paid, voided} {
		if closed.Open() || closed.PastDue(frozen) || closed.Overdue(frozen) || BillingInvoicesOverdue([]BillingInvoice{closed}, frozen) {
			t.Fatalf("a closed invoice is owed %+v", closed)
		}
	}
	if !BillingInvoicesOverdue([]BillingInvoice{paid, i}, frozen) || len(BillingOpenInvoices([]BillingInvoice{paid, voided, i}, frozen)) != 1 {
		t.Fatal("an open invoice among closed ones")
	}
	if end := BillingContractShortestEnd(time.Date(2027, 2, 28, 0, 0, 0, 0, time.UTC)); !end.Equal(time.Date(2028, 2, 28, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("twelve months after 2027-02-28: %s", end)
	}
}
