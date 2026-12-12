package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type ipPolicyRights struct {
	missing []string
	err     error
	write   bool
}

func (r *ipPolicyRights) IPPolicyRightsMissing(_ context.Context, write bool) ([]string, error) {
	r.write = write
	return r.missing, r.err
}

// The API does not start while its account lacks a right of 0199's script
// (it checks the writer's rights: it records refusals), and says which and
// what to run; with every right it starts.
func TestAPIRefusesToStartWithoutTheIPPolicyRights(t *testing.T) {
	ctx := context.Background()
	rights := &ipPolicyRights{missing: []string{"SELECT on enterprise_ip_policies", "INSERT on enterprise_ip_denials"}}
	err := requireIPPolicyRights(ctx, rights)
	if err == nil || !rights.write || !strings.Contains(err.Error(), "SELECT on enterprise_ip_policies, INSERT on enterprise_ip_denials") || !strings.Contains(err.Error(), "runtime_rights/0199.sql") {
		t.Fatalf("missing rights: %v (write %v)", err, rights.write)
	}
	failure := errors.New("connection lost")
	if err := requireIPPolicyRights(ctx, &ipPolicyRights{err: failure}); !errors.Is(err, failure) {
		t.Fatalf("a failed check: %v", err)
	}
	if err := requireIPPolicyRights(ctx, &ipPolicyRights{}); err != nil {
		t.Fatalf("every right: %v", err)
	}
}
