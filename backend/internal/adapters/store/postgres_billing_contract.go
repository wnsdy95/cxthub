//go:build postgres

package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// The contracts of operator grants, their invoices and their history
// (migration 0192). The operator writes them with the migration principal's
// credential; the server only reads contracts and invoices. Rows are never
// deleted: they are the record of what was agreed and paid.

func (s *PostgresStore) SaveBillingContract(ctx context.Context, c domain.BillingContract) error {
	if !domain.ValidBillingReference(c.Reference) || c.StorageBytes < 0 || c.StorageBytes > domain.BillingMaxAgreedStorage || strings.TrimSpace(c.CreatedBy) == "" ||
		c.TermStart.IsZero() || c.CreatedAt.IsZero() || c.UpdatedAt.IsZero() {
		return domain.ErrValidation
	}
	var storage any
	if c.StorageBytes > 0 {
		storage = c.StorageBytes
	}
	tag, err := s.db(ctx).Exec(ctx, `INSERT INTO billing_contracts (subscription_id, reference, storage_bytes, term_start, created_by, created_at, updated_at)
		SELECT $1, $2, $3, $4, $5, $6, $7 FROM billing_subscriptions
		WHERE subscription_id=$1 AND provider='operator' AND tier='enterprise' AND billing_interval='annual'
		ON CONFLICT (subscription_id) DO UPDATE SET reference=excluded.reference, storage_bytes=excluded.storage_bytes, updated_at=excluded.updated_at`,
		c.SubscriptionID, c.Reference, storage, c.TermStart, c.CreatedBy, c.CreatedAt, c.UpdatedAt)
	if err != nil {
		return mapPGConstraint(err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("%w: a contract belongs to an annual Enterprise grant of the operator", domain.ErrValidation)
	}
	return nil
}

const billingInvoiceColumns = `i.id, i.subscription_id, c.reference, i.reference, i.amount_cents, i.issued_at, i.due_at, i.paid_at, coalesce(i.paid_recorded_by, ''),
	i.voided_at, coalesce(i.voided_by, ''), i.recorded_by, i.created_at`

const billingInvoiceFrom = ` FROM billing_contract_invoices i JOIN billing_contracts c ON c.subscription_id = i.subscription_id`

func scanBillingInvoice(row pgx.Row) (domain.BillingInvoice, error) {
	var i domain.BillingInvoice
	err := row.Scan(&i.ID, &i.SubscriptionID, &i.ContractReference, &i.Reference, &i.AmountCents, &i.IssuedAt, &i.DueAt, &i.PaidAt, &i.PaidRecordedBy,
		&i.VoidedAt, &i.VoidedBy, &i.RecordedBy, &i.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return i, domain.ErrNotFound
	}
	return i, err
}

func (s *PostgresStore) queryBillingInvoices(ctx context.Context, sql string, args ...any) ([]domain.BillingInvoice, error) {
	rows, err := s.db(ctx).Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.BillingInvoice{}
	for rows.Next() {
		i, err := scanBillingInvoice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (s *PostgresStore) GetBillingContract(ctx context.Context, subscriptionID string) (domain.BillingContract, error) {
	var c domain.BillingContract
	var storage *int64
	err := s.db(ctx).QueryRow(ctx, `SELECT subscription_id, reference, storage_bytes, term_start, created_by, created_at, updated_at FROM billing_contracts WHERE subscription_id=$1`, subscriptionID).
		Scan(&c.SubscriptionID, &c.Reference, &storage, &c.TermStart, &c.CreatedBy, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, domain.ErrNotFound
	}
	if err != nil {
		return c, err
	}
	if storage != nil {
		c.StorageBytes = *storage
	}
	c.Invoices, err = s.queryBillingInvoices(ctx, `SELECT `+billingInvoiceColumns+billingInvoiceFrom+` WHERE i.subscription_id=$1 ORDER BY i.issued_at DESC, i.id DESC`, subscriptionID)
	return c, err
}

func (s *PostgresStore) ListBillingSubjectInvoices(ctx context.Context, subject domain.BillingSubject) ([]domain.BillingInvoice, error) {
	if !subject.Valid() {
		return nil, domain.ErrValidation
	}
	return s.queryBillingInvoices(ctx, `SELECT `+billingInvoiceColumns+billingInvoiceFrom+` JOIN billing_subscriptions b ON b.subscription_id = i.subscription_id
		WHERE b.subject_kind=$1 AND b.subject_id=$2 ORDER BY i.due_at, i.id`, subject.Kind, subject.ID)
}

func (s *PostgresStore) AddBillingInvoice(ctx context.Context, i domain.BillingInvoice) error {
	if domain.ValidateBillingInvoiceID(i.ID) != nil || !domain.ValidBillingReference(i.Reference) || i.AmountCents <= 0 || !i.DueAt.After(i.IssuedAt) ||
		!i.Open() || strings.TrimSpace(i.RecordedBy) == "" || i.CreatedAt.IsZero() {
		return domain.ErrValidation
	}
	_, err := s.db(ctx).Exec(ctx, `INSERT INTO billing_contract_invoices (id, subscription_id, reference, amount_cents, issued_at, due_at, recorded_by, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, i.ID, i.SubscriptionID, i.Reference, i.AmountCents, i.IssuedAt, i.DueAt, i.RecordedBy, i.CreatedAt)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23503" {
		return fmt.Errorf("%w: no contract %s", domain.ErrNotFound, i.SubscriptionID)
	}
	return mapPGConstraint(err)
}

func (s *PostgresStore) GetBillingInvoice(ctx context.Context, id string) (domain.BillingInvoice, error) {
	return scanBillingInvoice(s.db(ctx).QueryRow(ctx, `SELECT `+billingInvoiceColumns+billingInvoiceFrom+` WHERE i.id=$1`, id))
}

// closeBillingInvoice records that an open invoice was paid or voided.
func (s *PostgresStore) closeBillingInvoice(ctx context.Context, set, id string, at time.Time, actor string) (domain.BillingInvoice, error) {
	if strings.TrimSpace(actor) == "" || at.IsZero() {
		return domain.BillingInvoice{}, domain.ErrValidation
	}
	tag, err := s.db(ctx).Exec(ctx, `UPDATE billing_contract_invoices SET `+set+` WHERE id=$1 AND paid_at IS NULL AND voided_at IS NULL`, id, at, actor)
	if err != nil {
		return domain.BillingInvoice{}, mapPGConstraint(err)
	}
	if tag.RowsAffected() != 1 {
		if _, err := s.GetBillingInvoice(ctx, id); err != nil {
			return domain.BillingInvoice{}, err
		}
		return domain.BillingInvoice{}, fmt.Errorf("%w: the invoice is already paid or voided", domain.ErrConflict)
	}
	return s.GetBillingInvoice(ctx, id)
}

func (s *PostgresStore) PayBillingInvoice(ctx context.Context, id string, paidAt time.Time, actor string) (domain.BillingInvoice, error) {
	return s.closeBillingInvoice(ctx, `paid_at=$2, paid_recorded_by=$3`, id, paidAt, actor)
}

func (s *PostgresStore) VoidBillingInvoice(ctx context.Context, id string, at time.Time, actor string) (domain.BillingInvoice, error) {
	return s.closeBillingInvoice(ctx, `voided_at=$2, voided_by=$3`, id, at, actor)
}

func (s *PostgresStore) AppendBillingContractEvent(ctx context.Context, e domain.BillingContractEvent) error {
	if !strings.HasPrefix(e.ID, "cev_") || strings.TrimSpace(e.Actor) == "" || len(e.After) == 0 || e.CreatedAt.IsZero() {
		return domain.ErrValidation
	}
	var invoice, before any
	if e.InvoiceID != "" {
		invoice = e.InvoiceID
	}
	if len(e.Before) > 0 {
		before = string(e.Before)
	}
	_, err := s.db(ctx).Exec(ctx, `INSERT INTO billing_contract_events (id, subscription_id, invoice_id, action, actor, before, after, created_at)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7::jsonb, $8)`, e.ID, e.SubscriptionID, invoice, e.Action, e.Actor, before, string(e.After), e.CreatedAt)
	return mapPGConstraint(err)
}

func (s *PostgresStore) ListBillingContractEvents(ctx context.Context, subscriptionID string) ([]domain.BillingContractEvent, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT id, subscription_id, coalesce(invoice_id, ''), action, actor, coalesce(before::text, ''), after::text, created_at
		FROM billing_contract_events WHERE subscription_id=$1 ORDER BY seq`, subscriptionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.BillingContractEvent{}
	for rows.Next() {
		var e domain.BillingContractEvent
		var before, after string
		if err := rows.Scan(&e.ID, &e.SubscriptionID, &e.InvoiceID, &e.Action, &e.Actor, &before, &after, &e.CreatedAt); err != nil {
			return nil, err
		}
		if before != "" {
			e.Before = []byte(before)
		}
		e.After = []byte(after)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *PostgresStore) StaleOperatorGrants(ctx context.Context, now time.Time) ([]domain.BillingSubscription, error) {
	return s.queryBillingSubscriptions(ctx, `SELECT `+billingSubscriptionColumns+` FROM billing_subscriptions
		WHERE provider='operator' AND status='ACTIVE' AND current_period_end IS NOT NULL AND current_period_end <= $1 ORDER BY subscription_id`, now)
}

func (s *PostgresStore) BillingInvoicesPastDue(ctx context.Context, now time.Time) ([]outbound.BillingInvoiceAlert, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT `+billingInvoiceColumns+`, b.subject_kind, b.subject_id, coalesce(e.slug, '')`+billingInvoiceFrom+`
		JOIN billing_subscriptions b ON b.subscription_id = i.subscription_id
		LEFT JOIN enterprises e ON b.subject_kind = 'enterprise' AND e.id = b.subject_id
		WHERE i.paid_at IS NULL AND i.voided_at IS NULL AND i.due_at <= $1 ORDER BY i.due_at, i.id`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []outbound.BillingInvoiceAlert
	for rows.Next() {
		var a outbound.BillingInvoiceAlert
		i := &a.Invoice
		if err := rows.Scan(&i.ID, &i.SubscriptionID, &i.ContractReference, &i.Reference, &i.AmountCents, &i.IssuedAt, &i.DueAt, &i.PaidAt, &i.PaidRecordedBy,
			&i.VoidedAt, &i.VoidedBy, &i.RecordedBy, &i.CreatedAt, &a.Subject.Kind, &a.Subject.ID, &a.Slug); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *PostgresStore) ClaimBillingInvoiceAlert(ctx context.Context, invoiceID string, now time.Time) (bool, error) {
	if domain.ValidateBillingInvoiceID(invoiceID) != nil {
		return false, domain.ErrValidation
	}
	var claimed bool
	err := s.db(ctx).QueryRow(ctx, `INSERT INTO billing_state(key,value) VALUES('alerted:invoice:'||$1,$2)
		ON CONFLICT (key) DO UPDATE SET value=excluded.value WHERE billing_state.value<=excluded.value-interval '24 hours'
		RETURNING true`, invoiceID, now).Scan(&claimed)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return claimed, err
}
