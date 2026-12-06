//go:build postgres

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"strings"
	"time"
)

// storageWriteError answers the storage quota's refusal (CXT01) when an
// upload commits as domain.ErrStorageLimit, saying which limit and how to
// get under it.
func storageWriteError(err error) error {
	var state interface {
		SQLState() string
		Error() string
	}
	if errors.As(err, &state) && state.SQLState() == "CXT01" {
		if strings.Contains(state.Error(), "repository storage limit") {
			return fmt.Errorf("%w: this upload would take the repository past what its plan includes (Free's 1 GiB, or Basic's 10 GiB); upload less, remove sessions, notes or documents it no longer needs, or put the repository on Basic or its space on Pro (Settings > Billing)", domain.ErrStorageLimit)
		}
		return fmt.Errorf("%w: this upload would take the space past what its plan includes; upload less, remove what it no longer needs, or have its plan include more, such as more Pro seats (Settings > Billing)", domain.ErrStorageLimit)
	}
	return err
}

// ReconcileStorageUsage reconciles a space's account, then each of its
// repositories' accounts, each in its own transaction, so that no lock is
// held for longer than one account takes.
func (s *PostgresStore) ReconcileStorageUsage(ctx context.Context, ns string) error {
	if domain.ValidateNamespaceID(ns) != nil {
		return domain.ErrValidation
	}
	if _, err := s.db(ctx).Exec(ctx, `SELECT cxt_storage_reconcile($1)`, ns); err != nil {
		return err
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT id FROM repositories WHERE owner_namespace_id=$1 ORDER BY id`, ns)
	if err != nil {
		return err
	}
	repositories, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, repository := range repositories {
		if _, err := s.db(ctx).Exec(ctx, `SELECT cxt_storage_repository_reconcile($1)`, repository); err != nil {
			return err
		}
	}
	return nil
}

// MeasureNextStorage measures one space or repository that migration 0179
// left unmeasured, in one short transaction, spaces first, and among each
// the one due longest. It reports what it measured ("space" or
// "repository"), or "" when none is due now. One that fails waits before it
// is tried again (measure_after, doubling from a minute up to six hours) and
// the others go on; the error is a *domain.StorageMeasureError with its
// failures so far. A subject the server's uploads keep locked is not passed
// over for good: when every due subject is locked, the oldest is waited for,
// at most two seconds.
func (s *PostgresStore) MeasureNextStorage(ctx context.Context) (string, error) {
	for _, step := range []struct{ kind, table, key, measure string }{
		{"space", "storage_accounts", "namespace_id", `SELECT cxt_storage_reconcile($1)`},
		{"repository", "storage_repository_accounts", "repository_id", `SELECT cxt_storage_repository_reconcile($1)`},
	} {
		due := `SELECT ` + step.key + ` FROM ` + step.table + ` WHERE NOT measured AND (measure_after IS NULL OR measure_after<=clock_timestamp())
			ORDER BY measure_after NULLS FIRST, ` + step.key + ` LIMIT 1`
		id, measured, err := s.measureOne(ctx, due+` FOR UPDATE SKIP LOCKED`, step.measure, false)
		if err == nil && id == "" {
			id, measured, err = s.measureOne(ctx, due+` FOR UPDATE`, step.measure, true)
		}
		if err != nil && id != "" {
			return step.kind, s.measureFailed(ctx, step.kind, step.table, step.key, id, err)
		}
		if err != nil || measured {
			return step.kind, err
		}
	}
	return "", nil
}

// measureOne picks one subject and measures it in one transaction. A
// blocking pick waits at most two seconds for the subject's lock; a subject
// it could not lock counts as none due.
func (s *PostgresStore) measureOne(ctx context.Context, pick, measure string, blocking bool) (string, bool, error) {
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return "", false, err
	}
	defer tx.Rollback(ctx)
	if blocking {
		if _, err = tx.Exec(ctx, `SET LOCAL lock_timeout = '2s'`); err != nil {
			return "", false, err
		}
	}
	var id string
	err = tx.QueryRow(ctx, pick).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	var state interface{ SQLState() string }
	if blocking && errors.As(err, &state) && state.SQLState() == "55P03" {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if _, err = tx.Exec(ctx, measure, id); err != nil {
		return id, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return id, false, err
	}
	return id, true, nil
}

// measureFailed records a failed first measurement, in a transaction of its
// own, and answers the error with the subject's failures so far.
func (s *PostgresStore) measureFailed(ctx context.Context, kind, table, key, id string, cause error) error {
	// The measurement's own context may have run out (that may be why it
	// failed): the backoff is recorded all the same, briefly.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	var failures int
	err := s.db(ctx).QueryRow(ctx, `UPDATE `+table+` SET measure_failures=measure_failures+1,
		measure_after=clock_timestamp()+least(interval '1 minute'*power(2,least(measure_failures,9)), interval '6 hours')
		WHERE `+key+`=$1 RETURNING measure_failures`, id).Scan(&failures)
	if err != nil {
		return errors.Join(cause, err)
	}
	return &domain.StorageMeasureError{Kind: kind, ID: id, Failures: failures, Err: cause}
}

// UnmeasuredStorage counts the spaces and repositories not yet measured.
func (s *PostgresStore) UnmeasuredStorage(ctx context.Context) (int64, error) {
	var n int64
	err := s.db(ctx).QueryRow(ctx, `SELECT (SELECT count(*) FROM storage_accounts WHERE NOT measured)+(SELECT count(*) FROM storage_repository_accounts WHERE NOT measured)`).Scan(&n)
	return n, err
}
func (s *PostgresStore) ReadStorageUsage(ctx context.Context, ns string, start, end time.Time) (domain.StorageUsage, error) {
	u := domain.StorageUsage{NamespaceID: ns, PeriodStart: start, PeriodEnd: end, Entries: []domain.StorageUsageEntry{}, OverageByteHours: "0"}
	if domain.ValidateNamespaceID(ns) != nil || !end.After(start) || end.Sub(start) > 32*24*time.Hour {
		return u, domain.ErrValidation
	}
	tx, err := s.db(ctx).BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return u, err
	}
	defer tx.Rollback(ctx)
	err = tx.QueryRow(ctx, `SELECT coalesce(plan,''),included_bytes,payg,max_bytes,grace_bytes,grace_until,current_bytes,policy_revision,NOT measured FROM storage_accounts WHERE namespace_id=$1`, ns).Scan(&u.Policy.Plan, &u.Policy.IncludedBytes, &u.Policy.PayAsYouGo, &u.Policy.MaxBytes, &u.Policy.GraceBytes, &u.Policy.GraceUntil, &u.CurrentBytes, &u.PolicyRevision, &u.Unmeasured)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	if err != nil {
		return u, err
	}
	if err = tx.QueryRow(ctx, `SELECT min(occurred_at) FROM storage_usage_ledger WHERE namespace_id=$1`, ns).Scan(&u.MeteredSince); err != nil {
		return u, err
	}
	// Last point before the interval supplies its opening balance. Intermediate
	// changes within one transaction share a timestamp and contribute zero hours.
	err = tx.QueryRow(ctx, `WITH points AS ((SELECT * FROM storage_usage_ledger WHERE namespace_id=$1 AND occurred_at<$2 ORDER BY occurred_at DESC,seq DESC LIMIT 1) UNION ALL SELECT * FROM storage_usage_ledger WHERE namespace_id=$1 AND occurred_at>=$2 AND occurred_at<$3), spans AS (SELECT *,lead(occurred_at,1,$3) OVER(ORDER BY occurred_at,seq) AS until FROM points) SELECT coalesce(sum(CASE WHEN payg THEN greatest(bytes_after-included_bytes,0)::numeric * greatest(extract(epoch FROM (least(until,$3)-greatest(occurred_at,$2))),0)/3600 ELSE 0 END),0)::text FROM spans`, ns, start, end).Scan(&u.OverageByteHours)
	if err != nil {
		return u, err
	}
	rows, err := tx.Query(ctx, `SELECT seq,delta_bytes,bytes_after,reason,occurred_at FROM storage_usage_ledger WHERE namespace_id=$1 ORDER BY seq DESC LIMIT 50`, ns)
	if err != nil {
		return u, err
	}
	for rows.Next() {
		var e domain.StorageUsageEntry
		if err = rows.Scan(&e.Sequence, &e.DeltaBytes, &e.BytesAfter, &e.Reason, &e.OccurredAt); err != nil {
			rows.Close()
			return u, err
		}
		u.Entries = append(u.Entries, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return u, err
	}
	u.ProjectState(time.Now().UTC())
	return u, tx.Commit(ctx)
}

// Idempotency key and expected revision bind a provisioning command to its exact
// payload. This port is intentionally absent from the customer REST/MCP surface.
func (s *PostgresStore) ConfigureStoragePolicy(ctx context.Context, ns, operation string, expected int64, p domain.StoragePolicy, actor, reason string) error {
	if domain.ValidateNamespaceID(ns) != nil || domain.ValidateExternalID(operation) != nil || strings.TrimSpace(actor) == "" || strings.TrimSpace(reason) == "" || len(actor) > 256 || len(reason) > 2048 || expected < 0 {
		return domain.ErrValidation
	}
	if err := p.Validate(); err != nil {
		return err
	}
	payload, _ := json.Marshal(struct {
		Policy        domain.StoragePolicy
		Expected      int64
		Actor, Reason string
	}{p, expected, actor, reason})
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO storage_accounts(namespace_id) VALUES($1) ON CONFLICT DO NOTHING`, ns); err != nil {
		return err
	}
	var revision int64
	if err = tx.QueryRow(ctx, `SELECT policy_revision FROM storage_accounts WHERE namespace_id=$1 FOR UPDATE`, ns).Scan(&revision); err != nil {
		return err
	}
	var same bool
	err = tx.QueryRow(ctx, `SELECT namespace_id=$2 AND payload=$3::jsonb FROM storage_policy_operations WHERE id=$1`, operation, ns, payload).Scan(&same)
	if err == nil {
		if same {
			return tx.Commit(ctx)
		}
		return domain.ErrConflict
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if revision != expected {
		return domain.ErrRefConflict
	}
	var kind string
	if err = tx.QueryRow(ctx, `SELECT kind FROM namespaces WHERE id=$1`, ns).Scan(&kind); err != nil {
		return err
	}
	// Team is an organization's plan. Every other plan may be put on either
	// kind of space. (The check compared the plan with "organization", the
	// rename of "team" in 0052, which refused every organization space.)
	if p.Plan == "team" && kind != "organization" {
		return domain.ErrValidation
	}
	_, err = tx.Exec(ctx, `UPDATE storage_accounts SET plan=$2,included_bytes=$3,payg=$4,max_bytes=$5,grace_bytes=$6,grace_until=$7,policy_revision=policy_revision+1,changed_at=clock_timestamp() WHERE namespace_id=$1`, ns, p.Plan, p.IncludedBytes, p.PayAsYouGo, p.MaxBytes, p.GraceBytes, p.GraceUntil)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO storage_usage_ledger(namespace_id,delta_bytes,bytes_after,included_bytes,payg,plan,reason,occurred_at) SELECT namespace_id,0,current_bytes,included_bytes,payg,plan,'policy.changed',changed_at FROM storage_accounts WHERE namespace_id=$1`, ns)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO storage_policy_operations(id,namespace_id,payload,revision) VALUES($1,$2,$3,$4)`, operation, ns, payload, revision+1)
	if err != nil {
		return mapPGConstraint(err)
	}
	return tx.Commit(ctx)
}

// Claim a bounded lease before recomputing. A canceled/failed reconciliation
// retains its retry delay, so one expensive namespace cannot starve the rest.
func (s *PostgresStore) ReconcileNextStorageUsage(ctx context.Context) (bool, error) {
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO storage_accounts(namespace_id) SELECT id FROM namespaces ON CONFLICT DO NOTHING`); err != nil {
		return false, err
	}
	var ns string
	err = tx.QueryRow(ctx, `SELECT namespace_id FROM storage_accounts WHERE reconcile_after<=clock_timestamp() ORDER BY reconcile_after,namespace_id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&ns)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, tx.Commit(ctx)
	}
	if err != nil {
		return false, err
	}
	if _, err = tx.Exec(ctx, `UPDATE storage_accounts SET reconcile_after=clock_timestamp()+interval '5 minutes' WHERE namespace_id=$1`, ns); err != nil {
		return false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, s.ReconcileStorageUsage(ctx, ns)
}
