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
