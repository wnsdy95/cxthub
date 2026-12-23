//go:build postgres

package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.IdentityGroupAccessStore = (*PostgresStore)(nil)

// identityGroupMappingsInUse is the mappings m to organizations that exist.
// One to a deleted organization is kept with it and gives nothing.
const identityGroupMappingsInUse = `(SELECT im.* FROM identity_group_mappings im JOIN organizations io ON io.id=im.organization_id AND io.deleted_at IS NULL) m`

// identityGroupPerson is the condition for an identity u that groups give
// access to: active, linked to an account, and that account a member of the
// enterprise. Whom an admin removed from the enterprise gets nothing, although
// the provider still lists them.
const identityGroupPerson = `(u.active AND u.linked_user_id IS NOT NULL AND EXISTS (SELECT 1 FROM enterprise_memberships em WHERE em.enterprise_id=u.enterprise_id AND em.user_id=u.linked_user_id))`

// githubGroupPerson is the condition for a verified GitHub account i that the
// GitHub teams of an organization give access to. The person agreed to it and
// has not left that organization by themselves. Whom the enterprise's
// identity provider provisioned counts as identityGroupPerson says. Anyone
// else counts while the enterprise has no active SCIM token, and keeps what a
// group gave them before it got one: a new token must not take access from
// everybody the provider has not named yet.
func githubGroupPerson(enterprise, organization string) string {
	return `(NOT EXISTS (SELECT 1 FROM identity_group_leavers l WHERE l.organization_id=` + organization + ` AND l.user_id=i.id) AND ` + githubGroupAccount(enterprise, organization) + `)`
}

// githubGroupAccount is githubGroupPerson for who may have left.
func githubGroupAccount(enterprise, organization string) string {
	return `(i.body->>'team_access_at' IS NOT NULL
		AND CASE WHEN EXISTS (SELECT 1 FROM enterprise_scim_users u WHERE u.enterprise_id=` + enterprise + ` AND u.linked_user_id=i.id)
			THEN EXISTS (SELECT 1 FROM enterprise_scim_users u WHERE u.enterprise_id=` + enterprise + ` AND u.linked_user_id=i.id AND ` + identityGroupPerson + `)
			ELSE NOT EXISTS (SELECT 1 FROM enterprise_scim_tokens k WHERE k.enterprise_id=` + enterprise + ` AND k.revoked_at IS NULL)
			  OR EXISTS (SELECT 1 FROM identity_group_grants h WHERE h.organization_id=` + organization + ` AND h.user_id=i.id AND h.left_at IS NULL) END)`
}

// githubGroupUndone is the condition for a GitHub account i that an owner's
// undo gives back what a GitHub team gave. The owner decides that about the
// person, so an active SCIM token does not stand in the way as it does for
// githubGroupPerson.
func githubGroupUndone(enterprise, organization string) string {
	return `(i.body->>'team_access_at' IS NOT NULL
		AND NOT EXISTS (SELECT 1 FROM identity_group_leavers l WHERE l.organization_id=` + organization + ` AND l.user_id=i.id)
		AND (NOT EXISTS (SELECT 1 FROM enterprise_scim_users u WHERE u.enterprise_id=` + enterprise + ` AND u.linked_user_id=i.id)
		  OR EXISTS (SELECT 1 FROM enterprise_scim_users u WHERE u.enterprise_id=` + enterprise + ` AND u.linked_user_id=i.id AND ` + identityGroupPerson + `)))`
}

// identityGroupPeople is the accounts each group gives access to in the
// enterprise, as (group_id, user_id): by a provisioned identity, or by the
// GitHub account a person verified.
func identityGroupPeople(enterprise string) string {
	return `(SELECT gm.group_id, u.linked_user_id AS user_id FROM identity_group_members gm JOIN enterprise_scim_users u ON u.id=gm.subject AND u.enterprise_id=` + enterprise + ` WHERE ` + identityGroupPerson + `
		UNION ALL SELECT gg.id, i.id FROM identity_groups gg JOIN identity_group_members gm ON gm.group_id=gg.id JOIN github_identities i ON i.body->>'external_id'=gm.subject
		 WHERE gg.source='github' AND ` + githubGroupPerson(enterprise, "gg.organization_id") + `)`
}

const identityGroupMappingColumns = `id, enterprise_id, group_id, organization_id, coalesce(team_id,''), coalesce((SELECT t.name FROM teams t WHERE t.id=m.team_id),''), created_by, created_at`

func (s *PostgresStore) ListIdentityGroupMappings(ctx context.Context, enterpriseID string) ([]domain.IdentityGroupMapping, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT `+identityGroupMappingColumns+` FROM `+identityGroupMappingsInUse+` WHERE enterprise_id=$1 ORDER BY created_at, id`, enterpriseID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (m domain.IdentityGroupMapping, err error) {
		err = row.Scan(&m.ID, &m.EnterpriseID, &m.GroupID, &m.OrganizationID, &m.TeamID, &m.TeamName, &m.CreatedBy, &m.CreatedAt)
		return m, err
	})
}

func nullable(text string) any {
	if text == "" {
		return nil
	}
	return text
}

func (s *PostgresStore) CreateIdentityGroupMapping(ctx context.Context, m domain.IdentityGroupMapping) error {
	if err := s.requireIdentityTx(ctx); err != nil {
		return err
	}
	if domain.ValidateIdentityGroupMappingID(m.ID) != nil || m.CreatedBy == "" || m.CreatedAt.IsZero() {
		return domain.ErrValidation
	}
	_, err := s.db(ctx).Exec(ctx, `INSERT INTO identity_group_mappings (id, enterprise_id, group_id, organization_id, team_id, created_by, created_at) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		m.ID, m.EnterpriseID, m.GroupID, m.OrganizationID, nullable(m.TeamID), m.CreatedBy, m.CreatedAt)
	return mapPGConstraint(err)
}

func (s *PostgresStore) DeleteIdentityGroupMapping(ctx context.Context, enterpriseID, id string) error {
	if err := s.requireIdentityTx(ctx); err != nil {
		return err
	}
	tag, err := s.db(ctx).Exec(ctx, `DELETE FROM identity_group_mappings WHERE enterprise_id=$1 AND id=$2`, enterpriseID, id)
	if err == nil && tag.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	return err
}

