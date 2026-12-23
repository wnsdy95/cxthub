//go:build postgres

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.AccountRemovalStore = (*PostgresStore)(nil)

// accountRows names rows of a table that belong to an account. In where, $1
// is the account, $2 its e-mail address in lower case and $3 its personal
// space; an emptied account has no address, which matches nothing.
type accountRows struct{ what, table, where string }

const mailedToAccount = `$2<>'' AND EXISTS (SELECT 1 FROM jsonb_array_elements_text(record->'message'->'to') a WHERE lower(a)=$2)`

// accountDeletedRows is the personal data that goes with an account, in the
// order it is deleted: what refers to a row before the row. A migration that
// adds a table which names an account decides for it here or in
// accountKeptRows (TestPGEveryTableThatNamesAnAccountIsDecided).
var accountDeletedRows = slices.Concat(accountSignInRows, []accountRows{
	{"company sign-ins", "enterprise_federation_sessions", `record->>'UserID'=$1`},
	{"company sign-ins", "enterprise_owner_repair_sessions", `record->>'UserID'=$1`},
	{"company sign-ins", "enterprise_credential_assurances", `user_id=$1`},
	{"connections of approved apps", "oauth_grants", `user_id=$1`},
	{"the account's own log", "account_audit", `user_id=$1`},
	{"links to GitHub", "github_requests", `body->>'ActorID'=$1`},
	{"links to GitHub", "github_team_members", `user_id=$1`},
	{"links to GitHub", "github_identities", `id=$1`},
	{"links to GitHub", "github_connections", `id=$3`},
	{"links to a company's sign-in", "enterprise_federation_identities", `user_id=$1`},
	{"links to a company's sign-in", "enterprise_owner_recovery", `user_id=$1`},
	{"refused requests", "enterprise_access_denials", `user_id=$1`},
	{"refused requests", "enterprise_ip_denials", `actor_id=$1`},
	{"group roles", "identity_group_grants", `user_id=$1`},
	{"group roles", "identity_group_ended", `user_id=$1`},
	{"group roles", "identity_group_pending", `user_id=$1`},
	{"group roles", "identity_group_leavers", `user_id=$1`},
	{"roles", "organization_break_glass_grants", `user_id=$1`},
	{"roles", "team_memberships", `user_id=$1`},
	{"roles", "organization_memberships", `user_id=$1`},
	{"roles", "enterprise_memberships", `user_id=$1`},
	{"roles", "memberships", `user_id=$1`},
	{"roles in deleted spaces", "deletion_records", `record->>'user_id'=$1`},
	{"computers", "collector_names", `account=$1`},
	{"computers", "reported_collectors", `account=$1`},
	{"computers", "reported_worktrees", `account=$1`},
	{"invitations to the address", "repository_invite_targets", `$2<>'' AND token IN (SELECT token FROM invites WHERE lower(email)=$2)`},
	{"invitations to the address", "invites", `$2<>'' AND lower(email)=$2`},
	{"e-mails to the address", "invitation_emails", mailedToAccount + ` OR invitation_id IN (SELECT id FROM collaboration_invites WHERE $2<>'' AND lower(email)=$2 OR record->>'recipient_id'=$1)`},
	{"invitations to the address", "collaboration_invites", `$2<>'' AND lower(email)=$2 OR record->>'recipient_id'=$1`},
	{"e-mails to the address", "notice_emails", mailedToAccount},
	{"e-mails to the address", "setting_change_emails", `recipient_id=$1 OR request_id IN (SELECT id FROM setting_change_requests WHERE requester_id=$1) OR ` + mailedToAccount},
	{"requests to change a setting", "setting_change_requests", `requester_id=$1`},
	{"e-mails to the address", "deletion_emails", `recipient_id=$1`},
	{"old addresses", "repository_path_aliases", `namespace_key=$3 OR namespace_key IN (SELECT 'handle:'||slug FROM namespace_aliases WHERE namespace_id=$3
		UNION SELECT 'handle:'||username FROM users WHERE id=$1 AND username<>'')`},
	{"old addresses", "namespace_aliases", `namespace_id=$3`},
	// Nobody but their author ever saw them, and they name a computer.
	{"notes on the person's own working folders", "anchored_notes", `author=$1 AND target_kind='worktree'`},
})

