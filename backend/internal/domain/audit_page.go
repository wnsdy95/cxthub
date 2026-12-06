package domain

import (
	"encoding/base64"
	"encoding/json"
	"time"
)

// The total ordering (timestamp, ID) handles equal timestamps without omissions.
// Organization is bound into the cursor; authorization is still checked on each page.
type AuditCursor struct {
	OrganizationID string    `json:"organization_id"`
	Before         time.Time `json:"before"`
	ID             string    `json:"id"`
}
type OrganizationAuditPage struct {
	Events     []OrganizationAuditEvent `json:"events"`
	NextCursor string                   `json:"next_cursor,omitempty"`
}

func DecodeAuditCursor(org, cursor string) (AuditCursor, error) {
	if cursor == "" {
		return AuditCursor{OrganizationID: org}, nil
	}
	if len(cursor) > 1024 {
		return AuditCursor{}, ErrValidation
	}
	b, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return AuditCursor{}, ErrValidation
	}
	var c AuditCursor
	if json.Unmarshal(b, &c) != nil || c.OrganizationID != org || c.Before.IsZero() || ValidateAuditID(c.ID) != nil {
		return AuditCursor{}, ErrValidation
	}
	return c, nil
}
func EncodeAuditCursor(e OrganizationAuditEvent) string {
	b, _ := json.Marshal(AuditCursor{OrganizationID: e.OrganizationID, Before: e.CreatedAt, ID: e.ID})
	return base64.RawURLEncoding.EncodeToString(b)
}

// EnterpriseAuditCursor pages an enterprise's own audit log, as AuditCursor
// pages an organization's: newest first by (timestamp, ID), with the
// enterprise bound into the cursor. An organization's cursor never decodes as
// an enterprise's, nor the other way round. Authorization is checked on
// every page.
type EnterpriseAuditCursor struct {
	EnterpriseID string    `json:"enterprise_id"`
	Before       time.Time `json:"before"`
	ID           string    `json:"id"`
}

// EnterpriseAuditPage is one page of an enterprise's audit log.
type EnterpriseAuditPage struct {
	Events     []EnterpriseAuditEvent `json:"events"`
	NextCursor string                 `json:"next_cursor,omitempty"`
}

func DecodeEnterpriseAuditCursor(enterprise, cursor string) (EnterpriseAuditCursor, error) {
	if cursor == "" {
		return EnterpriseAuditCursor{EnterpriseID: enterprise}, nil
	}
	if len(cursor) > 1024 {
		return EnterpriseAuditCursor{}, ErrValidation
	}
	b, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return EnterpriseAuditCursor{}, ErrValidation
	}
	var c EnterpriseAuditCursor
	if json.Unmarshal(b, &c) != nil || c.EnterpriseID != enterprise || c.Before.IsZero() || ValidateAuditID(c.ID) != nil {
		return EnterpriseAuditCursor{}, ErrValidation
	}
	return c, nil
}

func EncodeEnterpriseAuditCursor(e EnterpriseAuditEvent) string {
	b, _ := json.Marshal(EnterpriseAuditCursor{EnterpriseID: e.EnterpriseID, Before: e.CreatedAt, ID: e.ID})
	return base64.RawURLEncoding.EncodeToString(b)
}

// Includes reports whether e comes after the cursor in the log's
// newest-first order, so belongs to the next page.
func (c EnterpriseAuditCursor) Includes(e EnterpriseAuditEvent) bool {
	if c.Before.IsZero() {
		return true
	}
	return e.CreatedAt.Before(c.Before) || (e.CreatedAt.Equal(c.Before) && e.ID < c.ID)
}
