//go:build postgres

package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.AnchoredUsageStore = (*PostgresStore)(nil)

// anchoredUsageOpenStatement sets the open flag of one session's usage from
// its merged open spans ($4 the first record of each, $5 the record after its
// end): a slot is open when every record it counts lies in one span
// (domain.AnchoredUsageOpen). Only rows whose flag changes are written.
const anchoredUsageOpenStatement = `UPDATE anchored_session_usage u
   SET open = NOT u.open
 WHERE u.repo_id = $1 AND u.provider = $2 AND u.session_id = $3
   AND u.open IS DISTINCT FROM EXISTS (
       SELECT 1 FROM unnest($4::int[], $5::int[]) AS span(first, stop)
        WHERE span.first <= u.first_ordinal AND u.last_ordinal < span.stop)`

// RefreshAnchoredUsageOpen computes the open flag of a session's usage again
// from the spans given. The caller holds the repository's write.
func (s *PostgresStore) RefreshAnchoredUsageOpen(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string, open [][2]int) error {
	if err := validateHash(repo); err != nil {
		return err
	}
	if !domain.ValidAnchoredSessionKey(provider, sessionID) {
		return fmt.Errorf("%w: anchored session usage key", domain.ErrValidation)
	}
	return s.refreshAnchoredUsageOpen(ctx, repo, provider, sessionID, open)
}

// refreshAnchoredUsageOpen computes the open flag of a session's usage again.
// The caller holds the repository's write, so the usage and the publication
// cannot change in between.
func (s *PostgresStore) refreshAnchoredUsageOpen(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string, open [][2]int) error {
	firsts, stops := make([]int32, 0, len(open)), make([]int32, 0, len(open))
	for _, span := range open {
		firsts, stops = append(firsts, int32(span[0])), append(stops, int32(span[1]))
	}
	_, err := s.db(ctx).Exec(ctx, anchoredUsageOpenStatement, repo, provider, sessionID, firsts, stops)
	return err
}

// PutAnchoredSessionUsage replaces a session's usage and computes its open
// flag from the given spans. The session's foreign key refuses usage of a
// session that is not stored.
func (s *PostgresStore) PutAnchoredSessionUsage(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID, uploader string, slots []domain.AnchoredUsageSlot, open [][2]int) (int, error) {
	if err := validateHash(repo); err != nil {
		return 0, err
	}
	if !domain.ValidAnchoredSessionKey(provider, sessionID) || strings.TrimSpace(uploader) == "" {
		return 0, fmt.Errorf("%w: anchored session usage key", domain.ErrValidation)
	}
	n := len(slots)
	at, first, last := make([]time.Time, n), make([]int32, n), make([]int32, n)
	output, input, write, read, messages := make([]int64, n), make([]int64, n), make([]int64, n), make([]int64, n), make([]int32, n)
	for index, slot := range slots {
		at[index], first[index], last[index] = slot.At.UTC(), int32(slot.FirstOrdinal), int32(slot.LastOrdinal)
		output[index], input[index], write[index], read[index], messages[index] = slot.Output, slot.Input, slot.CacheWrite, slot.CacheRead, int32(slot.Messages)
	}
	db := s.db(ctx)
	if _, err := db.Exec(ctx, `DELETE FROM anchored_session_usage WHERE repo_id=$1 AND provider=$2 AND session_id=$3`, repo, provider, sessionID); err != nil {
		return 0, err
	}
	if n > 0 {
		if _, err := db.Exec(ctx, `INSERT INTO anchored_session_usage
 (repo_id, provider, session_id, uploader, slot, first_ordinal, last_ordinal, output_tokens, input_tokens, cache_write_tokens, cache_read_tokens, messages)
 SELECT $1, $2, $3, $4, slot.at, slot.first, slot.last, slot.output, slot.input, slot.write, slot.read, slot.messages
   FROM unnest($5::timestamptz[], $6::int[], $7::int[], $8::bigint[], $9::bigint[], $10::bigint[], $11::bigint[], $12::int[])
        AS slot(at, first, last, output, input, write, read, messages)`,
			repo, provider, sessionID, uploader, at, first, last, output, input, write, read, messages); err != nil {
			return 0, mapPGConstraint(err)
		}
	}
	if err := s.refreshAnchoredUsageOpen(ctx, repo, provider, sessionID, open); err != nil {
		return 0, err
	}
	return n, nil
}