// accountSignInRows is what lets a program act for the account.
var accountSignInRows = []accountRows{
	{"connections of approved apps", "oauth_refresh_references", `grant_id IN (SELECT id FROM oauth_grants WHERE user_id=$1)`},
	{"connections of approved apps", "oauth_authorization_codes", `user_id=$1`},
	{"sign-ins (web, CLI, MCP)", "sessions", `user_id=$1`},
	{"upload tokens", "upload_tokens", `user_id=$1`},
	{"device sign-ins", "device_pairings", `user_id=$1`},
}

// accountKeptRows stays with the bare account ID: the history of other
// people's spaces, and the records of payments that the law keeps.
var accountKeptRows = []accountRows{
	{"sessions in other people's repositories", "anchored_sessions", `uploader=$1 AND NOT EXISTS (SELECT 1 FROM repos r JOIN repositories w ON w.id=r.repository_id WHERE r.id=t.repo_id AND w.owner_namespace_id=$3)`},
	{"notes in other people's repositories", "anchored_notes", `author=$1 AND target_kind<>'worktree' AND NOT EXISTS (SELECT 1 FROM repos r JOIN repositories w ON w.id=r.repository_id WHERE r.id=t.repo_id AND w.owner_namespace_id=$3)`},
	{"subscriptions", "billing_subscriptions", `created_by=$1`},
	{"events in the audit logs of organizations", "organization_audit_events", `actor_id=$1 OR target_id=$1`},
	{"events in the audit logs of enterprises", "enterprise_audit_events", `actor_id=$1 OR target_id=$1`},
	{"users a company's directory sent (only the link goes)", "enterprise_scim_users", `linked_user_id=$1`},
}

// accountTablesToCome are listed above and made by a later migration (0212):
// they are left out while the database does not have them. Every other table
// that is missing is an error.
var accountTablesToCome = []string{"identity_group_leavers"}

func (s *PostgresStore) presentAccountRows(ctx context.Context, kinds []accountRows) ([]accountRows, error) {
	var missing []string
	if err := s.db(ctx).QueryRow(ctx, `SELECT coalesce(array_agg(name), '{}') FROM unnest($1::text[]) name WHERE to_regclass(name) IS NULL`, accountTablesToCome).Scan(&missing); err != nil {
		return nil, err
	}
	present := make([]accountRows, 0, len(kinds))
	for _, kind := range kinds {
		if !slices.Contains(missing, kind.table) {
			present = append(present, kind)
		}
	}
	return present, nil
}

