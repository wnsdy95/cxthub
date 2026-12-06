//go:build postgres

package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.CollectorStore = (*PostgresStore)(nil)

func (s *PostgresStore) PutCollectorReport(ctx context.Context, repo domain.ContentHash, collector domain.ReportedCollector, claims []domain.ClaimedPush) error {
	if err := validateHash(repo); err != nil {
		return err
	}
	if err := validateCollectorReport(collector, claims); err != nil {
		return err
	}
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// The collectors of short-lived computers that have long gone quiet are
	// forgotten whenever another collector of the repository reports.
	if _, err := tx.Exec(ctx, `DELETE FROM reported_collectors WHERE repo_id=$1 AND short_lived AND heard_at < $2`,
		repo, collector.HeardAt.UTC().Add(-domain.ShortLivedCollectorKeptFor)); err != nil {
		return err
	}
	cloud := domain.CollectorCloudSession{}
	if collector.Cloud != nil {
		cloud = *collector.Cloud
	}
	// A report clears a stop: the collector is waited for again.
	if _, err := tx.Exec(ctx, `INSERT INTO reported_collectors(repo_id,account,machine,cxt_version,run_error,heard_at,short_lived,cloud_provider,cloud_session,cloud_transcript)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
 ON CONFLICT (repo_id,account,machine) DO UPDATE SET cxt_version=EXCLUDED.cxt_version, run_error=EXCLUDED.run_error, heard_at=EXCLUDED.heard_at,
 short_lived=EXCLUDED.short_lived, cloud_provider=EXCLUDED.cloud_provider, cloud_session=EXCLUDED.cloud_session, cloud_transcript=EXCLUDED.cloud_transcript,
 stopped_at=NULL, stopped_by=''`,
		repo, collector.Account, collector.Machine, collector.Version, collector.RunError, collector.HeardAt.UTC(),
		collector.ShortLived, cloud.Provider, cloud.ID, cloud.Transcript); err != nil {
		return err
	}
	branches, shas := make([]string, 0, len(claims)), make([]string, 0, len(claims))
	accounts, machines := make([]string, 0, len(claims)), make([]string, 0, len(claims))
	pushed, claimed, clean := make([]time.Time, 0, len(claims)), make([]time.Time, 0, len(claims)), make([]bool, 0, len(claims))
	for _, claim := range claims {
		branches, shas = append(branches, claim.Branch), append(shas, claim.SHA)
		accounts, machines = append(accounts, claim.Account), append(machines, claim.Machine)
		pushed, claimed, clean = append(pushed, claim.PushedAt.UTC()), append(claimed, claim.ClaimedAt.UTC()), append(clean, claim.Clean)
	}
	// The rule of domain.MergeClaimedPush, said in SQL.
	if _, err := tx.Exec(ctx, `INSERT INTO claimed_pushes(repo_id,branch,sha,account,machine,pushed_at,claimed_at,clean)
 SELECT $1, c.branch, c.sha, c.account, c.machine, c.pushed_at, c.claimed_at, c.clean
 FROM unnest($2::text[],$3::text[],$4::text[],$5::text[],$6::timestamptz[],$7::timestamptz[],$8::boolean[]) AS c(branch,sha,account,machine,pushed_at,claimed_at,clean)
 ON CONFLICT (repo_id,branch,sha) DO UPDATE SET clean = claimed_pushes.clean OR EXCLUDED.clean`,
		repo, branches, shas, accounts, machines, pushed, claimed, clean); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *PostgresStore) ListReportedCollectors(ctx context.Context, repo domain.ContentHash) ([]domain.ReportedCollector, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT account, machine, cxt_version, run_error, heard_at, short_lived, cloud_provider, cloud_session, cloud_transcript, stopped_at, stopped_by
 FROM reported_collectors WHERE repo_id=$1 ORDER BY account, machine`, repo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	collectors := []domain.ReportedCollector{}
	for rows.Next() {
		var collector domain.ReportedCollector
		var cloud domain.CollectorCloudSession
		if err := rows.Scan(&collector.Account, &collector.Machine, &collector.Version, &collector.RunError, &collector.HeardAt,
			&collector.ShortLived, &cloud.Provider, &cloud.ID, &cloud.Transcript, &collector.StoppedAt, &collector.StoppedBy); err != nil {
			return nil, err
		}
		collector.HeardAt = collector.HeardAt.UTC()
		if cloud.ID != "" {
			collector.Cloud = &cloud
		}
		if collector.StoppedAt != nil {
			at := collector.StoppedAt.UTC()
			collector.StoppedAt = &at
		}
		collectors = append(collectors, collector)
	}
	return collectors, rows.Err()
}

func (s *PostgresStore) ListClaimedPushes(ctx context.Context, repo domain.ContentHash, limit int) ([]domain.ClaimedPush, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	if limit < 0 {
		limit = 0
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT branch, sha, account, machine, pushed_at, claimed_at, clean FROM claimed_pushes
 WHERE repo_id=$1 ORDER BY pushed_at DESC, branch, sha LIMIT $2`, repo, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	claims := []domain.ClaimedPush{}
	for rows.Next() {
		var claim domain.ClaimedPush
		if err := rows.Scan(&claim.Branch, &claim.SHA, &claim.Account, &claim.Machine, &claim.PushedAt, &claim.ClaimedAt, &claim.Clean); err != nil {
			return nil, err
		}
		claim.PushedAt, claim.ClaimedAt = claim.PushedAt.UTC(), claim.ClaimedAt.UTC()
		claims = append(claims, claim)
	}
	return claims, rows.Err()
}