// ListTokenUsageRepos lists the repositories in which uploader has usage in
// the window.
func (s *PostgresStore) ListTokenUsageRepos(ctx context.Context, uploader string, from, to time.Time) ([]domain.ContentHash, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT DISTINCT repo_id FROM anchored_session_usage
 WHERE uploader = $1 AND slot >= $2 AND slot < $3 ORDER BY repo_id`, uploader, from.UTC(), to.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	repos := []domain.ContentHash{}
	for rows.Next() {
		var repo domain.ContentHash
		if err := rows.Scan(&repo); err != nil {
			return nil, err
		}
		repos = append(repos, repo)
	}
	return repos, rows.Err()
}

// tokenUsageSum is the counting rule of domain.SumTokenUsage in one
// statement. rows sums each session's slot within each repository; chain
// walks from each of those sessions up its parents (at most 64 of them) and
// stops at the first that is archived; counted takes, for each session and
// slot, the largest of its repositories' sums; the last step adds the
// sessions up per slot.
const tokenUsageSum = `WITH RECURSIVE
rows AS (
  SELECT u.repo_id, u.provider, u.session_id, u.slot, sum(u.output_tokens) AS tokens
    FROM anchored_session_usage u
    %s
   WHERE u.uploader = $1 AND u.slot >= $2 AND u.slot < $3 %s
   GROUP BY u.repo_id, u.provider, u.session_id, u.slot
),
chain AS (
  SELECT s.repo_id, s.provider, s.session_id, s.parent_session_id AS parent, s.archived_at IS NOT NULL AS archived, 0 AS depth
    FROM (SELECT DISTINCT repo_id, provider, session_id FROM rows) k
    JOIN anchored_sessions s ON s.repo_id = k.repo_id AND s.provider = k.provider AND s.session_id = k.session_id
  UNION ALL
  SELECT c.repo_id, c.provider, c.session_id, p.parent_session_id, p.archived_at IS NOT NULL, c.depth + 1
    FROM chain c
    JOIN anchored_sessions p ON p.repo_id = c.repo_id AND p.provider = c.provider AND p.session_id = c.parent
   WHERE c.parent <> '' AND NOT c.archived AND c.depth < 64
),
hidden AS (
  SELECT DISTINCT repo_id, provider, session_id FROM chain WHERE archived
),
counted AS (
  SELECT r.provider, r.session_id, r.slot, max(r.tokens) AS tokens
    FROM rows r
   WHERE NOT EXISTS (SELECT 1 FROM hidden h WHERE h.repo_id = r.repo_id AND h.provider = r.provider AND h.session_id = r.session_id)
   GROUP BY r.provider, r.session_id, r.slot
)
SELECT slot, sum(tokens)::bigint FROM counted GROUP BY slot HAVING sum(tokens) > 0 ORDER BY slot`

// SumTokenUsage adds up one person's usage under the counting rule. For a
// reader who is not signed in the public repositories are chosen here, so
// that no row of a private repository is read for them.
func (s *PostgresStore) SumTokenUsage(ctx context.Context, query domain.TokenUsageQuery) ([]domain.TokenUsageSlot, error) {
	if strings.TrimSpace(query.Uploader) == "" {
		return nil, fmt.Errorf("%w: token usage of nobody", domain.ErrValidation)
	}
	join, where := "", ""
	args := []any{query.Uploader, query.From.UTC(), query.To.UTC()}
	if query.PublicOnly {
		join = `JOIN repos r ON r.id = u.repo_id JOIN repositories w ON w.id = r.repository_id AND w.visibility = 'public' AND w.deleted_at IS NULL`
	}
	if query.Repos != nil {
		repos := make([]string, len(query.Repos))
		for index, repo := range query.Repos {
			repos[index] = string(repo)
		}
		args = append(args, repos)
		where += fmt.Sprintf(" AND u.repo_id = ANY($%d::text[])", len(args))
	}
	if query.OpenOnly {
		where += " AND u.open"
	}
	rows, err := s.db(ctx).Query(ctx, fmt.Sprintf(tokenUsageSum, join, where), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	slots := []domain.TokenUsageSlot{}
	for rows.Next() {
		var slot domain.TokenUsageSlot
		if err := rows.Scan(&slot.At, &slot.Tokens); err != nil {
			return nil, err
		}
		slot.At = slot.At.UTC()
		slots = append(slots, slot)
	}
	return slots, rows.Err()
}
