//go:build postgres

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.AnchoredReplacedReportStore = (*PostgresStore)(nil)

// anchoredReplacedPurgeLimit bounds the kept reports one call of
// PurgeNextReplacedAnchoredReports deletes in its repository, and
// anchoredReplacedPurgeDocuments the conversation documents it deletes: each
// removed document updates the space's storage row in the same transaction,
// so the call stops at that many and the next one goes on, rather than
// holding the repository's lock for long.
const (
	anchoredReplacedPurgeLimit     = 64
	anchoredReplacedPurgeDocuments = 256
)

// anchoredReplacedUnused lists, at most $6 of them in hash order, the
// documents the kept report ($1,$2,$3,$4) names that the repository holds
// and that no stored report and no other kept report of the repository
// names. It reads every report of the repository once, as sets, so its cost
// grows with the repository and not with the documents times the reports.
const anchoredReplacedUnused = `WITH mine AS (
  SELECT DISTINCT part->>'doc' AS doc FROM anchored_session_replaced_reports k,
   jsonb_array_elements(COALESCE(k.body->'content'->'parts','[]'::jsonb)) part
  WHERE k.repo_id=$1 AND k.provider=$2 AND k.session_id=$3 AND k.revision=$4),
used AS (
  SELECT part->>'doc' AS doc FROM anchored_sessions s,
   jsonb_array_elements(COALESCE(s.body->'content'->'parts','[]'::jsonb)) part
  WHERE s.repo_id=$1
  UNION
  SELECT part->>'doc' FROM anchored_session_replaced_reports k,
   jsonb_array_elements(COALESCE(k.body->'content'->'parts','[]'::jsonb)) part
  WHERE k.repo_id=$1 AND NOT (k.provider=$2 AND k.session_id=$3 AND k.revision=$4))
SELECT rb.hash FROM repo_blobs rb JOIN mine ON rb.hash=mine.doc
 WHERE rb.repo_id=$1 AND rb.kind='doc'
   AND NOT EXISTS (SELECT 1 FROM used WHERE used.doc=mine.doc)
 ORDER BY rb.hash LIMIT $5`

// KeepReplacedAnchoredReport keeps a replaced report as it was stored, in the
// caller's repository transaction, so that the replacement and what it keeps
// are one change.
func (s *PostgresStore) KeepReplacedAnchoredReport(ctx context.Context, kept domain.AnchoredReplacedReport) error {
	session := kept.Session
	if err := validateAnchoredSession(session); err != nil {
		return err
	}
	if err := kept.Validate(); err != nil {
		return err
	}
	body, err := json.Marshal(session.Body.Canonical())
	if err != nil {
		return err
	}
	_, err = s.db(ctx).Exec(ctx, `INSERT INTO anchored_session_replaced_reports(repo_id,provider,session_id,revision,uploader,body,body_hash,created_at,updated_at,
 archived_at,archived_by,replaced_at,replaced_by)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
 ON CONFLICT (repo_id,provider,session_id,revision) DO UPDATE SET
  uploader=EXCLUDED.uploader, body=EXCLUDED.body, body_hash=EXCLUDED.body_hash, created_at=EXCLUDED.created_at, updated_at=EXCLUDED.updated_at,
  archived_at=EXCLUDED.archived_at, archived_by=EXCLUDED.archived_by, replaced_at=EXCLUDED.replaced_at, replaced_by=EXCLUDED.replaced_by`,
		session.RepoID, session.Provider, session.SessionID, session.Revision, session.Uploader, body, session.BodyHash,
		session.CreatedAt.UTC(), session.UpdatedAt.UTC(), session.ArchivedAt, session.ArchivedBy,
		kept.ReplacedAt.UTC(), kept.ReplacedBy)
	return err
}

