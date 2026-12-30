package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type sinkRights struct {
	missing []string
	err     error
}

func (r sinkRights) AuditSinkRightsMissing(context.Context) ([]string, error) {
	return r.missing, r.err
}

// The API does not start while its account lacks a right of 0193's script,
// and says which and what to run; with every right, or on a store without
// audit sinks, it starts.
func TestAPIRefusesToStartWithoutTheAuditSinkRights(t *testing.T) {
	ctx := context.Background()
	err := requireAuditSinkRights(ctx, sinkRights{missing: []string{"SELECT on enterprise_audit_sinks", "DELETE on enterprise_audit_outbox"}})
	if err == nil || !strings.Contains(err.Error(), "SELECT on enterprise_audit_sinks, DELETE on enterprise_audit_outbox") || !strings.Contains(err.Error(), "runtime_rights/0193.sql") {
		t.Fatalf("missing rights: %v", err)
	}
	failure := errors.New("connection lost")
	if err := requireAuditSinkRights(ctx, sinkRights{err: failure}); !errors.Is(err, failure) {
		t.Fatalf("a failed check: %v", err)
	}
	if err := requireAuditSinkRights(ctx, sinkRights{}); err != nil {
		t.Fatalf("every right: %v", err)
	}
	if err := requireAuditSinkRights(ctx, struct{}{}); err != nil {
		t.Fatalf("a store without sinks: %v", err)
	}
}

type groupRights struct {
	missing []string
	err     error
}

func (r groupRights) IdentityGroupRightsMissing(context.Context) ([]string, error) {
	return r.missing, r.err
}

// The API does not start while its account lacks a right of the scripts of
// 0206, 0207, 0212 and 0213, and names them.
func TestAPIRefusesToStartWithoutTheIdentityGroupRights(t *testing.T) {
	ctx := context.Background()
	err := requireIdentityGroupRights(ctx, groupRights{missing: []string{"DELETE on identity_group_members"}})
	if err == nil || !strings.Contains(err.Error(), "DELETE on identity_group_members") || !strings.Contains(err.Error(), "runtime_rights/0206.sql, 0207.sql, 0212.sql and 0213.sql") {
		t.Fatalf("missing rights: %v", err)
	}
	failure := errors.New("connection lost")
	if err := requireIdentityGroupRights(ctx, groupRights{err: failure}); !errors.Is(err, failure) {
		t.Fatalf("a failed check: %v", err)
	}
	if err := requireIdentityGroupRights(ctx, groupRights{}); err != nil {
		t.Fatalf("every right: %v", err)
	}
	if err := requireIdentityGroupRights(ctx, struct{}{}); err != nil {
		t.Fatalf("a store without groups: %v", err)
	}
}

type scimRights struct {
	missing []string
	err     error
}

func (r scimRights) SCIMRightsMissing(context.Context) ([]string, error) {
	return r.missing, r.err
}

// The API does not start while its account lacks a right of 0200's script,
// and names the script; with every right, or on a store without SCIM, it
// starts.
func TestAPIRefusesToStartWithoutTheSCIMRights(t *testing.T) {
	ctx := context.Background()
	err := requireSCIMRights(ctx, scimRights{missing: []string{"SELECT on enterprise_scim_users"}})
	if err == nil || !strings.Contains(err.Error(), "SELECT on enterprise_scim_users") || !strings.Contains(err.Error(), "runtime_rights/0200.sql") {
		t.Fatalf("missing rights: %v", err)
	}
	failure := errors.New("connection lost")
	if err := requireSCIMRights(ctx, scimRights{err: failure}); !errors.Is(err, failure) {
		t.Fatalf("a failed check: %v", err)
	}
	if err := requireSCIMRights(ctx, scimRights{}); err != nil {
		t.Fatalf("every right: %v", err)
	}
	if err := requireSCIMRights(ctx, struct{}{}); err != nil {
		t.Fatalf("a store without SCIM: %v", err)
	}
}

type emailRights struct{ missing []string }

func (r emailRights) EmailRightsMissing(context.Context) ([]string, error) { return r.missing, nil }