func (s *PostgresStore) DropIdentityGroupMappingsOf(ctx context.Context, organizationID string) (int, error) {
	if err := s.requireIdentityTx(ctx); err != nil {
		return 0, err
	}
	var people int
	if err := s.db(ctx).QueryRow(ctx, `WITH gone AS (DELETE FROM identity_group_grants WHERE organization_id=$1 RETURNING user_id, manual_at)
		SELECT count(DISTINCT user_id) FILTER (WHERE manual_at IS NULL) FROM gone`, organizationID).Scan(&people); err != nil {
		return 0, err
	}
	// Nothing is restored in an organization that left.
	if _, err := s.db(ctx).Exec(ctx, `DELETE FROM identity_group_ended e USING identity_group_changes c, enterprise_organizations o
		WHERE o.organization_id=$1 AND c.enterprise_id=o.enterprise_id AND e.change_id=c.id AND e.organization_id=$1`, organizationID); err != nil {
		return 0, err
	}
	if _, err := s.db(ctx).Exec(ctx, `DELETE FROM identity_group_mappings WHERE organization_id=$1`, organizationID); err != nil {
		return 0, err
	}
	// Its GitHub teams are read for the mappings alone.
	if _, err := s.db(ctx).Exec(ctx, `DELETE FROM identity_groups WHERE organization_id=$1 AND source='github'`, organizationID); err != nil {
		return 0, err
	}
	_, err := s.db(ctx).Exec(ctx, `DELETE FROM identity_group_sources WHERE organization_id=$1`, organizationID)
	return people, err
}

func (s *PostgresStore) ForgetIdentityGroupTeam(ctx context.Context, teamID string) error {
	if err := s.requireIdentityTx(ctx); err != nil {
		return err
	}
	// One mapping of a group to the organization is enough: another one goes
	// with the team.
	_, err := s.db(ctx).Exec(ctx, `UPDATE identity_group_mappings m SET team_id=NULL WHERE team_id=$1
		AND NOT EXISTS (SELECT 1 FROM identity_group_mappings o WHERE o.group_id=m.group_id AND o.organization_id=m.organization_id AND o.team_id IS NULL)`, teamID)
	return err
}

// queueIdentityGroupChange records the change, or adds to the one of the
// same group, cause and actor in the last hour, and queues people. query
// answers the accounts; its parameters start at $5.
func (s *PostgresStore) queueIdentityGroupChange(ctx context.Context, c domain.IdentityGroupChange, ends bool, query string, args ...any) (int, error) {
	if err := s.requireIdentityTx(ctx); err != nil {
		return 0, err
	}
	if domain.ValidateIdentityGroupChangeID(c.ID) != nil || c.Actor == "" || c.Account == "" || c.Source == "" || c.CreatedAt.IsZero() {
		return 0, domain.ErrValidation
	}
	var id string
	err := s.db(ctx).QueryRow(ctx, `SELECT id FROM identity_group_changes WHERE enterprise_id=$1 AND group_id=$2 AND cause=$3 AND actor=$4
			AND mapping_id IS NOT DISTINCT FROM $5 AND undo_started_at IS NULL AND undone_at IS NULL AND notified_at IS NULL AND created_at > $6 ORDER BY created_at DESC LIMIT 1`,
		c.EnterpriseID, c.GroupID, string(c.Cause), c.Actor, nullable(c.MappingID), c.CreatedAt.Add(-domain.IdentityGroupChangeWindow)).Scan(&id)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, err
	}
	if id == "" {
		id = c.ID
		if _, err := s.db(ctx).Exec(ctx, `INSERT INTO identity_group_changes (id, enterprise_id, group_id, group_name, mapping_id, cause, actor, account, created_at, changed_at, source) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$9,$10)`,
			id, c.EnterpriseID, c.GroupID, c.GroupName, nullable(c.MappingID), string(c.Cause), c.Actor, c.Account, c.CreatedAt, string(c.Source)); err != nil {
			return 0, mapPGConstraint(err)
		}
	} else if _, err := s.db(ctx).Exec(ctx, `UPDATE identity_group_changes SET changed_at=$2 WHERE id=$1`, id, c.CreatedAt); err != nil {
		return 0, err
	}
	tag, err := s.db(ctx).Exec(ctx, `INSERT INTO identity_group_pending (enterprise_id, user_id, change_id, ends, queued_at)
		SELECT $1, people.user_id, $2, $3::boolean, $4::timestamptz FROM (`+query+`) AS people(user_id)
		ON CONFLICT (enterprise_id, user_id, change_id) DO UPDATE SET ends=identity_group_pending.ends OR excluded.ends`,
		append([]any{c.EnterpriseID, id, ends, c.CreatedAt}, args...)...)
	if err != nil {
		return 0, mapPGConstraint(err)
	}
	if tag.RowsAffected() == 0 && id == c.ID {
		// Nobody is concerned: nothing to list.
		_, err = s.db(ctx).Exec(ctx, `DELETE FROM identity_group_changes WHERE id=$1`, id)
	}
	return int(tag.RowsAffected()), err
}

