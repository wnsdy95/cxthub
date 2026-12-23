//go:build postgres

package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.GitHubGroupStore = (*PostgresStore)(nil)

const githubGroupSourceColumns = `s.organization_id, n.id, s.account_id, s.read_at, s.lost_at, coalesce(s.lost_reason,''), s.ended_at,
	(SELECT m.enterprise_id FROM identity_group_mappings m JOIN identity_groups g ON g.id=m.group_id WHERE g.organization_id=s.organization_id AND g.source='github' ORDER BY m.created_at, m.id LIMIT 1),
	(SELECT m.created_by FROM identity_group_mappings m JOIN identity_groups g ON g.id=m.group_id WHERE g.organization_id=s.organization_id AND g.source='github' ORDER BY m.created_at, m.id LIMIT 1)`

func (s *PostgresStore) ClaimGitHubGroupSource(ctx context.Context, now time.Time, lease time.Duration) (domain.GitHubGroupSource, bool, error) {
	var out domain.GitHubGroupSource
	if err := s.requireIdentityTx(ctx); err != nil {
		return out, false, err
	}
	// A change of the connection, and a webhook about members or teams, count
	// its generation up: then it is read at once.
	err := s.db(ctx).QueryRow(ctx, `UPDATE identity_group_sources s SET next_read_at=$2, read_generation=(SELECT (c.body->>'generation')::bigint FROM github_connections c WHERE c.id=n.id)
		FROM namespaces n WHERE n.organization_id=s.organization_id AND s.organization_id=(
			SELECT d.organization_id FROM identity_group_sources d JOIN organizations o ON o.id=d.organization_id AND o.deleted_at IS NULL
			  JOIN namespaces dn ON dn.organization_id=d.organization_id LEFT JOIN github_connections c ON c.id=dn.id
			 WHERE (d.next_read_at<=$1 OR d.read_generation IS DISTINCT FROM (c.body->>'generation')::bigint)
			   AND EXISTS (SELECT 1 FROM identity_groups g JOIN identity_group_mappings m ON m.group_id=g.id WHERE g.organization_id=d.organization_id AND g.source='github')
			 ORDER BY d.next_read_at, d.organization_id LIMIT 1)
		RETURNING `+githubGroupSourceColumns, now, now.Add(lease)).Scan(&out.OrganizationID, &out.NamespaceID, &out.AccountID, &out.ReadAt, &out.LostAt, &out.LostReason, &out.EndedAt, &out.EnterpriseID, &out.MappedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, false, nil
	}
	return out, err == nil, err
}

func (s *PostgresStore) PutGitHubGroupSource(ctx context.Context, v domain.GitHubGroupSource, next time.Time) error {
	if err := s.requireIdentityTx(ctx); err != nil {
		return err
	}
	_, err := s.db(ctx).Exec(ctx, `UPDATE identity_group_sources SET read_at=$3, next_read_at=$4, lost_at=$5, lost_reason=$6, ended_at=$7 WHERE organization_id=$1 AND account_id=$2`,
		v.OrganizationID, v.AccountID, v.ReadAt, next, v.LostAt, nullable(v.LostReason), v.EndedAt)
	return mapPGConstraint(err)
}

func (s *PostgresStore) StartGitHubGroupSource(ctx context.Context, v domain.GitHubGroupSource, next time.Time) error {
	if err := s.requireIdentityTx(ctx); err != nil {
		return err
	}
	_, err := s.db(ctx).Exec(ctx, `INSERT INTO identity_group_sources (organization_id, account_id, read_at, next_read_at, read_generation)
		VALUES ($1,$2,$3,$4,(SELECT (c.body->>'generation')::bigint FROM github_connections c JOIN namespaces n ON n.id=c.id WHERE n.organization_id=$1))`,
		v.OrganizationID, v.AccountID, v.ReadAt, next)
	return mapPGConstraint(err)
}

func (s *PostgresStore) RestartGitHubGroupSource(ctx context.Context, organizationID string, now time.Time) error {
	if err := s.requireIdentityTx(ctx); err != nil {
		return err
	}
	_, err := s.db(ctx).Exec(ctx, `UPDATE identity_group_sources SET read_at=$2, lost_at=CASE WHEN ended_at IS NOT NULL THEN lost_at END, lost_reason=CASE WHEN ended_at IS NOT NULL THEN lost_reason END WHERE organization_id=$1`, organizationID, now)
	return err
}