func (s *PostgresStore) ReadAccountRemoval(ctx context.Context, userID string) (domain.AccountRemoval, error) {
	var removal domain.AccountRemoval
	user, err := s.GetUser(ctx, userID)
	if err != nil {
		return removal, err
	}
	removal.User = user
	var address string
	if err := s.db(ctx).QueryRow(ctx, `SELECT lower(u.email), coalesce(n.id,''),
			ARRAY(SELECT m.organization_id FROM organization_memberships m WHERE m.user_id=u.id ORDER BY 1),
			ARRAY(SELECT m.enterprise_id FROM enterprise_memberships m WHERE m.user_id=u.id ORDER BY 1)
		FROM users u LEFT JOIN namespaces n ON n.user_id=u.id WHERE u.id=$1`, userID).
		Scan(&address, &removal.NamespaceID, &removal.OrganizationIDs, &removal.EnterpriseIDs); err != nil {
		return removal, mapNoRows(err)
	}
	if removal.OnlyOwnerOf, err = s.accountSpaces(ctx, `
		SELECT o.id, 'organization', o.slug, (SELECT count(*) FROM organization_memberships x WHERE x.organization_id=o.id AND x.user_id<>$1)::int
		  FROM organizations o JOIN organization_memberships m ON m.organization_id=o.id AND m.user_id=$1 AND m.role='owner'
		 WHERE o.deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM organization_memberships x WHERE x.organization_id=o.id AND x.role='owner' AND x.user_id<>$1)
		UNION ALL
		SELECT e.id, 'enterprise', e.slug, (SELECT count(*) FROM enterprise_memberships x WHERE x.enterprise_id=e.id AND x.user_id<>$1)::int
		  FROM enterprises e JOIN enterprise_memberships m ON m.enterprise_id=e.id AND m.user_id=$1 AND m.role='owner'
		 WHERE e.deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM enterprise_memberships x WHERE x.enterprise_id=e.id AND x.role='owner' AND x.user_id<>$1)
		ORDER BY 2, 3`, userID); err != nil {
		return removal, err
	}
	repositories := func(personal bool) ([]domain.AccountRemovalSpace, error) {
		return s.accountSpaces(ctx, `
			SELECT w.id, 'repository', coalesce(n.slug, w.owner_username)||'/'||w.slug, (SELECT count(*) FROM memberships x WHERE x.repository_id=w.id AND x.user_id<>$1)::int
			  FROM repositories w LEFT JOIN namespaces n ON n.id=w.owner_namespace_id
			 WHERE w.deleted_at IS NULL AND CASE WHEN $2 THEN coalesce(n.user_id, w.owner_id)=$1 AND n.organization_id IS NULL ELSE w.owner_id=$1 AND n.organization_id IS NOT NULL END
			 ORDER BY 3`, userID, personal)
	}
	if removal.PersonalRepositories, err = repositories(true); err != nil {
		return removal, err
	}
	if removal.OrganizationRepositories, err = repositories(false); err != nil {
		return removal, err
	}
	rows, err := s.db(ctx).Query(ctx, `
		WITH own AS (SELECT 'namespace' AS kind, $2 AS id UNION ALL SELECT 'repository', w.id FROM repositories w WHERE w.owner_namespace_id=$2)
		SELECT b.provider, b.subscription_id, EXISTS (SELECT 1 FROM own WHERE own.kind=b.subject_kind AND own.id=b.subject_id)
		  FROM billing_subscriptions b
		 WHERE (b.ended_at IS NULL OR b.ended_at>now()) AND (b.created_by=$1 OR EXISTS (SELECT 1 FROM own WHERE own.kind=b.subject_kind AND own.id=b.subject_id))
		 ORDER BY b.subscription_id`, userID, removal.NamespaceID)
	if err != nil {
		return removal, err
	}
	type found struct {
		provider, id string
		own          bool
	}
	subscriptions, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (found, error) {
		var f found
		err := row.Scan(&f.provider, &f.id, &f.own)
		return f, err
	})
	if err != nil {
		return removal, err
	}
	removal.Subscriptions = []domain.AccountRemovalSubscription{}
	for _, f := range subscriptions {
		sub, err := s.GetBillingSubscription(ctx, f.provider, f.id)
		if err != nil {
			return removal, err
		}
		removal.Subscriptions = append(removal.Subscriptions, domain.AccountRemovalSubscription{BillingSubscription: sub, ID: sub.SubscriptionID, Subject: sub.Subject.String(),
			Status: sub.Status, Own: f.own, PaidUntil: sub.CurrentPeriodEnd})
	}
	if removal.Deleted, err = s.countAccountRows(ctx, accountDeletedRows, userID, address, removal.NamespaceID); err != nil {
		return removal, err
	}
	removal.Kept, err = s.countAccountRows(ctx, accountKeptRows, userID, address, removal.NamespaceID)
	return removal, err
}

func (s *PostgresStore) accountSpaces(ctx context.Context, query string, args ...any) ([]domain.AccountRemovalSpace, error) {
	rows, err := s.db(ctx).Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.AccountRemovalSpace, error) {
		var space domain.AccountRemovalSpace
		err := row.Scan(&space.ID, &space.Kind, &space.Name, &space.OtherPeople)
		return space, err
	})
}

// accountRowArguments keeps every parameter in a statement that names only
// some of them.
const accountRowArguments = `$1::text IS NOT NULL AND $2::text IS NOT NULL AND $3::text IS NOT NULL AND `