func (s *PostgresStore) StopWaitingForCollector(ctx context.Context, repo domain.ContentHash, account, machine string, at time.Time, by string) error {
	if err := validateHash(repo); err != nil {
		return err
	}
	if by == "" {
		return fmt.Errorf("%w: who stopped waiting", domain.ErrValidation)
	}
	tag, err := s.db(ctx).Exec(ctx, `UPDATE reported_collectors SET stopped_at=$4, stopped_by=$5 WHERE repo_id=$1 AND account=$2 AND machine=$3`,
		repo, account, machine, at.UTC(), by)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (s *PostgresStore) PushOriginWaitDays(ctx context.Context, repo domain.ContentHash) (int, error) {
	if err := validateHash(repo); err != nil {
		return 0, err
	}
	var days int
	err := s.db(ctx).QueryRow(ctx, `SELECT push_origin_wait_days FROM repos WHERE id=$1`, repo).Scan(&days)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, domain.ErrNotFound
	}
	return days, err
}

func (s *PostgresStore) SetPushOriginWaitDays(ctx context.Context, repo domain.ContentHash, days int) error {
	if err := validateHash(repo); err != nil {
		return err
	}
	if !domain.ValidPushOriginWaitDays(days) {
		return fmt.Errorf("%w: push origin wait days", domain.ErrValidation)
	}
	tag, err := s.db(ctx).Exec(ctx, `UPDATE repos SET push_origin_wait_days=$2 WHERE id=$1`, repo, days)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (s *PostgresStore) CollectorNames(ctx context.Context, accounts []string) ([]domain.CollectorName, error) {
	names := []domain.CollectorName{}
	if len(accounts) == 0 {
		return names, nil
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT account, machine, name FROM collector_names WHERE account = ANY($1::text[]) ORDER BY account, machine`, accounts)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name domain.CollectorName
		if err := rows.Scan(&name.Account, &name.Machine, &name.Name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

func (s *PostgresStore) SetCollectorName(ctx context.Context, name domain.CollectorName) error {
	if name.Account == "" || !domain.ValidCollectorName(name.Name) {
		return fmt.Errorf("%w: collector name", domain.ErrValidation)
	}
	if name.Name == "" {
		_, err := s.db(ctx).Exec(ctx, `DELETE FROM collector_names WHERE account=$1 AND machine=$2`, name.Account, name.Machine)
		return err
	}
	_, err := s.db(ctx).Exec(ctx, `INSERT INTO collector_names(account,machine,name,updated_at) VALUES($1,$2,$3,now())
 ON CONFLICT (account,machine) DO UPDATE SET name=EXCLUDED.name, updated_at=EXCLUDED.updated_at`, name.Account, name.Machine, name.Name)
	return err
}
