//go:build postgres

package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// The server's account has no right on the archive of the deletions
// (migration 0208): what is read or decided there goes through its
// functions.

func (s *PostgresStore) DeletionAccounts(ctx context.Context, deletionID, userID string) ([]domain.DeletionAccount, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT deletion_id, user_id, coalesce(organization_role,''), coalesce(enterprise_role,''), coalesce(repository_role,''), personal, in_enterprise
		FROM cxt_deletion_roles(nullif($1,''), nullif($2,'')) ORDER BY deletion_id, user_id`, deletionID, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.DeletionAccount, error) {
		var a domain.DeletionAccount
		err := row.Scan(&a.DeletionID, &a.UserID, &a.OrganizationRole, &a.EnterpriseRole, &a.RepositoryRole, &a.Personal, &a.InEnterprise)
		return a, err
	})
}

func (s *PostgresStore) ReadDeletion(ctx context.Context, id string) (domain.DeletionDetail, error) {
	var raw []byte
	if err := s.db(ctx).QueryRow(ctx, `SELECT coalesce(cxt_read_deletion($1), 'null')`, id).Scan(&raw); err != nil {
		return domain.DeletionDetail{}, err
	}
	var detail domain.DeletionDetail
	if err := json.Unmarshal(raw, &detail); err != nil {
		return domain.DeletionDetail{}, domain.ErrIntegrity
	}
	if detail.ID == "" {
		return domain.DeletionDetail{}, domain.ErrNotFound
	}
	detail.DeletedAt = detail.DeletedAt.UTC()
	return detail, nil
}

func (s *PostgresStore) DeletionParents(ctx context.Context, id string) (organization, enterprise string, err error) {
	err = s.db(ctx).QueryRow(ctx, `SELECT coalesce(organization_id,''), coalesce(enterprise_id,'') FROM cxt_deletion_parents($1)`, id).Scan(&organization, &enterprise)
	return organization, enterprise, mapNoRows(err)
}

func (s *PostgresStore) ForgetArchivedAccess(ctx context.Context, organizationID, userID string) ([]domain.ArchivedCreation, error) {
	return s.forgetArchived(ctx, `SELECT kind, id, heir FROM cxt_forget_archived_access($1,$2)`, organizationID, userID)
}

func (s *PostgresStore) ForgetArchivedAccount(ctx context.Context, enterpriseID, userID string) ([]domain.ArchivedCreation, error) {
	return s.forgetArchived(ctx, `SELECT kind, id, heir FROM cxt_forget_archived_account($1,$2)`, enterpriseID, userID)
}

func (s *PostgresStore) forgetArchived(ctx context.Context, query, space, userID string) ([]domain.ArchivedCreation, error) {
	if err := s.requireIdentityTransaction(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db(ctx).Query(ctx, query, space, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[domain.ArchivedCreation])
}

func (s *PostgresStore) ListWaitingDeletions(ctx context.Context, after string, limit int) ([]domain.WaitingDeletion, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT id, kind, subject_id, name, deleted_by, deleted_at, waived, held, above FROM cxt_waiting_deletions($1,$2)`, after, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.WaitingDeletion, error) {
		var d domain.WaitingDeletion
		err := row.Scan(&d.ID, &d.Kind, &d.SubjectID, &d.Name, &d.DeletedBy, &d.DeletedAt, &d.Waived, &d.Held, &d.Above)
		d.DeletedAt = d.DeletedAt.UTC()
		return d, err
	})
}

func (s *PostgresStore) FinalizeDeletion(ctx context.Context, id string, cause domain.DeletionCause, actor string, at time.Time) error {
	if err := s.requireIdentityTransaction(ctx); err != nil {
		return err
	}
	var decided bool
	if err := s.db(ctx).QueryRow(ctx, `SELECT cxt_finalize_deletion($1,$2,$3,$4)`, id, string(cause), actor, at.UTC()).Scan(&decided); err != nil {
		return deletionError(err)
	}
	if !decided {
		return domain.ErrDeletionHeld
	}
	return nil
}

// deletionError is the error of a function that found the deletion not
// waiting any more.
func deletionError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "55000" {
		return domain.ErrDeletionDecided
	}
	return mapPGConstraint(err)
}

