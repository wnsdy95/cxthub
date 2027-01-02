//go:build postgres

package store

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Each check of the server's rights names what is missing in a fixed order,
// counts a table that does not exist as rights that are missing, and looks
// where it says: the server's own checks in the public schema, the one of the
// document conversion along the account's search path.
func TestPGRightsMissingNamesEachRightInOrder(t *testing.T) {
	fixture, storage := migrationVerificationStorePG(t)
	if _, err := storage.ApplyPublicMigrations(fixture.ctx, migrationVerificationBundlePG); err != nil {
		t.Fatal(err)
	}
	role := runtimeRightsAccount(t, fixture, "cxt_rights_order_")
	quoted := pgx.Identifier{role}.Sanitize()
	account := func(path string) *PostgresStore {
		config := fixture.config.Copy()
		config.ConnConfig.RuntimeParams["search_path"] = path
		config.ConnConfig.RuntimeParams["role"] = role
		pool, err := pgxpool.NewWithConfig(fixture.ctx, config)
		if err != nil {
			t.Fatal(err)
		}
		st := &PostgresStore{pool: pool}
		t.Cleanup(st.Close)
		return st
	}
	inPublic, elsewhere := account("public"), account("pg_catalog")
	sinks := []string{
		"SELECT on enterprise_audit_sinks", "INSERT on enterprise_audit_sinks", "UPDATE on enterprise_audit_sinks", "DELETE on enterprise_audit_sinks",
		"SELECT on enterprise_audit_outbox", "INSERT on enterprise_audit_outbox", "UPDATE on enterprise_audit_outbox", "DELETE on enterprise_audit_outbox",
	}
	policies := []string{
		"SELECT on enterprise_ip_policies", "INSERT on enterprise_ip_policies", "UPDATE on enterprise_ip_policies",
		"SELECT on enterprise_ip_denials", "INSERT on enterprise_ip_denials", "UPDATE on enterprise_ip_denials", "DELETE on enterprise_ip_denials",
	}
	scim := []string{
		"SELECT on enterprise_scim_tokens", "INSERT on enterprise_scim_tokens", "UPDATE on enterprise_scim_tokens",
		"SELECT on enterprise_scim_users", "INSERT on enterprise_scim_users", "UPDATE on enterprise_scim_users", "DELETE on enterprise_scim_users",
	}
	conversion := []string{
		"SELECT on anchored_sessions", "UPDATE on anchored_sessions",
		"SELECT on repo_blobs", "DELETE on repo_blobs", "SELECT on blobs", "UPDATE on blobs", "DELETE on blobs",
		"INSERT on doc_finalization_jobs", "UPDATE on doc_finalization_jobs",
		"INSERT on doc_read_indexes_v3", "INSERT on doc_read_block_locations_v3",
		"INSERT on doc_read_blocks_v3", "INSERT on doc_read_block_events_v3", "INSERT on doc_search_events_v2",
	}
	// The checks of tables on which the server needs all four rights. The one
	// of deletions goes on with functions, which are not looked at here.
	whole := []struct {
		name    string
		tables  []string
		missing func(*PostgresStore, context.Context) ([]string, error)
	}{
		{"identity groups", []string{"identity_groups", "identity_group_members", "identity_group_mappings", "identity_group_grants", "identity_group_changes", "identity_group_ended", "identity_group_pending", "identity_group_leavers", "identity_group_sources"}, (*PostgresStore).IdentityGroupRightsMissing},
		{"e-mails", []string{"email_outcomes", "notice_emails"}, (*PostgresStore).EmailRightsMissing},
		{"deletions", []string{"deletion_emails"}, (*PostgresStore).DeletionRightsMissing},
		{"trials", []string{"billing_trial_answers", "marketing_consents"}, (*PostgresStore).BillingTrialRightsMissing},
		{"rest shares", []string{"rest_shares"}, func(st *PostgresStore, ctx context.Context) ([]string, error) {
			return st.RestShareRightsMissing(ctx, true)
		}},
	}
	checkWhole := func(when string, st *PostgresStore, missing func(table string) bool) {
		t.Helper()
		for _, row := range whole {
			var want []string
			for _, table := range row.tables {
				if missing(table) {
					want = append(want, "SELECT on "+table, "INSERT on "+table, "UPDATE on "+table, "DELETE on "+table)
				}
			}
			got, err := row.missing(st, fixture.ctx)
			got = slices.DeleteFunc(got, func(right string) bool { return strings.HasPrefix(right, "EXECUTE on ") })
			if err != nil || !slices.Equal(got, want) {
				t.Errorf("%s: %s: %q %v, want %q", when, row.name, got, err, want)
			}
		}
	}
	every, none := func(string) bool { return true }, func(string) bool { return false }
	check := func(when string, st *PostgresStore, wantSinks, wantPolicies, wantSCIM, wantConversion []string) {
		t.Helper()
		if got, err := st.AuditSinkRightsMissing(fixture.ctx); err != nil || !slices.Equal(got, wantSinks) {
			t.Errorf("%s: audit sinks: %q %v, want %q", when, got, err, wantSinks)
		}
		if got, err := st.EnterpriseIPPolicyRightsMissing(fixture.ctx, true); err != nil || !slices.Equal(got, wantPolicies) {
			t.Errorf("%s: IP policies: %q %v, want %q", when, got, err, wantPolicies)
		}
		if got, err := st.SCIMRightsMissing(fixture.ctx); err != nil || !slices.Equal(got, wantSCIM) {
			t.Errorf("%s: SCIM: %q %v, want %q", when, got, err, wantSCIM)
		}
		if got, err := st.RootConversionRightsMissing(fixture.ctx); err != nil || !slices.Equal(got, wantConversion) {
			t.Errorf("%s: conversion: %q %v, want %q", when, got, err, wantConversion)
		}
	}
	check("without rights", inPublic, sinks, policies, scim, conversion)
	checkWhole("without rights", inPublic, every)

	if _, err := fixture.observer.Exec(fixture.ctx, "GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO "+quoted); err != nil {
		t.Fatal(err)
	}
	check("with every right", inPublic, nil, nil, nil, nil)
	check("with every right and another search path", elsewhere, nil, nil, nil, conversion)
	checkWhole("with every right and another search path", elsewhere, none)

	for _, table := range []string{"enterprise_audit_outbox", "enterprise_ip_denials", "enterprise_scim_users", "doc_search_events_v2", "identity_group_grants", "notice_emails"} {
		if _, err := fixture.observer.Exec(fixture.ctx, "ALTER TABLE public."+table+" RENAME TO "+table+"_gone"); err != nil {
			t.Fatal(err)
		}
	}
	check("without six tables", inPublic, sinks[4:], policies[3:], scim[3:], conversion[13:])
	checkWhole("without six tables", inPublic, func(table string) bool { return table == "identity_group_grants" || table == "notice_emails" })
}