// countAccountRows adds up the rows of each kind, without those of no rows.
func (s *PostgresStore) countAccountRows(ctx context.Context, kinds []accountRows, account, address, namespace string) ([]domain.AccountRemovalRows, error) {
	counted := []domain.AccountRemovalRows{}
	at := map[string]int{}
	kinds, err := s.presentAccountRows(ctx, kinds)
	if err != nil {
		return nil, err
	}
	for _, kind := range kinds {
		var count int64
		if err := s.db(ctx).QueryRow(ctx, `SELECT count(*) FROM `+kind.table+` t WHERE `+accountRowArguments+`(`+kind.where+`)`, account, address, namespace).Scan(&count); err != nil {
			return nil, fmt.Errorf("count %s: %w", kind.table, err)
		}
		if count == 0 {
			continue
		}
		if i, seen := at[kind.what]; seen {
			counted[i].Count += count
			continue
		}
		at[kind.what] = len(counted)
		counted = append(counted, domain.AccountRemovalRows{What: kind.what, Count: count})
	}
	return counted, nil
}

func (s *PostgresStore) deleteAccountRows(ctx context.Context, kinds []accountRows, account, address, namespace string) error {
	kinds, err := s.presentAccountRows(ctx, kinds)
	if err != nil {
		return err
	}
	for _, kind := range kinds {
		if _, err := s.db(ctx).Exec(ctx, `DELETE FROM `+kind.table+` t WHERE `+accountRowArguments+`(`+kind.where+`)`, account, address, namespace); err != nil {
			return fmt.Errorf("delete from %s: %w", kind.table, mapPGConstraint(err))
		}
	}
	return nil
}

func (s *PostgresStore) SignOutAccount(ctx context.Context, userID string) error {
	if err := s.requireIdentityTransaction(ctx); err != nil {
		return err
	}
	return s.deleteAccountRows(ctx, accountSignInRows, userID, "", "")
}

// accountReport is a stored report: the newest of a session, or with kept
// one that a later one replaced.
type accountReport struct {
	kept              bool
	repo              domain.ContentHash
	provider, session string
	revision          int64
}

// accountComputerReports answers the reports of an account that name a
// computer. Those of the person's own repositories go with them.
func (s *PostgresStore) accountComputerReports(ctx context.Context, userID string) ([]accountReport, error) {
	const names = `uploader=$1 AND (coalesce(body->>'machine','')<>'' OR body @? '$.segments[*].origin.computer' OR body @? '$.uncommitted.origin.computer')
		AND NOT EXISTS (SELECT 1 FROM repos r JOIN repositories w ON w.id=r.repository_id JOIN namespaces n ON n.id=w.owner_namespace_id WHERE r.id=t.repo_id AND n.user_id=$1)`
	rows, err := s.db(ctx).Query(ctx, `SELECT false, repo_id, provider, session_id, revision FROM anchored_sessions t WHERE `+names+`
		UNION ALL SELECT true, repo_id, provider, session_id, revision FROM anchored_session_replaced_reports t WHERE `+names+` ORDER BY 2,3,4,5`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (accountReport, error) {
		var r accountReport
		err := row.Scan(&r.kept, &r.repo, &r.provider, &r.session, &r.revision)
		return r, err
	})
}