// GetReplacedAnchoredReport reads one kept report. One that does not decode
// or validate is ErrIntegrity.
func (s *PostgresStore) GetReplacedAnchoredReport(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string, revision int64) (domain.AnchoredReplacedReport, error) {
	if err := validateHash(repo); err != nil {
		return domain.AnchoredReplacedReport{}, err
	}
	if !domain.ValidAnchoredSessionKey(provider, sessionID) || revision < 1 {
		return domain.AnchoredReplacedReport{}, fmt.Errorf("%w: replaced report key", domain.ErrValidation)
	}
	var kept domain.AnchoredReplacedReport
	session := &kept.Session
	var body []byte
	err := s.db(ctx).QueryRow(ctx, `SELECT repo_id,provider,session_id,uploader,body,body_hash,revision,created_at,updated_at,archived_at,archived_by,
 replaced_at,replaced_by
 FROM anchored_session_replaced_reports WHERE repo_id=$1 AND provider=$2 AND session_id=$3 AND revision=$4`, repo, provider, sessionID, revision).Scan(
		&session.RepoID, &session.Provider, &session.SessionID, &session.Uploader, &body, &session.BodyHash, &session.Revision,
		&session.CreatedAt, &session.UpdatedAt, &session.ArchivedAt, &session.ArchivedBy, &kept.ReplacedAt, &kept.ReplacedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.AnchoredReplacedReport{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.AnchoredReplacedReport{}, err
	}
	session.CreatedAt, session.UpdatedAt = session.CreatedAt.UTC(), session.UpdatedAt.UTC()
	if session.ArchivedAt != nil {
		at := session.ArchivedAt.UTC()
		session.ArchivedAt = &at
	}
	kept.ReplacedAt = kept.ReplacedAt.UTC()
	if err := json.Unmarshal(body, &session.Body); err != nil {
		return domain.AnchoredReplacedReport{}, fmt.Errorf("%w: invalid kept report body: %v", domain.ErrIntegrity, err)
	}
	if err := validateAnchoredSession(*session); err != nil {
		return domain.AnchoredReplacedReport{}, fmt.Errorf("%w: invalid kept report: %v", domain.ErrIntegrity, err)
	}
	if session.RepoID != repo || session.Provider != provider || session.SessionID != sessionID || session.Revision != revision || kept.Validate() != nil {
		return domain.AnchoredReplacedReport{}, domain.ErrIntegrity
	}
	return kept, nil
}

// ForgetReplacedAnchoredReports deletes the kept reports of a session and
// returns the documents they named.
func (s *PostgresStore) ForgetReplacedAnchoredReports(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) ([]domain.ContentHash, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	if !domain.ValidAnchoredSessionKey(provider, sessionID) {
		return nil, fmt.Errorf("%w: replaced report key", domain.ErrValidation)
	}
	_, docs, err := s.deleteAnchoredReplaced(ctx, `DELETE FROM anchored_session_replaced_reports WHERE repo_id=$1 AND provider=$2 AND session_id=$3
 RETURNING COALESCE(body->'content'->'parts','[]'::jsonb)`, repo, provider, sessionID)
	return docs, err
}

// deleteAnchoredReplaced runs a statement that deletes kept reports and
// returns the parts of each, and says how many it deleted and which
// documents they named, once each and in the order first named.
func (s *PostgresStore) deleteAnchoredReplaced(ctx context.Context, statement string, args ...any) (int, []domain.ContentHash, error) {
	rows, err := s.db(ctx).Query(ctx, statement, args...)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	reports := 0
	var docs []domain.ContentHash
	seen := map[domain.ContentHash]bool{}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return 0, nil, err
		}
		var parts []struct {
			Doc domain.ContentHash `json:"doc"`
		}
		if err := json.Unmarshal(raw, &parts); err != nil {
			return 0, nil, fmt.Errorf("%w: the parts of a kept report do not decode: %v", domain.ErrIntegrity, err)
		}
		reports++
		for _, part := range parts {
			if validateHash(part.Doc) != nil {
				return 0, nil, fmt.Errorf("%w: a kept report names a document that is not a content hash", domain.ErrIntegrity)
			}
			if !seen[part.Doc] {
				seen[part.Doc] = true
				docs = append(docs, part.Doc)
			}
		}
	}
	return reports, docs, rows.Err()
}

// anchoredReplacedJoin joins a kept report k with its repos row r and the
// CXTHub repository w whose retention period applies to it.
const anchoredReplacedJoin = `anchored_session_replaced_reports k JOIN repos r ON r.id=k.repo_id JOIN repositories w ON w.id=r.repository_id`

// anchoredReplacedExpired is the condition, on anchoredReplacedJoin, that the
// report was replaced longer ago at $2 than the retention period of w. A
// repository with no period, and a repos row with no CXTHub repository, keep
// their reports with no time limit.
// A repository under a legal hold (repositoryLegallyHeld) keeps them too, and
// so does a deleted one: its content stays as it is until the grace ends.
const anchoredReplacedExpired = `w.deleted_at IS NULL AND w.replaced_report_retention_days IS NOT NULL
 AND k.replaced_at <= $2::timestamptz - make_interval(days => w.replaced_report_retention_days)
 AND NOT ` + repositoryLegallyHeld

// anchoredReplacedRetained is the condition, on anchoredReplacedJoin, that
// the report was replaced before $2, the cutoff of an enterprise's retention
// period, in a repository that is not held.
const anchoredReplacedRetained = `k.replaced_at < $2::timestamptz AND NOT ` + repositoryLegallyHeld