func (s *PostgresStore) ListGitHubGroups(ctx context.Context, organizationID string, members bool) ([]domain.IdentityGroup, error) {
	held := `NULL::text[]`
	if members {
		held = identityGroupMembers
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT id, organization_id, source_id, display_name, version, created_at, updated_at, `+held+` FROM identity_groups g WHERE organization_id=$1 AND source='github' ORDER BY created_at, id`, organizationID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.IdentityGroup, error) {
		g := domain.IdentityGroup{Source: domain.IdentityGroupGitHub}
		err := row.Scan(&g.ID, &g.OrganizationID, &g.SourceID, &g.DisplayName, &g.Version, &g.CreatedAt, &g.UpdatedAt, &g.Members)
		if members && g.Members == nil {
			g.Members = []string{}
		}
		return g, err
	})
}

func (s *PostgresStore) PutGitHubGroup(ctx context.Context, g domain.IdentityGroup, added, removed []string) error {
	if err := s.requireIdentityTx(ctx); err != nil {
		return err
	}
	if domain.ValidateIdentityGroupID(g.ID) != nil || g.Source != domain.IdentityGroupGitHub || g.OrganizationID == "" || g.SourceID == "" || g.Version < 1 {
		return domain.ErrValidation
	}
	if g.Version == 1 {
		if _, err := s.db(ctx).Exec(ctx, `INSERT INTO identity_groups (id, organization_id, source, source_id, display_name, version, created_at, updated_at) VALUES ($1,$2,'github',$3,$4,1,$5,$6)`,
			g.ID, g.OrganizationID, g.SourceID, g.DisplayName, g.CreatedAt, g.UpdatedAt); err != nil {
			return mapPGConstraint(err)
		}
	} else {
		tag, err := s.db(ctx).Exec(ctx, `UPDATE identity_groups SET display_name=$2, version=$3, updated_at=$4 WHERE id=$1 AND source='github' AND version=$3-1`, g.ID, g.DisplayName, g.Version, g.UpdatedAt)
		if err != nil {
			return mapPGConstraint(err)
		}
		if tag.RowsAffected() != 1 {
			return domain.ErrConflict
		}
	}
	return s.putIdentityGroupMembers(ctx, g, added, removed)
}

func (s *PostgresStore) DeleteGitHubGroup(ctx context.Context, id string) error {
	if err := s.requireIdentityTx(ctx); err != nil {
		return err
	}
	// The statement still sees the team itself.
	_, err := s.db(ctx).Exec(ctx, `WITH gone AS (DELETE FROM identity_groups WHERE id=$1 AND source='github' RETURNING organization_id)
		DELETE FROM identity_group_sources s USING gone WHERE s.organization_id=gone.organization_id
		   AND NOT EXISTS (SELECT 1 FROM identity_groups g WHERE g.organization_id=gone.organization_id AND g.source='github' AND g.id<>$1)`, id)
	return err
}

func (s *PostgresStore) PreviewGitHubTeam(ctx context.Context, enterpriseID, organizationID string, accounts []string) (domain.IdentityGroupPreview, error) {
	var p domain.IdentityGroupPreview
	err := s.db(ctx).QueryRow(ctx, `SELECT count(*) FILTER (WHERE NOT member), count(*) FILTER (WHERE member), cardinality($3::text[])-count(*)
		FROM (SELECT EXISTS (SELECT 1 FROM organization_memberships o WHERE o.organization_id=$2 AND o.user_id=i.id) AS member
		        FROM github_identities i WHERE i.body->>'external_id'=ANY($3::text[]) AND `+githubGroupPerson("$1", "$2")+`) people`,
		enterpriseID, organizationID, accounts).Scan(&p.Joining, &p.Members, &p.Waiting)
	return p, err
}

func (s *PostgresStore) RecordIdentityGroupLeaver(ctx context.Context, organizationID, userID string, now time.Time) error {
	if err := s.requireIdentityTx(ctx); err != nil {
		return err
	}
	_, err := s.db(ctx).Exec(ctx, `INSERT INTO identity_group_leavers (organization_id, user_id, left_at) VALUES ($1,$2,$3) ON CONFLICT (organization_id, user_id) DO UPDATE SET left_at=excluded.left_at`, organizationID, userID, now)
	return mapPGConstraint(err)
}

func (s *PostgresStore) ForgetIdentityGroupLeaver(ctx context.Context, organizationID, userID string) (bool, error) {
	if err := s.requireIdentityTx(ctx); err != nil {
		return false, err
	}
	tag, err := s.db(ctx).Exec(ctx, `DELETE FROM identity_group_leavers WHERE organization_id=$1 AND user_id=$2`, organizationID, userID)
	return tag.RowsAffected() > 0, err
}

func (s *PostgresStore) ListIdentityGroupLeavers(ctx context.Context, enterpriseID string, limit int) ([]domain.IdentityGroupLeaver, error) {
	// Who is a member again was invited or added since.
	rows, err := s.db(ctx).Query(ctx, `SELECT l.organization_id, l.user_id, l.left_at FROM identity_group_leavers l JOIN enterprise_organizations e ON e.organization_id=l.organization_id AND e.enterprise_id=$1
		WHERE NOT EXISTS (SELECT 1 FROM organization_memberships m WHERE m.organization_id=l.organization_id AND m.user_id=l.user_id) ORDER BY l.left_at DESC, l.organization_id, l.user_id LIMIT $2`, enterpriseID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (v domain.IdentityGroupLeaver, err error) {
		err = row.Scan(&v.OrganizationID, &v.UserID, &v.LeftAt)
		return v, err
	})
}

func (s *PostgresStore) ListUnprovisionedGitHubPeople(ctx context.Context, enterpriseID string, limit int) ([]domain.UnprovisionedPerson, int, error) {
	// A provider's group gives only to whom it provisioned: what a group gave
	// anybody else came from a GitHub team.
	rows, err := s.db(ctx).Query(ctx, `SELECT user_id, array_agg(organization_id ORDER BY organization_id), count(*) OVER () FROM (
			SELECT DISTINCT g.user_id, g.organization_id FROM identity_group_grants g WHERE g.enterprise_id=$1 AND g.manual_at IS NULL
			   AND NOT EXISTS (SELECT 1 FROM enterprise_scim_users u WHERE u.enterprise_id=$1 AND u.linked_user_id=g.user_id)) held
		GROUP BY user_id ORDER BY user_id LIMIT $2`, enterpriseID, limit)
	if err != nil {
		return nil, 0, err
	}
	total := 0
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (v domain.UnprovisionedPerson, err error) {
		err = row.Scan(&v.UserID, &v.OrganizationIDs, &total)
		return v, err
	})
	return out, total, err
}

func (s *PostgresStore) ListGitHubGroupSources(ctx context.Context, enterpriseID string) ([]domain.GitHubGroupSource, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT `+githubGroupSourceColumns+` FROM identity_group_sources s JOIN namespaces n ON n.organization_id=s.organization_id
		JOIN enterprise_organizations e ON e.organization_id=s.organization_id AND e.enterprise_id=$1
		WHERE EXISTS (SELECT 1 FROM identity_groups g JOIN identity_group_mappings m ON m.group_id=g.id WHERE g.organization_id=s.organization_id AND g.source='github') ORDER BY s.organization_id`, enterpriseID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (v domain.GitHubGroupSource, err error) {
		err = row.Scan(&v.OrganizationID, &v.NamespaceID, &v.AccountID, &v.ReadAt, &v.LostAt, &v.LostReason, &v.EndedAt, &v.EnterpriseID, &v.MappedBy)
		return v, err
	})
}

func (s *PostgresStore) ListLeftOrganizations(ctx context.Context, userID string) ([]domain.LeftOrganization, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT l.organization_id, l.left_at FROM identity_group_leavers l JOIN github_identities i ON i.id=l.user_id
		WHERE l.user_id=$1 AND NOT EXISTS (SELECT 1 FROM organization_memberships o WHERE o.organization_id=l.organization_id AND o.user_id=l.user_id)
		  AND EXISTS (SELECT 1 FROM `+identityGroupMappingsInUse+` JOIN identity_groups g ON g.id=m.group_id AND g.source='github' JOIN identity_group_members gm ON gm.group_id=g.id AND gm.subject=i.body->>'external_id'
			WHERE m.organization_id=l.organization_id AND `+githubGroupAccount("m.enterprise_id", "m.organization_id")+`) ORDER BY l.left_at DESC, l.organization_id`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (v domain.LeftOrganization, err error) {
		err = row.Scan(&v.ID, &v.LeftAt)
		return v, err
	})
}
