//go:build postgres

package store

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.IdentityGroupStore = (*PostgresStore)(nil)

const (
	identityGroupColumns = `id, enterprise_id, source, coalesce(source_id, ''), display_name, version, created_at, updated_at`
	identityGroupMembers = `ARRAY(SELECT subject FROM identity_group_members WHERE group_id=g.id ORDER BY subject COLLATE "C")`
)

// scanIdentityGroup reads identityGroupColumns, a members array and any
// more columns.
func scanIdentityGroup(row pgx.Row, members bool, more ...any) (domain.IdentityGroup, error) {
	var g domain.IdentityGroup
	var held []string
	err := row.Scan(append([]any{&g.ID, &g.EnterpriseID, &g.Source, &g.SourceID, &g.DisplayName, &g.Version, &g.CreatedAt, &g.UpdatedAt, &held}, more...)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return g, domain.ErrNotFound
	}
	if members && held == nil {
		held = []string{}
	}
	if members {
		g.Members = held
	}
	return g, err
}

func (s *PostgresStore) ListIdentityGroups(ctx context.Context, enterpriseID string, source domain.IdentityGroupSource, filter domain.SCIMFilter, offset, limit int, members bool) ([]domain.IdentityGroup, int, error) {
	if domain.ValidateEnterpriseID(enterpriseID) != nil || offset < 0 || limit < 0 || limit > 1000 {
		return nil, 0, domain.ErrValidation
	}
	where, args := `enterprise_id=$1 AND source=$2`, []any{enterpriseID, string(source)}
	switch filter.Attribute {
	case "":
	case "displayname":
		where, args = where+` AND lower(display_name)=lower($3)`, append(args, filter.Value)
	case "externalid":
		where, args = where+` AND source_id=$3`, append(args, filter.Value)
	case "id":
		where, args = where+` AND id=$3`, append(args, filter.Value)
	default:
		return nil, 0, domain.ErrValidation
	}
	var total int
	if err := s.db(ctx).QueryRow(ctx, `SELECT count(*) FROM identity_groups WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	out := []domain.IdentityGroup{}
	if limit == 0 {
		return out, total, nil
	}
	n := len(args)
	query := `WITH page AS (SELECT * FROM identity_groups WHERE ` + where + ` ORDER BY created_at, id OFFSET $` + strconv.Itoa(n+1) + ` LIMIT $` + strconv.Itoa(n+2) + `)`
	args = append(args, offset, limit)
	if members {
		query += `, g AS (SELECT page.*, sum((SELECT count(*) FROM identity_group_members WHERE group_id=page.id)) OVER (ORDER BY created_at, id) AS listed FROM page)
			SELECT ` + identityGroupColumns + `, ` + identityGroupMembers + ` FROM g WHERE listed <= $` + strconv.Itoa(n+3) + ` ORDER BY created_at, id`
		args = append(args, domain.SCIMMaxListedMembers)
	} else {
		query += ` SELECT ` + identityGroupColumns + `, NULL::text[] FROM page ORDER BY created_at, id`
	}
	rows, err := s.db(ctx).Query(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		g, err := scanIdentityGroup(rows, members)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, g)
	}
	return out, total, rows.Err()
}

func (s *PostgresStore) GetIdentityGroup(ctx context.Context, enterpriseID string, source domain.IdentityGroupSource, id string, members bool) (domain.IdentityGroup, error) {
	if domain.ValidateIdentityGroupID(id) != nil {
		return domain.IdentityGroup{}, domain.ErrNotFound
	}
	held := `NULL::text[]`
	if members {
		held = identityGroupMembers
	}
	return scanIdentityGroup(s.db(ctx).QueryRow(ctx, `SELECT `+identityGroupColumns+`, `+held+` FROM identity_groups g WHERE enterprise_id=$1 AND source=$2 AND id=$3`,
		enterpriseID, string(source), id), members)
}

func (s *PostgresStore) PutIdentityGroup(ctx context.Context, g domain.IdentityGroup, added, removed []string) error {
	if err := s.requireIdentityTx(ctx); err != nil {
		return err
	}
	if domain.ValidateIdentityGroupID(g.ID) != nil || domain.ValidateEnterpriseID(g.EnterpriseID) != nil || g.Version < 1 || g.CreatedAt.IsZero() || g.UpdatedAt.IsZero() {
		return domain.ErrValidation
	}
	if err := g.Validate(); err != nil {
		return err
	}
	var sourceID any
	if g.SourceID != "" {
		sourceID = g.SourceID
	}
	if g.Version == 1 {
		if _, err := s.db(ctx).Exec(ctx, `INSERT INTO identity_groups (id, enterprise_id, source, source_id, display_name, version, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, 1, $6, $7)`, g.ID, g.EnterpriseID, string(g.Source), sourceID, g.DisplayName, g.CreatedAt, g.UpdatedAt); err != nil {
			return mapPGConstraint(err)
		}
	} else {
		tag, err := s.db(ctx).Exec(ctx, `UPDATE identity_groups SET source_id=$4, display_name=$5, version=$6, updated_at=$7
			WHERE enterprise_id=$1 AND source=$2 AND id=$3 AND version=$6-1`, g.EnterpriseID, string(g.Source), g.ID, sourceID, g.DisplayName, g.Version, g.UpdatedAt)
		if err != nil {
			return mapPGConstraint(err)
		}
		if tag.RowsAffected() != 1 {
			return domain.ErrConflict
		}
	}
	if len(removed) > 0 {
		if _, err := s.db(ctx).Exec(ctx, `DELETE FROM identity_group_members WHERE group_id=$1 AND subject=ANY($2::text[])`, g.ID, removed); err != nil {
			return err
		}
	}
	if len(added) > 0 {
		if _, err := s.db(ctx).Exec(ctx, `INSERT INTO identity_group_members (group_id, subject, added_at) SELECT $1, unnest($2::text[]), $3`, g.ID, added, g.UpdatedAt); err != nil {
			return mapPGConstraint(err)
		}
	}
	return nil
}

func (s *PostgresStore) DeleteIdentityGroup(ctx context.Context, enterpriseID string, source domain.IdentityGroupSource, id string) error {
	if err := s.requireIdentityTx(ctx); err != nil {
		return err
	}
	tag, err := s.db(ctx).Exec(ctx, `DELETE FROM identity_groups WHERE enterprise_id=$1 AND source=$2 AND id=$3`, enterpriseID, string(source), id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	return nil
}

func (s *PostgresStore) RemoveIdentityGroupSubject(ctx context.Context, enterpriseID string, source domain.IdentityGroupSource, subject string, at time.Time) error {
	if err := s.requireIdentityTx(ctx); err != nil {
		return err
	}
	_, err := s.db(ctx).Exec(ctx, `WITH gone AS (
			DELETE FROM identity_group_members m USING identity_groups g
			 WHERE g.id=m.group_id AND g.enterprise_id=$1 AND g.source=$2 AND m.subject=$3 RETURNING m.group_id)
		UPDATE identity_groups SET version=version+1, updated_at=$4 WHERE id IN (SELECT group_id FROM gone)`, enterpriseID, string(source), subject, at)
	return err
}

func (s *PostgresStore) UnknownSCIMUsers(ctx context.Context, enterpriseID string, ids []string, limit int) ([]string, error) {
	// Compared here: joined with a list of thousands, PostgreSQL may choose
	// to compare every pair.
	rows, err := s.db(ctx).Query(ctx, `SELECT id FROM enterprise_scim_users WHERE enterprise_id=$1 AND id=ANY($2::text[])`, enterpriseID, ids)
	if err != nil {
		return nil, err
	}
	known := make(map[string]bool, len(ids))
	var id string
	if _, err := pgx.ForEachRow(rows, []any{&id}, func() error { known[id] = true; return nil }); err != nil {
		return nil, err
	}
	var unknown []string
	for _, id := range ids {
		if !known[id] && len(unknown) < limit {
			unknown = append(unknown, id)
		}
	}
	return unknown, nil
}

// IdentityGroupRightsMissing checks the rights that SCIM Groups, deleting a
// provisioned identity (which leaves its groups), deleting an enterprise and
// every change of an organization's or a team's members (which marks the
// membership as given by hand) need: the tables of 0206 and of 0207.
func (s *PostgresStore) IdentityGroupRightsMissing(ctx context.Context) ([]string, error) {
	var missing []string
	for _, table := range []string{"identity_groups", "identity_group_members", "identity_group_mappings", "identity_group_grants", "identity_group_changes", "identity_group_ended", "identity_group_pending"} {
		for _, privilege := range []string{"SELECT", "INSERT", "UPDATE", "DELETE"} {
			held, err := s.holdsTablePrivilege(ctx, table, privilege)
			if err != nil {
				return nil, err
			}
			if !held {
				missing = append(missing, privilege+" on "+table)
			}
		}
	}
	return missing, nil
}