// Nor while it lacks a right of 0209's script.
func TestAPIRefusesToStartWithoutTheEmailRights(t *testing.T) {
	err := requireEmailRights(context.Background(), emailRights{missing: []string{"SELECT on email_outcomes"}})
	if err == nil || !strings.Contains(err.Error(), "SELECT on email_outcomes") || !strings.Contains(err.Error(), "runtime_rights/0209.sql") {
		t.Fatalf("missing rights: %v", err)
	}
	if err := requireEmailRights(context.Background(), emailRights{}); err != nil {
		t.Fatalf("every right: %v", err)
	}
}

type billingPauseRights struct{ missing []string }

func (r billingPauseRights) BillingPauseRightsMissing(context.Context) ([]string, error) {
	return r.missing, nil
}

// Nor while it lacks a right of 0211's script.
func TestAPIRefusesToStartWithoutTheBillingPauseRights(t *testing.T) {
	err := requireBillingPauseRights(context.Background(), billingPauseRights{missing: []string{"UPDATE on billing_pauses"}})
	if err == nil || !strings.Contains(err.Error(), "UPDATE on billing_pauses") || !strings.Contains(err.Error(), "runtime_rights/0211.sql") {
		t.Fatalf("missing rights: %v", err)
	}
	if err := requireBillingPauseRights(context.Background(), billingPauseRights{}); err != nil {
		t.Fatalf("every right: %v", err)
	}
}

type billingTrialRights struct{ missing []string }

func (r billingTrialRights) BillingTrialRightsMissing(context.Context) ([]string, error) {
	return r.missing, nil
}

// Nor while it lacks a right of 0216's script.
func TestAPIRefusesToStartWithoutTheBillingTrialRights(t *testing.T) {
	err := requireBillingTrialRights(context.Background(), billingTrialRights{missing: []string{"DELETE on billing_trial_answers", "INSERT on marketing_consents"}})
	if err == nil || !strings.Contains(err.Error(), "DELETE on billing_trial_answers, INSERT on marketing_consents") || !strings.Contains(err.Error(), "runtime_rights/0216.sql") {
		t.Fatalf("missing rights: %v", err)
	}
	if err := requireBillingTrialRights(context.Background(), billingTrialRights{}); err != nil {
		t.Fatalf("every right: %v", err)
	}
}

type restShareRights struct{ missing []string }

func (r restShareRights) RestShareRightsMissing(_ context.Context, write bool) ([]string, error) {
	if !write {
		return nil, nil
	}
	return r.missing, nil
}

// Nor while it lacks a right of 0217's script: the API writes the table.
func TestAPIRefusesToStartWithoutTheRestShareRights(t *testing.T) {
	err := requireRestShareRights(context.Background(), restShareRights{missing: []string{"DELETE on rest_shares"}})
	if err == nil || !strings.Contains(err.Error(), "DELETE on rest_shares") || !strings.Contains(err.Error(), "runtime_rights/0217.sql") {
		t.Fatalf("missing rights: %v", err)
	}
	if err := requireRestShareRights(context.Background(), restShareRights{}); err != nil {
		t.Fatalf("every right: %v", err)
	}
}

type deletionRights struct {
	missing []string
	err     error
}

func (r deletionRights) DeletionRightsMissing(context.Context) ([]string, error) {
	return r.missing, r.err
}

// The API does not start while its account lacks a right of the scripts of 0208 and 0214.
func TestAPIRefusesToStartWithoutTheDeletionRights(t *testing.T) {
	ctx := context.Background()
	err := requireDeletionRights(ctx, deletionRights{missing: []string{"EXECUTE on cxt_read_deletion"}})
	if err == nil || !strings.Contains(err.Error(), "EXECUTE on cxt_read_deletion") || !strings.Contains(err.Error(), "runtime_rights/0208.sql and 0214.sql") {
		t.Fatalf("missing rights: %v", err)
	}
	failure := errors.New("connection lost")
	if err := requireDeletionRights(ctx, deletionRights{err: failure}); !errors.Is(err, failure) {
		t.Fatalf("a failed check: %v", err)
	}
	if err := requireDeletionRights(ctx, deletionRights{}); err != nil {
		t.Fatalf("every right: %v", err)
	}
}