func (s *PostgresStore) ForgetAccountComputers(ctx context.Context, userID string) (int, error) {
	reports, err := s.accountComputerReports(ctx, userID)
	if err != nil {
		return 0, err
	}
	changed := 0
	for _, r := range reports {
		// Not WithinRepository: a deleted repository that waits is closed,
		// and can still be restored.
		if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			table, next := "anchored_sessions", 1
			if r.kept {
				// A kept report is found by its revision.
				table, next = "anchored_session_replaced_reports", 0
			}
			const key = ` WHERE repo_id=$1 AND provider=$2 AND session_id=$3 AND revision=$4 AND uploader=$5`
			var raw []byte
			var stored domain.ContentHash
			err := tx.QueryRow(ctx, `SELECT body, body_hash FROM `+table+key+` FOR UPDATE`, r.repo, r.provider, r.session, r.revision, userID).Scan(&raw, &stored)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil // replaced or removed since
			}
			if err != nil {
				return err
			}
			var body domain.AnchoredSessionBody
			if err := json.Unmarshal(raw, &body); err != nil {
				return domain.ErrIntegrity
			}
			if hash, err := body.Hash(); err != nil || hash != stored || body.Validate() != nil {
				return domain.ErrIntegrity
			}
			without, _ := body.WithoutComputer()
			hash, err := without.Hash()
			if err != nil {
				return err
			}
			if raw, err = json.Marshal(without.Canonical()); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `UPDATE `+table+` SET body=$6, body_hash=$7, revision=revision+$8`+key, r.repo, r.provider, r.session, r.revision, userID, raw, hash, next); err != nil {
				return err
			}
			changed++
			return nil
		}); err != nil {
			return changed, fmt.Errorf("the report of %s session %s, revision %d, in %s: %w", r.provider, r.session, r.revision, r.repo, err)
		}
	}
	return changed, nil
}

func (s *PostgresStore) EmptyAccount(ctx context.Context, userID, handle string) error {
	if err := s.requireIdentityTransaction(ctx); err != nil {
		return err
	}
	if !domain.DeletedAccountHandle(handle) {
		return domain.ErrValidation
	}
	var address, namespace string
	if err := s.db(ctx).QueryRow(ctx, `SELECT lower(u.email), coalesce(n.id,'') FROM users u LEFT JOIN namespaces n ON n.user_id=u.id WHERE u.id=$1 FOR UPDATE OF u`, userID).
		Scan(&address, &namespace); err != nil {
		return mapNoRows(err)
	}
	// A deleted repository of an organization that the person created goes to
	// an heir, who may still restore it. Without one, only the person could,
	// and it was finalized.
	var left int
	if err := s.db(ctx).QueryRow(ctx, `SELECT count(*) FILTER (WHERE f.heir='' AND d.state='waiting')
		FROM cxt_forget_archived_repositories(ARRAY(SELECT id FROM deletions WHERE state IN ('waiting','finalizing')), $1) f
		JOIN deletion_subjects s ON s.kind='repository' AND s.subject_id=f.repository_id JOIN deletions d ON d.id=s.deletion_id AND d.state IN ('waiting','finalizing')`, userID).Scan(&left); err != nil {
		return err
	}
	if left > 0 {
		return fmt.Errorf("%w: %d deleted repositories have nobody else to restore them", domain.ErrConflict, left)
	}
	if reports, err := s.accountComputerReports(ctx, userID); err != nil {
		return err
	} else if len(reports) > 0 {
		return fmt.Errorf("%w: a report that names a computer arrived meanwhile; run it again", domain.ErrConflict)
	}
	if err := s.deleteAccountRows(ctx, accountDeletedRows, userID, address, namespace); err != nil {
		return err
	}
	for _, update := range []struct {
		query string
		args  []any
	}{
		{`UPDATE enterprise_scim_users SET linked_user_id=NULL, linked_at=NULL WHERE linked_user_id=$1`, []any{userID}},
		// Who pushed stays, from which computer does not.
		{`UPDATE claimed_pushes SET machine='' WHERE account=$1`, []any{userID}},
		// A new key: nobody who knows the old one finds the computers again.
		{`UPDATE users SET email='', name=$2, username=$3, nickname='', avatar=NULL, locale=NULL, show_token_activity=false, show_computer_name=false,
			computer_key=gen_random_uuid(), computer_numbers='{}' WHERE id=$1`, []any{userID, domain.DeletedAccountName, handle}},
		{`UPDATE namespaces SET slug=$2 WHERE user_id=$1`, []any{userID, handle}},
		// The rows of the deleted repositories stay as tombstones.
		{`UPDATE repositories SET owner_username=$2 WHERE deleted_at IS NOT NULL AND owner_username<>'' AND owner_namespace_id IN (SELECT id FROM namespaces WHERE user_id=$1)`, []any{userID, handle}},
	} {
		if _, err := s.db(ctx).Exec(ctx, update.query, update.args...); err != nil {
			return mapPGConstraint(err)
		}
	}
	return nil
}
