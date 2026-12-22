//go:build postgres

package store

import (
	"slices"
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
	conversion := []string{
		"SELECT on anchored_sessions", "UPDATE on anchored_sessions",
		"SELECT on repo_blobs", "DELETE on repo_blobs", "SELECT on blobs", "UPDATE on blobs", "DELETE on blobs",
		"INSERT on doc_finalization_jobs", "UPDATE on doc_finalization_jobs",
		"INSERT on doc_read_indexes_v3", "INSERT on doc_read_block_locations_v3",
		"INSERT on doc_read_blocks_v3", "INSERT on doc_read_block_events_v3", "INSERT on doc_search_events_v2",
	}
	check := func(when string, st *PostgresStore, wantSinks, wantPolicies, wantConversion []string) {
		t.Helper()
		if got, err := st.AuditSinkRightsMissing(fixture.ctx); err != nil || !slices.Equal(got, wantSinks) {
			t.Errorf("%s: audit sinks: %q %v, want %q", when, got, err, wantSinks)
		}
		if got, err := st.EnterpriseIPPolicyRightsMissing(fixture.ctx, true); err != nil || !slices.Equal(got, wantPolicies) {
			t.Errorf("%s: IP policies: %q %v, want %q", when, got, err, wantPolicies)
		}
		if got, err := st.RootConversionRightsMissing(fixture.ctx); err != nil || !slices.Equal(got, wantConversion) {
			t.Errorf("%s: conversion: %q %v, want %q", when, got, err, wantConversion)
		}
	}
	check("without rights", inPublic, sinks, policies, conversion)

	if _, err := fixture.observer.Exec(fixture.ctx, "GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO "+quoted); err != nil {
		t.Fatal(err)
	}
	check("with every right", inPublic, nil, nil, nil)
	check("with every right and another search path", elsewhere, nil, nil, conversion)

	for _, table := range []string{"enterprise_audit_outbox", "enterprise_ip_denials", "doc_search_events_v2"} {
		if _, err := fixture.observer.Exec(fixture.ctx, "ALTER TABLE public."+table+" RENAME TO "+table+"_gone"); err != nil {
			t.Fatal(err)
		}
	}
	check("without three tables", inPublic, sinks[4:], policies[3:], conversion[13:])
}