// PurgeNextReplacedAnchoredReports deletes, in the first repository after
// after, in identifier order, that holds kept reports replaced longer ago at
// now than the retention period of its CXTHub repository, those reports,
// oldest first, each after every document it named that the repository holds
// and that no stored report and no other kept report names. One call deletes
// at most anchoredReplacedPurgeLimit reports and
// anchoredReplacedPurgeDocuments documents, and says with Left that more is
// due. The period is read at each call, so a manager's
// change applies at the next pass; a repository with no period keeps every
// report. It runs in one repository transaction, which serializes it with
// the report uploads and removals of that repository: a report that names a
// document again before it is deleted keeps it.
func (s *PostgresStore) PurgeNextReplacedAnchoredReports(ctx context.Context, now time.Time, after domain.ContentHash) (domain.AnchoredReplacedPurge, error) {
	if after != "" {
		if err := validateHash(after); err != nil {
			return domain.AnchoredReplacedPurge{}, err
		}
	}
	var repo domain.ContentHash
	err := s.db(ctx).QueryRow(ctx, `SELECT k.repo_id FROM `+anchoredReplacedJoin+` WHERE k.repo_id>$1 AND `+anchoredReplacedExpired+`
 ORDER BY k.repo_id LIMIT 1`, after, now).Scan(&repo)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.AnchoredReplacedPurge{}, nil
	}
	if err != nil {
		return domain.AnchoredReplacedPurge{}, err
	}
	if err := validateHash(repo); err != nil {
		return domain.AnchoredReplacedPurge{}, err
	}
	return s.purgeReplacedIn(ctx, repo, anchoredReplacedExpired, now)
}

// purgeReplacedIn deletes, in one repository transaction, the repository's
// kept reports for which expired holds with $2 = at, oldest first, each
// after every document it named that no stored report and no other kept
// report names: at most anchoredReplacedPurgeLimit reports and
// anchoredReplacedPurgeDocuments documents, and Left says that more is due.
func (s *PostgresStore) purgeReplacedIn(ctx context.Context, repo domain.ContentHash, expired string, at time.Time) (domain.AnchoredReplacedPurge, error) {
	purge := domain.AnchoredReplacedPurge{Repo: repo}
	err := s.WithinRepository(ctx, repo, func(bound context.Context) error {
		purge = domain.AnchoredReplacedPurge{Repo: repo}
		// One kept report at a time, oldest first: its documents nothing
		// else names go first, at most what is left of the budget, and the
		// report goes once none is left. A report that names more documents
		// than one call deletes is finished by the next calls.
		for purge.Reports < anchoredReplacedPurgeLimit && purge.Documents < anchoredReplacedPurgeDocuments {
			var provider, sessionID string
			var revision int64
			err := s.db(bound).QueryRow(bound, `SELECT k.provider,k.session_id,k.revision FROM `+anchoredReplacedJoin+` WHERE k.repo_id=$1 AND `+expired+`
 ORDER BY k.replaced_at,k.provider,k.session_id,k.revision LIMIT 1`, repo, at).Scan(&provider, &sessionID, &revision)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			room := anchoredReplacedPurgeDocuments - purge.Documents
			rows, err := s.db(bound).Query(bound, anchoredReplacedUnused, repo, provider, sessionID, revision, room+1)
			if err != nil {
				return err
			}
			unused, err := pgx.CollectRows(rows, pgx.RowTo[domain.ContentHash])
			if err != nil {
				return err
			}
			more := len(unused) > room
			if more {
				unused = unused[:room]
			}
			if err := s.deleteDocs(bound, repo, unused); err != nil {
				return err
			}
			purge.Documents += len(unused)
			if more {
				break
			}
			// The report's parts must still decode, as when it was read.
			if _, _, err := s.deleteAnchoredReplaced(bound, `DELETE FROM anchored_session_replaced_reports WHERE repo_id=$1 AND provider=$2 AND session_id=$3 AND revision=$4
 RETURNING COALESCE(body->'content'->'parts','[]'::jsonb)`, repo, provider, sessionID, revision); err != nil {
				return err
			}
			purge.Reports++
		}
		return s.db(bound).QueryRow(bound, `SELECT EXISTS (SELECT 1 FROM `+anchoredReplacedJoin+` WHERE k.repo_id=$1 AND `+expired+`)`, repo, at).Scan(&purge.Left)
	})
	if err != nil {
		return domain.AnchoredReplacedPurge{Repo: repo}, err
	}
	return purge, nil
}
