//go:build postgres

package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.SettingChangeRequestStore = (*PostgresStore)(nil)

func (s *PostgresStore) PutSettingChangeRequest(ctx context.Context, r domain.SettingChangeRequest) error {
	if err := domain.ValidateSettingChangeRequest(r); err != nil {
		return err
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = s.db(ctx).Exec(ctx, `INSERT INTO setting_change_requests(id,kind,target_id,organization_id,requester_id,setting,value,created_at,record) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		r.ID, r.Kind, r.TargetID, r.OrganizationID, r.RequesterID, r.Setting, r.Value, r.CreatedAt, raw)
	return mapPGConstraint(err)
}

func (s *PostgresStore) GetSettingChangeRequest(ctx context.Context, id string) (domain.SettingChangeRequest, error) {
	var r domain.SettingChangeRequest
	if domain.ValidateSettingChangeRequestID(id) != nil {
		return r, domain.ErrValidation
	}
	var raw []byte
	if err := s.db(ctx).QueryRow(ctx, `SELECT record FROM setting_change_requests WHERE id=$1`, id).Scan(&raw); err != nil {
		return r, mapNoRows(err)
	}
	if json.Unmarshal(raw, &r) != nil || r.ID != id || domain.ValidateSettingChangeRequest(r) != nil {
		return domain.SettingChangeRequest{}, domain.ErrIntegrity
	}
	return r, nil
}

func (s *PostgresStore) PutSettingChangeEmail(ctx context.Context, j domain.SettingChangeEmail) error {
	if err := domain.ValidateSettingChangeEmail(j); err != nil {
		return err
	}
	raw, err := json.Marshal(j)
	if err != nil {
		return err
	}
	_, err = s.db(ctx).Exec(ctx, `INSERT INTO setting_change_emails(request_id,recipient_id,state,next_attempt,record) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(request_id,recipient_id) DO UPDATE SET state=EXCLUDED.state,next_attempt=EXCLUDED.next_attempt,record=EXCLUDED.record`, j.RequestID, j.RecipientID, j.State, j.NextAttempt, raw)
	return mapPGConstraint(err)
}

func decodeSettingChangeEmail(raw []byte) (domain.SettingChangeEmail, error) {
	var j domain.SettingChangeEmail
	if json.Unmarshal(raw, &j) != nil || domain.ValidateSettingChangeEmail(j) != nil {
		return j, domain.ErrIntegrity
	}
	return j, nil
}

func (s *PostgresStore) GetSettingChangeEmail(ctx context.Context, requestID, recipientID string) (domain.SettingChangeEmail, error) {
	if domain.ValidateSettingChangeRequestID(requestID) != nil || domain.ValidateExternalID(recipientID) != nil {
		return domain.SettingChangeEmail{}, domain.ErrValidation
	}
	var raw []byte
	if err := s.db(ctx).QueryRow(ctx, `SELECT record FROM setting_change_emails WHERE request_id=$1 AND recipient_id=$2`, requestID, recipientID).Scan(&raw); err != nil {
		return domain.SettingChangeEmail{}, mapNoRows(err)
	}
	j, err := decodeSettingChangeEmail(raw)
	if err == nil && (j.RequestID != requestID || j.RecipientID != recipientID) {
		err = domain.ErrIntegrity
	}
	return j, err
}

func (s *PostgresStore) NextSettingChangeEmail(ctx context.Context) (domain.SettingChangeEmail, time.Time, error) {
	var raw []byte
	var now time.Time
	err := s.db(ctx).QueryRow(ctx, `SELECT record,clock_timestamp() FROM setting_change_emails WHERE state IN ('queued','retrying','sending') AND next_attempt<=clock_timestamp() ORDER BY next_attempt,request_id,recipient_id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&raw, &now)
	if err != nil {
		return domain.SettingChangeEmail{}, now, mapNoRows(err)
	}
	j, err := decodeSettingChangeEmail(raw)
	return j, now, err
}

func (s *PostgresStore) CountSettingChangeRequests(ctx context.Context, kind, id string, since time.Time) (int, error) {
	var n int
	var err error
	if kind == "" {
		err = s.db(ctx).QueryRow(ctx, `SELECT count(*) FROM setting_change_requests WHERE organization_id=$1 AND created_at>=$2`, id, since).Scan(&n)
	} else {
		err = s.db(ctx).QueryRow(ctx, `SELECT count(*) FROM setting_change_requests WHERE kind=$1 AND target_id=$2 AND created_at>=$3`, kind, id, since).Scan(&n)
	}
	return n, err
}

func (s *PostgresStore) CountSettingChangeEmailsTo(ctx context.Context, recipientID string, since time.Time) (int, error) {
	var n int
	err := s.db(ctx).QueryRow(ctx, `SELECT count(*) FROM setting_change_emails e JOIN setting_change_requests r ON r.id=e.request_id
 WHERE e.recipient_id=$1 AND e.state<>'cancelled' AND r.created_at>=$2`, recipientID, since).Scan(&n)
	return n, err
}