func (s *PostgresStore) QueueIdentityGroupChange(ctx context.Context, c domain.IdentityGroupChange, subjects []string, ends bool) (int, error) {
	var mapped bool
	if err := s.db(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM `+identityGroupMappingsInUse+` WHERE enterprise_id=$1 AND group_id=$2)`, c.EnterpriseID, c.GroupID).Scan(&mapped); err != nil || !mapped {
		return 0, err
	}
	if subjects == nil {
		return s.queueIdentityGroupChange(ctx, c, ends, `SELECT u.linked_user_id FROM identity_group_members gm JOIN enterprise_scim_users u ON u.id=gm.subject AND u.enterprise_id=$1
			WHERE gm.group_id=$5 AND u.active AND u.linked_user_id IS NOT NULL
			UNION SELECT i.id FROM identity_groups g JOIN identity_group_members gm ON gm.group_id=g.id JOIN github_identities i ON i.body->>'external_id'=gm.subject WHERE g.id=$5 AND g.source='github'`, c.GroupID)
	}
	return s.queueIdentityGroupChange(ctx, c, ends, `SELECT linked_user_id FROM enterprise_scim_users
		WHERE enterprise_id=$1 AND id=ANY($5::text[]) AND active AND linked_user_id IS NOT NULL
		UNION SELECT i.id FROM github_identities i WHERE i.body->>'external_id'=ANY($5::text[]) AND EXISTS (SELECT 1 FROM identity_groups WHERE id=$6 AND source='github')`, subjects, c.GroupID)
}

func (s *PostgresStore) QueueIdentityGroupPerson(ctx context.Context, c domain.IdentityGroupChange, userID string, ends bool) (int, error) {
	return s.queueIdentityGroupChange(ctx, c, ends, `SELECT u.linked_user_id FROM enterprise_scim_users u WHERE u.enterprise_id=$1 AND u.linked_user_id=$5 AND u.active
		AND EXISTS (SELECT 1 FROM identity_group_members gm JOIN `+identityGroupMappingsInUse+` ON m.group_id=gm.group_id WHERE gm.subject=u.id AND m.enterprise_id=$1)
		UNION SELECT i.id FROM github_identities i WHERE i.id=$5
		AND EXISTS (SELECT 1 FROM identity_group_members gm JOIN identity_groups g ON g.id=gm.group_id AND g.source='github' JOIN `+identityGroupMappingsInUse+` ON m.group_id=g.id WHERE gm.subject=i.body->>'external_id' AND m.enterprise_id=$1)
		UNION SELECT user_id FROM identity_group_grants WHERE enterprise_id=$1 AND user_id=$5`, userID)
}

func (s *PostgresStore) QueueIdentityGroupOrganization(ctx context.Context, c domain.IdentityGroupChange, organizationID string) (int, error) {
	return s.queueIdentityGroupChange(ctx, c, true, `SELECT user_id FROM identity_group_grants WHERE enterprise_id=$1 AND organization_id=$5
		UNION SELECT p.user_id FROM `+identityGroupMappingsInUse+` JOIN `+identityGroupPeople("$1")+` p ON p.group_id=m.group_id
			WHERE m.enterprise_id=$1 AND m.organization_id=$5`, organizationID)
}

func (s *PostgresStore) IdentityGroupEnterprisesOf(ctx context.Context, userID string) ([]string, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT enterprise_id FROM identity_group_grants WHERE user_id=$1
		UNION SELECT m.enterprise_id FROM github_identities i JOIN identity_group_members gm ON gm.subject=i.body->>'external_id' JOIN identity_groups g ON g.id=gm.group_id AND g.source='github'
			JOIN `+identityGroupMappingsInUse+` ON m.group_id=g.id WHERE i.id=$1 ORDER BY 1`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (s *PostgresStore) StepIdentityGroups(ctx context.Context, enterpriseID string, limit int, now time.Time) (domain.IdentityGroupStepResult, error) {
	var out domain.IdentityGroupStepResult
	if err := s.requireIdentityTx(ctx); err != nil {
		return out, err
	}
	now = now.UTC().Truncate(time.Microsecond)
	// Everything queued for the picked people is settled at once, because a
	// step looks at the groups as they are now. What ends is put down to the
	// newest change that could end it, what is given to the newest other.
	rows, err := s.db(ctx).Query(ctx, `SELECT user_id FROM identity_group_pending WHERE enterprise_id=$1
		GROUP BY user_id ORDER BY bool_or(ends) DESC, min(queued_at), user_id LIMIT $2`, enterpriseID, limit)
	if err != nil {
		return out, err
	}
	picked, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(picked) == 0 {
		return out, err
	}
	rows, err = s.db(ctx).Query(ctx, `WITH taken AS (DELETE FROM identity_group_pending WHERE enterprise_id=$1 AND user_id=ANY($2::text[]) RETURNING user_id, change_id, ends, queued_at)
		SELECT user_id, (array_agg(change_id ORDER BY ends DESC, queued_at DESC, change_id))[1], (array_agg(change_id ORDER BY ends, queued_at DESC, change_id))[1]
		  FROM taken GROUP BY user_id ORDER BY user_id`, enterpriseID, picked)
	if err != nil {
		return out, err
	}
	var users, ending, giving []string
	var user, end, give string
	if _, err = pgx.ForEachRow(rows, []any{&user, &end, &give}, func() error {
		users, ending, giving = append(users, user), append(ending, end), append(giving, give)
		return nil
	}); err != nil {
		return out, err
	}
	desired, err := s.desiredIdentityGroupAccess(ctx, enterpriseID, users)
	if err != nil {
		return out, err
	}
	endBy, giveBy := map[string]string{}, map[string]string{}
	for i, user := range users {
		endBy[user], giveBy[user] = ending[i], giving[i]
	}
	if out.Ended, err = s.endIdentityGroupAccess(ctx, enterpriseID, users, desired, endBy, now); err != nil {
		return out, err
	}
	if out.Given, err = s.giveIdentityGroupAccess(ctx, enterpriseID, desired, giveBy, now); err != nil {
		return out, err
	}
	err = s.db(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM identity_group_pending WHERE enterprise_id=$1)`, enterpriseID).Scan(&out.More)
	return out, err
}

// identityGroupKey names a membership: team "" is the organization's.
type identityGroupKey struct{ organization, team, user string }

func groupKey(a domain.IdentityGroupAccess) identityGroupKey {
	return identityGroupKey{a.OrganizationID, a.TeamID, a.UserID}
}

// desiredIdentityGroupAccess is what the mapped groups give the accounts
// now: the organization of each mapping, and its team, each by the first
// mapping that gives it, for whom identityGroupPerson and githubGroupPerson say.
func (s *PostgresStore) desiredIdentityGroupAccess(ctx context.Context, enterpriseID string, users []string) (map[identityGroupKey]domain.IdentityGroupAccess, error) {
	type mapped struct{ mapping, organization, team, name, source string }
	of := map[string][]mapped{}
	rows, err := s.db(ctx).Query(ctx, `SELECT m.group_id, m.id, m.organization_id, coalesce(m.team_id,''), g.display_name, g.source
		FROM `+identityGroupMappingsInUse+` JOIN identity_groups g ON g.id=m.group_id WHERE m.enterprise_id=$1 ORDER BY m.created_at, m.id`, enterpriseID)
	if err != nil {
		return nil, err
	}
	var group string
	var groups, github []string
	var m mapped
	if _, err = pgx.ForEachRow(rows, []any{&group, &m.mapping, &m.organization, &m.team, &m.name, &m.source}, func() error {
		if of[group] == nil {
			groups = append(groups, group)
			if m.source == string(domain.IdentityGroupGitHub) {
				github = append(github, group)
			}
		}
		of[group] = append(of[group], m)
		return nil
	}); err != nil {
		return nil, err
	}
	// The identities first, then their groups by the members' primary key.
	accounts := map[string]string{}
	var subjects []string
	rows, err = s.db(ctx).Query(ctx, `SELECT u.id, u.linked_user_id FROM enterprise_scim_users u WHERE u.enterprise_id=$1 AND u.linked_user_id=ANY($2::text[]) AND `+identityGroupPerson, enterpriseID, users)
	if err != nil {
		return nil, err
	}
	var subject, user string
	if _, err = pgx.ForEachRow(rows, []any{&subject, &user}, func() error {
		accounts[subject], subjects = user, append(subjects, subject)
		return nil
	}); err != nil {
		return nil, err
	}
	in := map[string][]string{}
	rows, err = s.db(ctx).Query(ctx, `SELECT group_id, subject FROM identity_group_members WHERE subject=ANY($1::text[]) AND group_id=ANY($2::text[])`, subjects, groups)
	if err != nil {
		return nil, err
	}
	if _, err = pgx.ForEachRow(rows, []any{&group, &subject}, func() error {
		in[group] = append(in[group], accounts[subject])
		return nil
	}); err != nil {
		return nil, err
	}
	if len(github) > 0 {
		rows, err = s.db(ctx).Query(ctx, `SELECT g.id, i.id FROM github_identities i JOIN identity_group_members gm ON gm.subject=i.body->>'external_id'
			JOIN identity_groups g ON g.id=gm.group_id WHERE i.id=ANY($2::text[]) AND g.id=ANY($3::text[]) AND `+githubGroupPerson("$1", "g.organization_id"), enterpriseID, users, github)
		if err != nil {
			return nil, err
		}
		if _, err = pgx.ForEachRow(rows, []any{&group, &user}, func() error {
			in[group] = append(in[group], user)
			return nil
		}); err != nil {
			return nil, err
		}
	}
	desired := map[identityGroupKey]domain.IdentityGroupAccess{}
	for _, group := range groups {
		for _, m := range of[group] {
			for _, user := range in[group] {
				a := domain.IdentityGroupAccess{UserID: user, OrganizationID: m.organization, GroupID: group, GroupName: m.name, Source: domain.IdentityGroupSource(m.source), MappingID: m.mapping}
				for _, team := range []string{"", m.team} {
					a.TeamID = team
					if _, held := desired[groupKey(a)]; !held {
						desired[groupKey(a)] = a
					}
				}
			}
		}
	}
	return desired, nil
}

// identityGroupArrays splits memberships into parameter arrays.
func identityGroupArrays(of []domain.IdentityGroupAccess) (organizations, teams, users []string) {
	organizations, teams, users = make([]string, len(of)), make([]string, len(of)), make([]string, len(of))
	for i, a := range of {
		organizations[i], teams[i], users[i] = a.OrganizationID, a.TeamID, a.UserID
	}
	return organizations, teams, users
}

func sortIdentityGroupAccess(of []domain.IdentityGroupAccess) {
	slices.SortFunc(of, func(a, b domain.IdentityGroupAccess) int {
		return cmp.Or(cmp.Compare(a.OrganizationID, b.OrganizationID), cmp.Compare(a.UserID, b.UserID), cmp.Compare(a.TeamID, b.TeamID))
	})
}

// endIdentityGroupAccess ends the recorded memberships that no group gives
// any more, and lists those whose role was changed by hand.
func (s *PostgresStore) endIdentityGroupAccess(ctx context.Context, enterpriseID string, users []string, desired map[identityGroupKey]domain.IdentityGroupAccess, by map[string]string, now time.Time) ([]domain.IdentityGroupAccess, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT g.organization_id, coalesce(g.team_id,''), g.user_id, g.manual_at IS NOT NULL, g.left_at IS NOT NULL, g.restored_at IS NOT NULL,
			CASE WHEN g.team_id IS NULL THEN (SELECT role FROM organization_memberships m WHERE m.organization_id=g.organization_id AND m.user_id=g.user_id)
			     ELSE (SELECT role FROM team_memberships m WHERE m.team_id=g.team_id AND m.user_id=g.user_id) END
		FROM identity_group_grants g WHERE g.enterprise_id=$1 AND g.user_id=ANY($2::text[])`, enterpriseID, users)
	if err != nil {
		return nil, err
	}
	var ended, left, back []domain.IdentityGroupAccess
	recorded, kept := map[identityGroupKey]bool{}, map[identityGroupKey]bool{}
	leaving := map[identityGroupKey]bool{}
	var a domain.IdentityGroupAccess
	var manual, listed, restored bool
	var role string
	if _, err = pgx.ForEachRow(rows, []any{&a.OrganizationID, &a.TeamID, &a.UserID, &manual, &listed, &restored, &role}, func() error {
		_, held := desired[groupKey(a)]
		a.ChangeID = by[a.UserID]
		// A role that is not the one a group gives was changed by hand,
		// whichever way that happened.
		manual = manual || role != "member"
		switch {
		case held && (restored || manual && listed):
			// The group gives it again: it manages what an undo restored,
			// and nobody stayed behind.
			back = append(back, a)
			recorded[groupKey(a)] = !manual
		case restored:
			// No group gives it, and an undo keeps it.
			kept[groupKey(a)] = true
		case manual && !held && !listed:
			left = append(left, a)
		case !manual:
			recorded[groupKey(a)] = true
			if !held {
				ended = append(ended, a)
				if a.TeamID == "" {
					leaving[groupKey(a)] = true
				}
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if len(back) > 0 {
		organizations, teams, people := identityGroupArrays(back)
		if _, err = s.db(ctx).Exec(ctx, `UPDATE identity_group_grants g SET left_at=NULL, left_group=NULL, restored_at=NULL FROM unnest($1::text[], $2::text[], $3::text[]) AS r(o, t, u)
			WHERE g.organization_id=r.o AND g.user_id=r.u AND coalesce(g.team_id,'')=r.t`, organizations, teams, people); err != nil {
			return nil, err
		}
	}
	if len(left) > 0 {
		organizations, teams, people := identityGroupArrays(left)
		if _, err = s.db(ctx).Exec(ctx, `UPDATE identity_group_grants g SET manual_at=coalesce(g.manual_at, $5), left_at=$5, left_group=c.group_name
			FROM unnest($1::text[], $2::text[], $3::text[], $4::text[]) AS r(o, t, u, change) JOIN identity_group_changes c ON c.id=r.change
			WHERE g.organization_id=r.o AND g.user_id=r.u AND coalesce(g.team_id,'')=r.t`, organizations, teams, people, changesOf(left), now); err != nil {
			return nil, err
		}
	}
	if len(ended) == 0 {
		return nil, nil
	}
	// A team's membership ends with its organization's, whoever gave it.
	if len(leaving) > 0 {
		rows, err = s.db(ctx).Query(ctx, `SELECT organization_id, team_id, user_id FROM team_memberships WHERE user_id=ANY($1::text[])`, users)
		if err != nil {
			return nil, err
		}
		var a domain.IdentityGroupAccess
		if _, err = pgx.ForEachRow(rows, []any{&a.OrganizationID, &a.TeamID, &a.UserID}, func() error {
			if leaving[identityGroupKey{a.OrganizationID, "", a.UserID}] && !recorded[groupKey(a)] {
				a.ByHand, a.ChangeID = !kept[groupKey(a)], by[a.UserID]
				ended = append(ended, a)
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	changes, err := s.identityGroupChangesOf(ctx, ended)
	if err != nil {
		return nil, err
	}
	var organizations, teams []domain.IdentityGroupAccess
	counts := map[string]map[string]bool{}
	for i := range ended {
		c := changes[ended[i].ChangeID]
		ended[i].GroupID, ended[i].GroupName, ended[i].MappingID = c.GroupID, c.GroupName, c.MappingID
		if ended[i].TeamID == "" {
			organizations = append(organizations, ended[i])
		} else {
			teams = append(teams, ended[i])
		}
		if counts[c.ID] == nil {
			counts[c.ID] = map[string]bool{}
		}
		counts[c.ID][ended[i].UserID] = true
	}
	sortIdentityGroupAccess(ended)
	os, ts, us := identityGroupArrays(ended)
	hand := make([]bool, len(ended))
	for i, a := range ended {
		hand[i] = a.ByHand
	}
	if _, err = s.db(ctx).Exec(ctx, `INSERT INTO identity_group_ended (change_id, organization_id, team_id, user_id, by_hand, ended_at)
		SELECT c, o, nullif(t,''), u, h, $6 FROM unnest($1::text[], $2::text[], $3::text[], $4::text[], $5::boolean[]) AS r(c, o, t, u, h)
		ON CONFLICT (change_id, organization_id, user_id, (coalesce(team_id,''))) DO UPDATE SET by_hand=excluded.by_hand, ended_at=excluded.ended_at`, changesOf(ended), os, ts, us, hand, now); err != nil {
		return nil, mapPGConstraint(err)
	}
	if len(teams) > 0 {
		_, ts, us = identityGroupArrays(teams)
		if _, err = s.db(ctx).Exec(ctx, `DELETE FROM team_memberships m USING unnest($1::text[], $2::text[]) AS gone(t, u) WHERE m.team_id=gone.t AND m.user_id=gone.u`, ts, us); err != nil {
			return nil, mapPGConstraint(err)
		}
	}
	if len(organizations) > 0 {
		os, _, us = identityGroupArrays(organizations)
		if _, err = s.db(ctx).Exec(ctx, `DELETE FROM organization_memberships m USING unnest($1::text[], $2::text[]) AS gone(o, u) WHERE m.organization_id=gone.o AND m.user_id=gone.u AND m.role='member'`, os, us); err != nil {
			return nil, mapPGConstraint(err)
		}
	}
	return ended, s.countIdentityGroupPeople(ctx, "ended", counts, now)
}

func changesOf(of []domain.IdentityGroupAccess) []string {
	ids := make([]string, len(of))
	for i, a := range of {
		ids[i] = a.ChangeID
	}
	return ids
}

func (s *PostgresStore) identityGroupChangesOf(ctx context.Context, of []domain.IdentityGroupAccess) (map[string]domain.IdentityGroupChange, error) {
	ids := changesOf(of)
	slices.Sort(ids)
	rows, err := s.db(ctx).Query(ctx, `SELECT `+identityGroupChangeColumns+` FROM identity_group_changes WHERE id=ANY($1::text[])`, slices.Compact(ids))
	if err != nil {
		return nil, err
	}
	changes := map[string]domain.IdentityGroupChange{}
	for rows.Next() {
		c, err := scanIdentityGroupChange(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		changes[c.ID] = c
	}
	return changes, rows.Err()
}

// giveIdentityGroupAccess adds the memberships the groups give and that are
// missing, the organizations' first: a team's needs its organization's.
func (s *PostgresStore) giveIdentityGroupAccess(ctx context.Context, enterpriseID string, desired map[identityGroupKey]domain.IdentityGroupAccess, by map[string]string, now time.Time) ([]domain.IdentityGroupAccess, error) {
	var organizations, teams, given []domain.IdentityGroupAccess
	for _, a := range desired {
		if a.TeamID == "" {
			organizations = append(organizations, a)
		} else {
			teams = append(teams, a)
		}
	}
	counts := map[string]map[string]bool{}
	for _, one := range []struct {
		of     []domain.IdentityGroupAccess
		insert string
	}{
		{organizations, `INSERT INTO organization_memberships (organization_id, user_id, role, created_at) SELECT o, u, 'member', $4 FROM unnest($1::text[], $2::text[], $3::text[]) AS r(o, t, u)
			ON CONFLICT DO NOTHING RETURNING organization_id, ''::text, user_id`},
		{teams, `INSERT INTO team_memberships (team_id, organization_id, user_id, role, created_at) SELECT t, o, u, 'member', $4 FROM unnest($1::text[], $2::text[], $3::text[]) AS r(o, t, u)
			ON CONFLICT DO NOTHING RETURNING organization_id, team_id, user_id`},
	} {
		if len(one.of) == 0 {
			continue
		}
		sortIdentityGroupAccess(one.of)
		os, ts, us := identityGroupArrays(one.of)
		rows, err := s.db(ctx).Query(ctx, one.insert, os, ts, us, now)
		if err != nil {
			return nil, err
		}
		var added []domain.IdentityGroupAccess
		var k identityGroupKey
		if _, err = pgx.ForEachRow(rows, []any{&k.organization, &k.team, &k.user}, func() error {
			a := desired[k]
			a.ChangeID = by[a.UserID]
			added = append(added, a)
			if counts[a.ChangeID] == nil {
				counts[a.ChangeID] = map[string]bool{}
			}
			counts[a.ChangeID][a.UserID] = true
			return nil
		}); err != nil {
			return nil, mapPGConstraint(err)
		}
		if len(added) == 0 {
			continue
		}
		os, ts, us = identityGroupArrays(added)
		if _, err = s.db(ctx).Exec(ctx, `INSERT INTO identity_group_grants (enterprise_id, organization_id, team_id, user_id, given_at)
			SELECT $1, o, nullif(t,''), u, $5 FROM unnest($2::text[], $3::text[], $4::text[]) AS r(o, t, u)`, enterpriseID, os, ts, us, now); err != nil {
			return nil, mapPGConstraint(err)
		}
		given = append(given, added...)
	}
	return given, s.countIdentityGroupPeople(ctx, "given", counts, now)
}

func (s *PostgresStore) countIdentityGroupPeople(ctx context.Context, column string, people map[string]map[string]bool, now time.Time) error {
	for change, users := range people {
		if _, err := s.db(ctx).Exec(ctx, `UPDATE identity_group_changes SET `+column+`=`+column+`+$2, changed_at=$3 WHERE id=$1`, change, len(users), now); err != nil {
			return err
		}
	}
	return nil
}

func (s *PostgresStore) PendingIdentityGroupEnterprises(ctx context.Context, limit int) ([]string, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT enterprise_id FROM identity_group_pending GROUP BY enterprise_id ORDER BY min(queued_at), enterprise_id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (s *PostgresStore) GroupManaging(ctx context.Context, organizationID, teamID, userID string) (string, domain.IdentityGroupSource, error) {
	var name string
	var source domain.IdentityGroupSource
	err := s.db(ctx).QueryRow(ctx, `SELECT g.display_name, g.source FROM identity_group_mappings m JOIN identity_groups g ON g.id=m.group_id
		JOIN LATERAL `+identityGroupPeople("m.enterprise_id")+` p ON p.group_id=g.id
		WHERE m.organization_id=$1 AND ($2='' OR m.team_id=$2) AND p.user_id=$3 ORDER BY g.source='github', m.created_at, m.id LIMIT 1`, organizationID, teamID, userID).Scan(&name, &source)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	return name, source, err
}

func (s *PostgresStore) PreviewIdentityGroupMapping(ctx context.Context, m domain.IdentityGroupMapping) (domain.IdentityGroupPreview, error) {
	var p domain.IdentityGroupPreview
	err := s.db(ctx).QueryRow(ctx, `SELECT count(*) FILTER (WHERE NOT member), count(*) FILTER (WHERE member), (SELECT count(*) FROM identity_group_members WHERE group_id=$2)-count(*)
		FROM (SELECT EXISTS (SELECT 1 FROM organization_memberships o WHERE o.organization_id=$3 AND o.user_id=p.user_id) AS member
		        FROM `+identityGroupPeople("$1")+` p WHERE p.group_id=$2) people`,
		m.EnterpriseID, m.GroupID, m.OrganizationID).Scan(&p.Joining, &p.Members, &p.Waiting)
	return p, err
}

func (s *PostgresStore) PreviewIdentityGroupUnmapping(ctx context.Context, m domain.IdentityGroupMapping) (domain.IdentityGroupPreview, error) {
	var p domain.IdentityGroupPreview
	err := s.db(ctx).QueryRow(ctx, `WITH others AS (
			SELECT DISTINCT o.team_id, p.user_id FROM identity_group_mappings o JOIN `+identityGroupPeople("$1")+` p ON p.group_id=o.group_id
			 WHERE o.enterprise_id=$1 AND o.organization_id=$3 AND o.id<>$2),
		held AS (SELECT g.team_id, g.user_id FROM identity_group_grants g WHERE g.enterprise_id=$1 AND g.organization_id=$3 AND g.manual_at IS NULL
			AND g.user_id IN (SELECT p.user_id FROM `+identityGroupPeople("$1")+` p WHERE p.group_id=$4)),
		losing AS (SELECT user_id FROM held WHERE team_id IS NULL AND user_id NOT IN (SELECT user_id FROM others)
			AND EXISTS (SELECT 1 FROM organization_memberships om WHERE om.organization_id=$3 AND om.user_id=held.user_id AND om.role='member'))
		SELECT (SELECT count(*) FROM losing),
			(SELECT count(*) FROM held WHERE team_id=$5 AND user_id NOT IN (SELECT user_id FROM losing) AND NOT EXISTS (SELECT 1 FROM others o WHERE o.team_id=held.team_id AND o.user_id=held.user_id)),
			(SELECT count(*) FROM team_memberships t JOIN losing USING (user_id) WHERE t.organization_id=$3
				AND NOT EXISTS (SELECT 1 FROM identity_group_grants g WHERE g.team_id=t.team_id AND g.user_id=t.user_id AND g.manual_at IS NULL))`,
		m.EnterpriseID, m.ID, m.OrganizationID, m.GroupID, nullable(m.TeamID)).Scan(&p.Losing, &p.LosingTeam, &p.TeamsByHand)
	return p, err
}

const identityGroupChangeColumns = `id, enterprise_id, group_id, group_name, coalesce(mapping_id,''), source, cause, actor, account, created_at, given, ended,
	EXISTS (SELECT 1 FROM identity_group_pending p WHERE p.change_id=identity_group_changes.id), undo_started_at, undo_total, undo_left, undone_at, coalesce(undone_by,'')`

func scanIdentityGroupChange(row pgx.Row) (c domain.IdentityGroupChange, err error) {
	err = row.Scan(&c.ID, &c.EnterpriseID, &c.GroupID, &c.GroupName, &c.MappingID, &c.Source, &c.Cause, &c.Actor, &c.Account, &c.CreatedAt, &c.Given, &c.Ended, &c.Pending, &c.UndoStartedAt, &c.UndoTotal, &c.UndoLeft, &c.UndoneAt, &c.UndoneBy)
	if errors.Is(err, pgx.ErrNoRows) {
		err = domain.ErrNotFound
	}
	return c, err
}

func (s *PostgresStore) ListIdentityGroupChanges(ctx context.Context, enterpriseID string, limit int) ([]domain.IdentityGroupChange, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT `+identityGroupChangeColumns+` FROM identity_group_changes WHERE enterprise_id=$1 AND given+ended>0 ORDER BY created_at DESC, id LIMIT $2`, enterpriseID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.IdentityGroupChange, error) { return scanIdentityGroupChange(row) })
}

func (s *PostgresStore) GetIdentityGroupChange(ctx context.Context, enterpriseID, id string) (domain.IdentityGroupChange, error) {
	return scanIdentityGroupChange(s.db(ctx).QueryRow(ctx, `SELECT `+identityGroupChangeColumns+` FROM identity_group_changes WHERE enterprise_id=$1 AND id=$2`, enterpriseID, id))
}

func (s *PostgresStore) RestoreIdentityGroupChange(ctx context.Context, change domain.IdentityGroupChange, owner string, limit int, now time.Time) (domain.IdentityGroupRestored, []domain.IdentityGroupAccess, error) {
	var out domain.IdentityGroupRestored
	if err := s.requireIdentityTx(ctx); err != nil {
		return out, nil, err
	}
	// People still waiting would lose access after the undo, for good.
	if change.Pending {
		return out, nil, fmt.Errorf("%w: the change is still taking effect; try again in a minute", domain.ErrConflict)
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT organization_id FROM organization_memberships WHERE user_id=$1 AND role='owner' ORDER BY organization_id`, owner)
	if err != nil {
		return out, nil, err
	}
	owned, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return out, nil, err
	}
	var restored []domain.IdentityGroupAccess
	var settledOrgs, settledTeams, settledUsers []string
	var a domain.IdentityGroupAccess
	var state string
	settle := func() error {
		settledOrgs, settledTeams, settledUsers = append(settledOrgs, a.OrganizationID), append(settledTeams, a.TeamID), append(settledUsers, a.UserID)
		switch state {
		case "gone":
			out.Gone++
		case "deactivated":
			out.Deactivated++
		case "already":
			out.Already++
		default:
			a.GroupID, a.GroupName, a.MappingID, a.ChangeID = change.GroupID, change.GroupName, change.MappingID, change.ID
			restored = append(restored, a)
		}
		return nil
	}
	// In the order of the index, so that a step reads only its own rows: a
	// person's organization comes before their teams there. A row leaves the
	// list when it is settled; what this owner does not own stays for an
	// owner who does.
	for _, organization := range owned {
		if len(settledUsers) == limit {
			break
		}
		rows, err := s.db(ctx).Query(ctx, `SELECT e.user_id, e.organization_id, coalesce(e.team_id,''), e.by_hand, CASE
				WHEN NOT EXISTS (SELECT 1 FROM organizations o JOIN enterprise_organizations eo ON eo.organization_id=o.id WHERE o.id=e.organization_id AND o.deleted_at IS NULL AND eo.enterprise_id=$2)
				  OR e.team_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM teams t WHERE t.id=e.team_id AND t.organization_id=e.organization_id) THEN 'gone'
				WHEN $5 AND NOT EXISTS (SELECT 1 FROM github_identities i WHERE i.id=e.user_id AND `+githubGroupUndone("$2", "e.organization_id")+`)
				  OR NOT $5 AND NOT EXISTS (SELECT 1 FROM enterprise_memberships m WHERE m.enterprise_id=$2 AND m.user_id=e.user_id)
				  OR EXISTS (SELECT 1 FROM enterprise_scim_users u WHERE u.enterprise_id=$2 AND u.linked_user_id=e.user_id AND NOT u.active) THEN 'deactivated'
				WHEN e.team_id IS NULL AND EXISTS (SELECT 1 FROM organization_memberships m WHERE m.organization_id=e.organization_id AND m.user_id=e.user_id)
				  OR EXISTS (SELECT 1 FROM team_memberships m WHERE m.team_id=e.team_id AND m.user_id=e.user_id) THEN 'already'
				ELSE 'restore' END
			FROM identity_group_ended e WHERE e.change_id=$1 AND e.organization_id=$3
			ORDER BY e.user_id, coalesce(e.team_id,'') LIMIT $4`, change.ID, change.EnterpriseID, organization, limit-len(settledUsers), change.Source == domain.IdentityGroupGitHub)
		if err != nil {
			return out, nil, err
		}
		if _, err = pgx.ForEachRow(rows, []any{&a.UserID, &a.OrganizationID, &a.TeamID, &a.ByHand, &state}, settle); err != nil {
			return out, nil, err
		}
	}
	if change.UndoStartedAt == nil && len(settledUsers) > 0 {
		if err := s.db(ctx).QueryRow(ctx, `UPDATE identity_group_changes c SET undo_started_at=$2, undo_total=n.count, undo_left=n.count
			FROM (SELECT count(*) FROM identity_group_ended WHERE change_id=$1) n WHERE c.id=$1 RETURNING undo_total, undo_left`, change.ID, now).Scan(&change.UndoTotal, &change.UndoLeft); err != nil {
			return out, nil, err
		}
	}
	var orgs, orgUsers, teams, teamOrgs, teamUsers []string
	for _, r := range restored {
		if r.TeamID == "" {
			orgs, orgUsers = append(orgs, r.OrganizationID), append(orgUsers, r.UserID)
			out.Organizations++
		} else {
			teams, teamOrgs, teamUsers = append(teams, r.TeamID), append(teamOrgs, r.OrganizationID), append(teamUsers, r.UserID)
		}
	}
	if _, err = s.db(ctx).Exec(ctx, `INSERT INTO organization_memberships (organization_id, user_id, role, created_at) SELECT o, u, 'member', $3 FROM unnest($1::text[], $2::text[]) AS r(o, u) ON CONFLICT DO NOTHING`, orgs, orgUsers, now); err != nil {
		return out, nil, mapPGConstraint(err)
	}
	// A person who has left the organization otherwise does not come back to
	// a team of it.
	tag, err := s.db(ctx).Exec(ctx, `INSERT INTO team_memberships (team_id, organization_id, user_id, role, created_at) SELECT r.t, r.o, r.u, 'member', $4 FROM unnest($1::text[], $2::text[], $3::text[]) AS r(t, o, u)
		JOIN organization_memberships m ON m.organization_id=r.o AND m.user_id=r.u ON CONFLICT DO NOTHING`, teams, teamOrgs, teamUsers, now)
	if err != nil {
		return out, nil, mapPGConstraint(err)
	}
	out.Teams = int(tag.RowsAffected())
	// What a group had given is marked: no group ends it while none gives it,
	// and the first that gives it again manages it again.
	var given []domain.IdentityGroupAccess
	for _, r := range restored {
		if !r.ByHand {
			given = append(given, r)
		}
	}
	os, ts, us := identityGroupArrays(given)
	if _, err = s.db(ctx).Exec(ctx, `INSERT INTO identity_group_grants (enterprise_id, organization_id, team_id, user_id, given_at, restored_at)
		SELECT $1, r.o, nullif(r.t,''), r.u, $5, $5 FROM unnest($2::text[], $3::text[], $4::text[]) AS r(o, t, u)
		 WHERE CASE WHEN r.t='' THEN EXISTS (SELECT 1 FROM organization_memberships m WHERE m.organization_id=r.o AND m.user_id=r.u)
		            ELSE EXISTS (SELECT 1 FROM team_memberships m WHERE m.team_id=r.t AND m.user_id=r.u) END ON CONFLICT DO NOTHING`, change.EnterpriseID, os, ts, us, now); err != nil {
		return out, nil, mapPGConstraint(err)
	}
	if change.Source == domain.IdentityGroupGitHub {
		// A team can hold a person whom only the SCIM token kept out. From now
		// on it manages them, and they do not stay when they leave it.
		desired, err := s.desiredIdentityGroupAccess(ctx, change.EnterpriseID, us)
		if err != nil {
			return out, nil, err
		}
		os, ts, us = identityGroupArrays(slices.DeleteFunc(given, func(a domain.IdentityGroupAccess) bool {
			_, held := desired[groupKey(a)]
			return !held
		}))
		if _, err = s.db(ctx).Exec(ctx, `UPDATE identity_group_grants g SET restored_at=NULL FROM unnest($1::text[], $2::text[], $3::text[]) AS r(o, t, u)
			WHERE g.organization_id=r.o AND g.user_id=r.u AND coalesce(g.team_id,'')=r.t`, os, ts, us); err != nil {
			return out, nil, err
		}
	}
	if _, err = s.db(ctx).Exec(ctx, `DELETE FROM identity_group_ended e USING unnest($2::text[], $3::text[], $4::text[]) AS r(o, t, u)
		WHERE e.change_id=$1 AND e.organization_id=r.o AND coalesce(e.team_id,'')=r.t AND e.user_id=r.u`, change.ID, settledOrgs, settledTeams, settledUsers); err != nil {
		return out, nil, err
	}
	// Whether a full step was the last one, the next one finds out. The end
	// counts what is left: an account's deletion takes its rows along.
	out.More = len(settledUsers) == limit
	out.Total, out.Left = change.UndoTotal, max(0, change.UndoLeft-len(settledUsers))
	if !out.More {
		if err = s.db(ctx).QueryRow(ctx, `SELECT count(*) FROM identity_group_ended e JOIN organizations o ON o.id=e.organization_id AND o.deleted_at IS NULL WHERE e.change_id=$1`, change.ID).Scan(&out.NotOwned); err != nil {
			return out, nil, err
		}
		out.Left = out.NotOwned
	}
	done := !out.More && out.NotOwned == 0
	_, err = s.db(ctx).Exec(ctx, `UPDATE identity_group_changes SET undo_left=$2, undone_at=CASE WHEN $3 THEN $4::timestamptz END, undone_by=CASE WHEN $3 THEN $5::text END WHERE id=$1`, change.ID, out.Left, done, now, owner)
	return out, restored, err
}

func (s *PostgresStore) ListIdentityGroupStays(ctx context.Context, enterpriseID string, limit int) ([]domain.IdentityGroupStay, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT g.organization_id, coalesce(g.team_id,''), coalesce((SELECT name FROM teams WHERE id=g.team_id),''), g.user_id, coalesce(t.role, o.role), coalesce(g.left_group,''), g.left_at
		FROM identity_group_grants g JOIN organization_memberships o ON o.organization_id=g.organization_id AND o.user_id=g.user_id
		LEFT JOIN team_memberships t ON t.team_id=g.team_id AND t.user_id=g.user_id
		WHERE g.enterprise_id=$1 AND g.left_at IS NOT NULL ORDER BY g.left_at DESC, g.organization_id, g.user_id, g.team_id LIMIT $2`, enterpriseID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (v domain.IdentityGroupStay, err error) {
		err = row.Scan(&v.OrganizationID, &v.TeamID, &v.TeamName, &v.UserID, &v.Role, &v.GroupName, &v.LeftAt)
		return v, err
	})
}

func (s *PostgresStore) KeepIdentityGroupStay(ctx context.Context, enterpriseID, organizationID, teamID, userID string) error {
	if err := s.requireIdentityTx(ctx); err != nil {
		return err
	}
	tag, err := s.db(ctx).Exec(ctx, `DELETE FROM identity_group_grants WHERE enterprise_id=$1 AND organization_id=$2 AND coalesce(team_id,'')=$3 AND user_id=$4 AND left_at IS NOT NULL`, enterpriseID, organizationID, teamID, userID)
	if err == nil && tag.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	return err
}

func (s *PostgresStore) ClaimIdentityGroupNotice(ctx context.Context, atLeast int, now time.Time) (domain.IdentityGroupChange, bool, error) {
	c, err := scanIdentityGroupChange(s.db(ctx).QueryRow(ctx, `UPDATE identity_group_changes SET notified_at=$2 WHERE notified_at IS NULL AND id=(SELECT c.id FROM identity_group_changes c
			WHERE c.notified_at IS NULL AND c.ended >= $1 AND c.changed_at <= $3 AND c.undone_at IS NULL AND NOT EXISTS (SELECT 1 FROM identity_group_pending p WHERE p.change_id=c.id)
			ORDER BY c.created_at, c.id LIMIT 1) RETURNING `+identityGroupChangeColumns, atLeast, now, now.Add(-domain.IdentityGroupQuiet)))
	if errors.Is(err, domain.ErrNotFound) {
		return c, false, nil
	}
	return c, err == nil, err
}

func (s *PostgresStore) PruneIdentityGroupChanges(ctx context.Context, before time.Time) (int, error) {
	tag, err := s.db(ctx).Exec(ctx, `DELETE FROM identity_group_changes WHERE id IN (SELECT id FROM identity_group_changes c WHERE created_at < $1
		AND NOT EXISTS (SELECT 1 FROM identity_group_pending p WHERE p.change_id=c.id) ORDER BY created_at LIMIT 20)`, before)
	return int(tag.RowsAffected()), err
}

func (s *PostgresStore) AppendOrganizationAudits(ctx context.Context, events []domain.OrganizationAuditEvent) error {
	columns := make([][]string, 8)
	at := make([]time.Time, len(events))
	for i, e := range events {
		if err := domain.ValidateAuditID(e.ID); err != nil {
			return err
		}
		for c, value := range []string{e.ID, e.OrganizationID, e.ActorID, e.Action, e.TargetType, e.TargetID, e.Reason, e.CorrelationID} {
			columns[c] = append(columns[c], value)
		}
		at[i] = e.CreatedAt
	}
	_, err := s.db(ctx).Exec(ctx, `INSERT INTO organization_audit_events (id,organization_id,actor_id,action,target_type,target_id,reason,correlation_id,created_at)
		SELECT * FROM unnest($1::text[],$2::text[],$3::text[],$4::text[],$5::text[],$6::text[],$7::text[],$8::text[],$9::timestamptz[])`,
		columns[0], columns[1], columns[2], columns[3], columns[4], columns[5], columns[6], columns[7], at)
	return mapPGConstraint(err)
}