func (s *PostgresStore) ReleaseDeletionHolds(ctx context.Context, id, actor string) ([]domain.DeletionHold, error) {
	if err := s.requireIdentityTransaction(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT repository_id, enterprise_id FROM cxt_release_deletion_holds($1, nullif($2,''))`, id, actor)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.DeletionHold, error) {
		var h domain.DeletionHold
		err := row.Scan(&h.RepositoryID, &h.EnterpriseID)
		return h, err
	})
}

func (s *PostgresStore) WaiveDeletionStorage(ctx context.Context, id string, waived bool) ([]string, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT cxt_waive_deletion_storage($1,$2)`, id, waived)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// RecountSpaceStorage counts what a space stores again. As after a change of
// a repository's visibility, the count never refuses: a space over its limit
// refuses its next upload.
func (s *PostgresStore) RecountSpaceStorage(ctx context.Context, namespaceID, deletionID string) error {
	_, err := s.db(ctx).Exec(ctx, `SELECT cxt_storage_recount($1,'deletion:'||$2::text,'deletion.changed',true)`, namespaceID, deletionID)
	return mapPGConstraint(err)
}

func (s *PostgresStore) QueueDeletionEmails(ctx context.Context, emails []domain.DeletionEmail, at time.Time) error {
	for _, e := range emails {
		if _, err := s.db(ctx).Exec(ctx, `INSERT INTO deletion_emails(deletion_id,kind,recipient_id,message,queued_at,next_attempt) VALUES($1,$2,$3,$4,$5,$5)
			ON CONFLICT(deletion_id,kind,recipient_id) DO UPDATE SET message=EXCLUDED.message, state='queued', attempts=0, queued_at=EXCLUDED.queued_at, next_attempt=EXCLUDED.next_attempt, accepted_at=NULL
			WHERE deletion_emails.state='attention'`,
			e.DeletionID, string(e.Kind), e.RecipientID, e.Message, at.UTC()); err != nil {
			return mapPGConstraint(err)
		}
	}
	return nil
}

func (s *PostgresStore) DropDeletionEmails(ctx context.Context, id string, kind domain.DeletionMailKind) error {
	_, err := s.db(ctx).Exec(ctx, `DELETE FROM deletion_emails WHERE deletion_id=$1 AND kind=$2`, id, string(kind))
	return err
}

func (s *PostgresStore) DeletionMail(ctx context.Context, id string, kind domain.DeletionMailKind) (domain.DeletionMailState, error) {
	var state domain.DeletionMailState
	err := s.db(ctx).QueryRow(ctx, `SELECT count(*), coalesce(max(queued_at),'epoch'), count(*) FILTER (WHERE state IN ('queued','sending','retrying')), min(accepted_at)
		FROM deletion_emails WHERE deletion_id=$1 AND kind=$2`, id, string(kind)).Scan(&state.Queued, &state.QueuedAt, &state.Open, &state.AcceptedAt)
	return state, err
}

func (s *PostgresStore) ClaimDeletionEmail(ctx context.Context) (domain.DeletionEmail, error) {
	var e domain.DeletionEmail
	err := s.db(ctx).QueryRow(ctx, `UPDATE deletion_emails SET state='sending', attempts=attempts+1, next_attempt=clock_timestamp()+interval '2 minutes'
		WHERE (deletion_id,kind,recipient_id) = (SELECT deletion_id,kind,recipient_id FROM deletion_emails
			WHERE state IN ('queued','retrying','sending') AND next_attempt<=clock_timestamp() ORDER BY next_attempt LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING deletion_id,kind,recipient_id,message,attempts`).Scan(&e.DeletionID, &e.Kind, &e.RecipientID, &e.Message, &e.Attempts)
	return e, mapNoRows(err)
}

func (s *PostgresStore) SettleDeletionEmail(ctx context.Context, e domain.DeletionEmail, accepted bool, retry *time.Duration) error {
	state, wait := "attention", time.Duration(0)
	if accepted {
		state = "accepted"
	} else if retry != nil {
		state, wait = "retrying", *retry
	}
	if e.Kind == domain.DeletionMailFinal && state != "retrying" {
		// Nothing names what is deleted for good any more.
		_, err := s.db(ctx).Exec(ctx, `DELETE FROM deletion_emails WHERE deletion_id=$1 AND kind=$2 AND recipient_id=$3 AND state='sending' AND attempts=$4`, e.DeletionID, string(e.Kind), e.RecipientID, e.Attempts)
		return err
	}
	_, err := s.db(ctx).Exec(ctx, `UPDATE deletion_emails SET state=$5, accepted_at=CASE WHEN $5='accepted' THEN clock_timestamp() END, next_attempt=clock_timestamp()+make_interval(secs=>$6)
		WHERE deletion_id=$1 AND kind=$2 AND recipient_id=$3 AND state='sending' AND attempts=$4`,
		e.DeletionID, string(e.Kind), e.RecipientID, e.Attempts, state, wait.Seconds())
	return mapPGConstraint(err)
}

// DeletionRightsMissing checks the rights the script of 0208 gives the API.
func (s *PostgresStore) DeletionRightsMissing(ctx context.Context) ([]string, error) {
	var missing []string
	for _, privilege := range []string{"SELECT", "INSERT", "UPDATE", "DELETE"} {
		held, err := s.holdsTablePrivilege(ctx, "deletion_emails", privilege)
		if err != nil {
			return nil, err
		}
		if !held {
			missing = append(missing, privilege+" on deletion_emails")
		}
	}
	for _, function := range []string{
		"cxt_archive_deletion(text, text, text, text, text, timestamptz, text[], text[])",
		"cxt_restore_deletion(text, jsonb, text[], timestamptz)",
		"cxt_deletion_parents(text)",
		"cxt_deletion_roles(text, text)",
		"cxt_forget_archived_access(text, text)",
		"cxt_forget_archived_account(text, text)",
		"cxt_read_deletion(text)",
		"cxt_waiting_deletions(text, integer)",
		"cxt_waive_deletion_storage(text, boolean)",
		"cxt_finalize_deletion(text, text, text, timestamptz)",
		"cxt_release_deletion_holds(text, text)",
		"cxt_next_final_repository(text)",
		"cxt_finish_deletion()",
		"cxt_drop_final_audit_sinks(timestamptz)",
	} {
		var held bool
		if err := s.db(ctx).QueryRow(ctx, `SELECT has_function_privilege('public.'||$1, 'EXECUTE')`, function).Scan(&held); err != nil {
			return nil, err
		}
		if !held {
			missing = append(missing, "EXECUTE on "+function[:strings.Index(function, "(")])
		}
	}
	return missing, nil
}
