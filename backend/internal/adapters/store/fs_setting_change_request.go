package store

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.SettingChangeRequestStore = (*FSStore)(nil)

func (s *FSStore) settingChangeRequestPath(id string) string {
	return filepath.Join(s.dataDir, "setting-change-requests", id+".json")
}

// A recipient's ID can hold any character but control ones, so its file is
// named by its hash.
func (s *FSStore) settingChangeEmailPath(requestID, recipientID string) string {
	return filepath.Join(s.dataDir, "setting-change-emails", requestID+"."+domain.HashToken(recipientID)+".json")
}

func (s *FSStore) PutSettingChangeRequest(_ context.Context, r domain.SettingChangeRequest) error {
	if err := domain.ValidateSettingChangeRequest(r); err != nil {
		return err
	}
	path := s.settingChangeRequestPath(r.ID)
	if _, err := os.Stat(path); err == nil {
		return domain.ErrConflict
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return writeAtomic(path, raw)
}

func (s *FSStore) GetSettingChangeRequest(_ context.Context, id string) (domain.SettingChangeRequest, error) {
	var r domain.SettingChangeRequest
	if domain.ValidateSettingChangeRequestID(id) != nil {
		return r, domain.ErrValidation
	}
	if err := readJSON(s.settingChangeRequestPath(id), &r); err != nil {
		return r, err
	}
	if r.ID != id || domain.ValidateSettingChangeRequest(r) != nil {
		return domain.SettingChangeRequest{}, domain.ErrIntegrity
	}
	return r, nil
}

func (s *FSStore) PutSettingChangeEmail(_ context.Context, j domain.SettingChangeEmail) error {
	if err := domain.ValidateSettingChangeEmail(j); err != nil {
		return err
	}
	if _, err := os.Stat(s.settingChangeRequestPath(j.RequestID)); err != nil {
		return domain.ErrValidation
	}
	raw, err := json.Marshal(j)
	if err != nil {
		return err
	}
	return writeAtomic(s.settingChangeEmailPath(j.RequestID, j.RecipientID), raw)
}

func (s *FSStore) GetSettingChangeEmail(_ context.Context, requestID, recipientID string) (domain.SettingChangeEmail, error) {
	if domain.ValidateSettingChangeRequestID(requestID) != nil || domain.ValidateExternalID(recipientID) != nil {
		return domain.SettingChangeEmail{}, domain.ErrValidation
	}
	return s.readSettingChangeEmail(s.settingChangeEmailPath(requestID, recipientID), requestID, recipientID)
}

func (s *FSStore) readSettingChangeEmail(path, requestID, recipientID string) (domain.SettingChangeEmail, error) {
	var j domain.SettingChangeEmail
	if err := readJSON(path, &j); err != nil {
		return j, err
	}
	if domain.ValidateSettingChangeEmail(j) != nil || (requestID != "" && (j.RequestID != requestID || j.RecipientID != recipientID)) {
		return domain.SettingChangeEmail{}, domain.ErrIntegrity
	}
	return j, nil
}

func (s *FSStore) NextSettingChangeEmail(_ context.Context) (domain.SettingChangeEmail, time.Time, error) {
	now := time.Now().UTC()
	var next domain.SettingChangeEmail
	directory := filepath.Join(s.dataDir, "setting-change-emails")
	entries, err := os.ReadDir(directory)
	if errors.Is(err, os.ErrNotExist) {
		return next, now, domain.ErrNotFound
	}
	if err != nil {
		return next, now, err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		j, err := s.readSettingChangeEmail(filepath.Join(directory, e.Name()), "", "")
		if err != nil {
			return next, now, err
		}
		if j.Ready(now) && (next.RequestID == "" || j.NextAttempt.Before(next.NextAttempt)) {
			next = j
		}
	}
	if next.RequestID == "" {
		return next, now, domain.ErrNotFound
	}
	return next, now, nil
}

func (s *FSStore) CountSettingChangeRequests(ctx context.Context, kind, id string, since time.Time) (int, error) {
	entries, err := os.ReadDir(filepath.Join(s.dataDir, "setting-change-requests"))
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		r, err := s.GetSettingChangeRequest(ctx, strings.TrimSuffix(e.Name(), ".json"))
		if err != nil {
			return 0, err
		}
		if r.CreatedAt.Before(since) {
			continue
		}
		if (kind == "" && r.OrganizationID == id) || (kind != "" && r.Kind == kind && r.TargetID == id) {
			n++
		}
	}
	return n, nil
}

func (s *FSStore) CountSettingChangeEmailsTo(ctx context.Context, recipientID string, since time.Time) (int, error) {
	directory := filepath.Join(s.dataDir, "setting-change-emails")
	entries, err := os.ReadDir(directory)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		j, err := s.readSettingChangeEmail(filepath.Join(directory, e.Name()), "", "")
		if err != nil {
			return 0, err
		}
		if j.RecipientID != recipientID || j.State == "cancelled" {
			continue
		}
		r, err := s.GetSettingChangeRequest(ctx, j.RequestID)
		if err != nil {
			return 0, err
		}
		if !r.CreatedAt.Before(since) {
			n++
		}
	}
	return n, nil
}
