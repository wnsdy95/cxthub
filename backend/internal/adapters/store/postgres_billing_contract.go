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
)

// The contracts of operator grants and their invoices (migration 0189). Rows
// are never deleted: they are the record of what was agreed and paid.

func (s *PostgresStore) SaveBillingContract(ctx context.Context, c domain.BillingContract) error {
	if !domain.ValidBillingReference(c.Reference) || c.StorageBytes < 0 || strings.TrimSpace(c.CreatedBy) == "" || c.CreatedAt.IsZero() || c.UpdatedAt.IsZero() {
		return domain.ErrValidation
	}
	var storage any
	if c.StorageBytes > 0 {
		storage = c.StorageBytes
	}
	tag, err := s.db(ctx).Exec(ctx, `INSERT INTO billing_contracts (subscription_id, reference, storage_bytes, created_by, created_at, updated_at)
		SELECT $1, $2, $3, $4, $5, $6 FROM billing_subscriptions
		WHERE subscription_id=$1 AND provider='operator' AND tier='enterprise' AND billing_interval='annual'
		ON CONFLICT (subscription_id) DO UPDATE SET reference=excluded.reference, storage_bytes=excluded.storage_bytes, updated_at=excluded.updated_at`,
		c.SubscriptionID, c.Reference, storage, c.CreatedBy, c.CreatedAt, c.UpdatedAt)
	if err != nil {
		return mapPGConstraint(err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("%w: a contract belongs to an annual Enterprise grant of the operator", domain.ErrValidation)
	}
	return nil
}

const billingInvoiceColumns = `id, subscription_id, reference, amount_cents, issued_at, due_at, paid_at, recorded_by, coalesce(paid_recorded_by, ''), created_at`

func scanBillingInvoice(row pgx.Row) (domain.BillingInvoice, error) {
	var i domain.BillingInvoice
	err := row.Scan(&i.ID, &i.SubscriptionID, &i.Reference, &i.AmountCents, &i.IssuedAt, &i.DueAt, &i.PaidAt, &i.RecordedBy, &i.PaidRecordedBy, &i.CreatedAt)
	return i, err
}

func (s *PostgresStore) GetBillingContract(ctx context.Context, subscriptionID string) (domain.BillingContract, error) {
	var c domain.BillingContract
	var storage *int64
	err := s.db(ctx).QueryRow(ctx, `SELECT subscription_id, reference, storage_bytes, created_by, created_at, updated_at FROM billing_contracts WHERE subscription_id=$1`, subscriptionID).
		Scan(&c.SubscriptionID, &c.Reference, &storage, &c.CreatedBy, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, domain.ErrNotFound
	}
	if err != nil {
		return c, err
	}
	if storage != nil {
		c.StorageBytes = *storage
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT `+billingInvoiceColumns+` FROM billing_contract_invoices WHERE subscription_id=$1 ORDER BY issued_at DESC, id DESC`, subscriptionID)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	c.Invoices = []domain.BillingInvoice{}
	for rows.Next() {
		i, err := scanBillingInvoice(rows)
		if err != nil {
			return c, err
		}
		c.Invoices = append(c.Invoices, i)
	}
	return c, rows.Err()
}

func (s *PostgresStore) AddBillingInvoice(ctx context.Context, i domain.BillingInvoice) error {
	if domain.ValidateBillingInvoiceID(i.ID) != nil || !domain.ValidBillingReference(i.Reference) || i.AmountCents <= 0 || !i.DueAt.After(i.IssuedAt) ||
		i.PaidAt != nil || strings.TrimSpace(i.RecordedBy) == "" || i.CreatedAt.IsZero() {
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
	i, err := scanBillingInvoice(s.db(ctx).QueryRow(ctx, `SELECT `+billingInvoiceColumns+` FROM billing_contract_invoices WHERE id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return i, domain.ErrNotFound
	}
	return i, err
}

func (s *PostgresStore) PayBillingInvoice(ctx context.Context, id string, paidAt time.Time, actor string) (domain.BillingInvoice, error) {
	if strings.TrimSpace(actor) == "" || paidAt.IsZero() {
		return domain.BillingInvoice{}, domain.ErrValidation
	}
	i, err := scanBillingInvoice(s.db(ctx).QueryRow(ctx, `UPDATE billing_contract_invoices SET paid_at=$2, paid_recorded_by=$3 WHERE id=$1 AND paid_at IS NULL RETURNING `+billingInvoiceColumns, id, paidAt, actor))
	if errors.Is(err, pgx.ErrNoRows) {
		if _, err := s.GetBillingInvoice(ctx, id); err != nil {
			return domain.BillingInvoice{}, err
		}
		return domain.BillingInvoice{}, fmt.Errorf("%w: the invoice is already paid", domain.ErrConflict)
	}
	return i, mapPGConstraint(err)
}
