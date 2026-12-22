//go:build postgres

package store

import (
	"context"
	"time"
)

// RecordIdentityGroupLeaver remembers that a person left an organization by
// themselves: its GitHub teams do not add them again.
func (s *PostgresStore) RecordIdentityGroupLeaver(ctx context.Context, organizationID, userID string, now time.Time) error {
	if err := s.requireIdentityTx(ctx); err != nil {
		return err
	}
	_, err := s.db(ctx).Exec(ctx, `INSERT INTO identity_group_leavers (organization_id, user_id, left_at) VALUES ($1,$2,$3) ON CONFLICT (organization_id, user_id) DO UPDATE SET left_at=excluded.left_at`, organizationID, userID, now)
	return mapPGConstraint(err)
}

// ForgetIdentityGroupLeaver says whether the person was remembered.
func (s *PostgresStore) ForgetIdentityGroupLeaver(ctx context.Context, organizationID, userID string) (bool, error) {
	if err := s.requireIdentityTx(ctx); err != nil {
		return false, err
	}
	tag, err := s.db(ctx).Exec(ctx, `DELETE FROM identity_group_leavers WHERE organization_id=$1 AND user_id=$2`, organizationID, userID)
	return tag.RowsAffected() > 0, err
}
