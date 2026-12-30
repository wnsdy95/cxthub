//go:build postgres

package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// runtimeRightsAccount makes an account of the server that is not the owner
// of any table, and removes it with what it was given when the test ends.
func runtimeRightsAccount(t *testing.T, fixture *processAdmissionPGFixture, prefix string) string {
	t.Helper()
	role := domain.NewID(prefix)
	quoted := pgx.Identifier{role}.Sanitize()
	if _, err := fixture.observer.Exec(fixture.ctx, "CREATE ROLE "+quoted+" NOLOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dropTestAccount(t, fixture, quoted) })
	if _, err := fixture.observer.Exec(fixture.ctx, "GRANT USAGE ON SCHEMA public TO "+quoted); err != nil {
		t.Fatal(err)
	}
	return role
}

// dropTestAccount removes an account a test made and what it was given. It
// has a context of its own: the one of the fixture has ended by then.
func dropTestAccount(t *testing.T, fixture *processAdmissionPGFixture, quoted string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, drop := range []string{"DROP OWNED BY ", "DROP ROLE "} {
		if _, err := fixture.observer.Exec(ctx, drop+quoted); err != nil {
			t.Errorf("%s%s: %v", drop, quoted, err)
		}
	}
}

// runtimeRight answers whether an account may do what on a table.
func runtimeRight(t *testing.T, fixture *processAdmissionPGFixture, role, table, right string) bool {
	t.Helper()
	var may bool
	if err := fixture.observer.QueryRow(fixture.ctx, `SELECT has_table_privilege($1, $2, $3)`, role, "public."+table, right).Scan(&may); err != nil {
		t.Fatal(err)
	}
	return may
}

// On a database the migrations made, an account of the server may not use the
// tables of 0161 to 0170, the one of 0172, the three of 0173, the one of 0176, whatever it may
// do on repos.
// Each rights script lets the account that writes repos read, insert and
// update on each of its tables and delete from the ones the server deletes
// from; the account that only reads repos reads them, unless the script
// keeps its tables for writers; an account without
// rights on repos gets nothing. It grants nothing else, and running it again
// changes nothing.
func TestPGRuntimeRightsGiveTheNewTablesTheRightsOfRepos(t *testing.T) {
	for _, script := range []string{runtimeRights0161, runtimeRights0172, runtimeRights0173, runtimeRights0176, runtimeRights0180, runtimeRights0182, runtimeRights0197, runtimeRights0201, runtimeRights0210, runtimeRights0217} {
		t.Run(filepath.Base(script), func(t *testing.T) { checkPGRuntimeRights(t, script, true) })
	}
}

// The script of 0184 gives the kept session reports only to the account that
// writes repos: no account that only reads, such as a read-only MCP account,
// may read a kept report.
func TestPGRuntimeRights0184GiveTheKeptReportsOnlyToWriters(t *testing.T) {
	checkPGRuntimeRights(t, runtimeRights0184, false)
}

// The script of 0187 gives the setting change requests and their e-mail only
// to the account that writes repos: they hold requesters' notes and
// recipients' addresses, which a read-only MCP account never needs.
func TestPGRuntimeRights0187GiveTheRequestsOnlyToWriters(t *testing.T) {
	checkPGRuntimeRights(t, runtimeRights0187, false)
}

// The script of 0189 gives the names of collectors only to the account that
// writes repos, and lets it delete from reported_collectors.
func TestPGRuntimeRights0189GiveTheCollectorNamesOnlyToWriters(t *testing.T) {
	checkPGRuntimeRights(t, runtimeRights0189, false)
}

// The script of 0190 gives the upload tokens only to the account that writes
// repos: the table holds the hashes of their secrets, which a read-only MCP
// account never needs.
func TestPGRuntimeRights0190GiveTheUploadTokensOnlyToWriters(t *testing.T) {
	checkPGRuntimeRights(t, runtimeRights0190, false)
}

// The script of 0195 gives the list of what only kept reports hold only to
// the account that writes repos.
func TestPGRuntimeRights0195GiveTheKeptBlobsOnlyToWriters(t *testing.T) {
	checkPGRuntimeRights(t, runtimeRights0195, false)
}

// The script of 0193 gives the audit sinks and their outbox only to the
// account that writes repos: the sinks hold sealed credentials, and only the
// API records enterprise audit events.
func TestPGRuntimeRights0193GiveTheSinksOnlyToWriters(t *testing.T) {
	checkPGRuntimeRights(t, runtimeRights0193, false)
}

// The API refuses to start while its account lacks the rights of 0193:
// before the script the check names each one, after it none; the account
// that applied the migrations owns the tables and lacks none.
func TestPGAuditSinkRightsMissingUntilTheScriptRuns(t *testing.T) {
	fixture, storage := migrationVerificationStorePG(t)
	if _, err := storage.ApplyPublicMigrations(fixture.ctx, migrationVerificationBundlePG); err != nil {
		t.Fatal(err)
	}
	writer := runtimeRightsAccount(t, fixture, "cxt_rights_writer_")
	if _, err := fixture.observer.Exec(fixture.ctx, "GRANT SELECT, INSERT, UPDATE ON public.repos TO "+pgx.Identifier{writer}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	config := fixture.config.Copy()
	config.ConnConfig.RuntimeParams["search_path"] = "public"
	config.ConnConfig.RuntimeParams["role"] = writer
	pool, err := pgxpool.NewWithConfig(fixture.ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	account := &PostgresStore{pool: pool}
	t.Cleanup(account.Close)
	missing, err := account.AuditSinkRightsMissing(fixture.ctx)
	if err != nil || len(missing) != 8 || missing[0] != "SELECT on enterprise_audit_sinks" || missing[7] != "DELETE on enterprise_audit_outbox" {
		t.Fatalf("before the script: %q %v", missing, err)
	}
	script, err := os.ReadFile(runtimeRights0193)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.observer.Exec(fixture.ctx, string(script)); err != nil {
		t.Fatal(err)
	}
	if missing, err = account.AuditSinkRightsMissing(fixture.ctx); err != nil || len(missing) != 0 {
		t.Fatalf("after the script: %q %v", missing, err)
	}
	if missing, err = storage.AuditSinkRightsMissing(fixture.ctx); err != nil || len(missing) != 0 {
		t.Fatalf("the owner: %q %v", missing, err)
	}
}

// The script of 0200 gives the SCIM tokens and provisioned identities only to
// the account that writes repos: the MCP server neither serves SCIM nor
// completes a verification.
func TestPGRuntimeRights0200GiveSCIMOnlyToWriters(t *testing.T) {
	checkPGRuntimeRights(t, runtimeRights0200, false)
}

// The API refuses to start while its account lacks the rights of 0200:
// before the script the check names each one, after it none.
func TestPGSCIMRightsMissingUntilTheScriptRuns(t *testing.T) {
	fixture, storage := migrationVerificationStorePG(t)
	if _, err := storage.ApplyPublicMigrations(fixture.ctx, migrationVerificationBundlePG); err != nil {
		t.Fatal(err)
	}
	writer := runtimeRightsAccount(t, fixture, "cxt_rights_writer_")
	if _, err := fixture.observer.Exec(fixture.ctx, "GRANT SELECT, INSERT, UPDATE ON public.repos TO "+pgx.Identifier{writer}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	config := fixture.config.Copy()
	config.ConnConfig.RuntimeParams["search_path"] = "public"
	config.ConnConfig.RuntimeParams["role"] = writer
	pool, err := pgxpool.NewWithConfig(fixture.ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	account := &PostgresStore{pool: pool}
	t.Cleanup(account.Close)
	missing, err := account.SCIMRightsMissing(fixture.ctx)
	if err != nil || len(missing) != 7 || missing[0] != "SELECT on enterprise_scim_tokens" || missing[6] != "DELETE on enterprise_scim_users" {
		t.Fatalf("before the script: %q %v", missing, err)
	}
	script, err := os.ReadFile(runtimeRights0200)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.observer.Exec(fixture.ctx, string(script)); err != nil {
		t.Fatal(err)
	}
	if missing, err = account.SCIMRightsMissing(fixture.ctx); err != nil || len(missing) != 0 {
		t.Fatalf("after the script: %q %v", missing, err)
	}
	if missing, err = storage.SCIMRightsMissing(fixture.ctx); err != nil || len(missing) != 0 {
		t.Fatalf("the owner: %q %v", missing, err)
	}
}

// The script of 0206 gives the identity provider groups only to the account
// that writes repos, and the API refuses to start until it has run.
func TestPGRuntimeRights0206GiveGroupsOnlyToWriters(t *testing.T) {
	checkPGRuntimeRights(t, runtimeRights0206, false)
}

// So does the script of 0207 with what they give access to.
func TestPGRuntimeRights0207GiveGroupAccessOnlyToWriters(t *testing.T) {
	checkPGRuntimeRights(t, runtimeRights0207, false)
}

// So does the script of 0209 with the outcomes and the notices.
func TestPGRuntimeRights0209GiveEmailsOnlyToWriters(t *testing.T) {
	checkPGRuntimeRights(t, runtimeRights0209, false)
}

// So does the script of 0211 with the plans deletions paused.
func TestPGRuntimeRights0211GivePausedPlansOnlyToWriters(t *testing.T) {
	checkPGRuntimeRights(t, runtimeRights0211, false)
}

// So does the script of 0212 with who left an organization.
func TestPGRuntimeRights0212GiveLeaversOnlyToWriters(t *testing.T) {
	checkPGRuntimeRights(t, runtimeRights0212, false)
}

// So does the script of 0213 with how reading the GitHub teams went.
func TestPGRuntimeRights0213GiveSourcesOnlyToWriters(t *testing.T) {
	checkPGRuntimeRights(t, runtimeRights0213, false)
}

// So does the script of 0216 with the answers of the trials and the consent to mail.
func TestPGRuntimeRights0216GiveTrialAnswersOnlyToWriters(t *testing.T) {
	checkPGRuntimeRights(t, runtimeRights0216, false)
}

// They are all the API's account needs to keep, read and forget both.
func TestPGRuntimeRights0216AreEnoughForAnswersAndConsents(t *testing.T) {
	fixture, storage := migrationVerificationStorePG(t)
	if _, err := storage.ApplyPublicMigrations(fixture.ctx, migrationVerificationBundlePG); err != nil {
		t.Fatal(err)
	}
	const person = "u_consenting"
	if err := storage.UpsertUser(fixture.ctx, domain.User{ID: person, Email: "alex@example.test", Name: "Alex", Username: "alex"}); err != nil {
		t.Fatal(err)
	}
	writer := pgx.Identifier{runtimeRightsAccount(t, fixture, "cxt_rights_writer_")}.Sanitize()
	script, err := os.ReadFile(runtimeRights0216)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.observer.Exec(fixture.ctx, "GRANT SELECT, INSERT, UPDATE ON public.repos, public.users TO "+writer+";"+string(script)); err != nil {
		t.Fatal(err)
	}
	config := fixture.config.Copy()
	config.ConnConfig.RuntimeParams["search_path"] = "public"
	config.ConnConfig.RuntimeParams["role"] = strings.Trim(writer, `"`)
	pool, err := pgxpool.NewWithConfig(fixture.ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	account := &PostgresStore{pool: pool}
	t.Cleanup(account.Close)
	now := time.Now().UTC()
	for _, consented := range []bool{true, false} {
		if err := account.SaveMarketingConsent(fixture.ctx, person, consented, now); err != nil {
			t.Fatal(err)
		}
		if said, err := account.MarketingConsent(fixture.ctx, person); err != nil || said.Consented != consented {
			t.Fatalf("the consent: %+v %v", said, err)
		}
		if err := account.SaveBillingTrialAnswers(fixture.ctx, person, domain.BillingTrialAnswers{Name: "Alex", JobLevel: "lead", Role: "it", CompanySize: "s1", Purposes: []string{"audit"}}, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := account.PruneBillingTrialAnswers(fixture.ctx, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := account.BillingTrialAnswers(fixture.ctx, person); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("forgotten answers: %v", err)
	}
	if _, err := account.pool.Exec(fixture.ctx, `DELETE FROM marketing_consents WHERE account_id=$1`, person); err != nil {
		t.Fatal(err)
	}
}

func TestPGIdentityGroupRightsMissingUntilTheScriptRuns(t *testing.T) {
	fixture, storage := migrationVerificationStorePG(t)
	if _, err := storage.ApplyPublicMigrations(fixture.ctx, migrationVerificationBundlePG); err != nil {
		t.Fatal(err)
	}
	writer := runtimeRightsAccount(t, fixture, "cxt_rights_writer_")
	if _, err := fixture.observer.Exec(fixture.ctx, "GRANT SELECT, INSERT, UPDATE ON public.repos TO "+pgx.Identifier{writer}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	config := fixture.config.Copy()
	config.ConnConfig.RuntimeParams["search_path"] = "public"
	config.ConnConfig.RuntimeParams["role"] = writer
	pool, err := pgxpool.NewWithConfig(fixture.ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	account := &PostgresStore{pool: pool}
	t.Cleanup(account.Close)
	missing, err := account.IdentityGroupRightsMissing(fixture.ctx)
	if err != nil || len(missing) != 36 || missing[0] != "SELECT on identity_groups" || missing[7] != "DELETE on identity_group_members" || missing[27] != "DELETE on identity_group_pending" {
		t.Fatalf("before the scripts: %q %v", missing, err)
	}
	for _, path := range []string{runtimeRights0206, runtimeRights0207, runtimeRights0212, runtimeRights0213} {
		if missing, err = account.IdentityGroupRightsMissing(fixture.ctx); err != nil || len(missing) == 0 {
			t.Fatalf("before %s: %q %v", path, missing, err)
		}
		script, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fixture.observer.Exec(fixture.ctx, string(script)); err != nil {
			t.Fatal(err)
		}
	}
	if missing, err = account.IdentityGroupRightsMissing(fixture.ctx); err != nil || len(missing) != 0 {
		t.Fatalf("after the scripts: %q %v", missing, err)
	}
}

// The script of 0202 lets every account that reads or writes repos read
// blob_rewrites, and none write it. The trigger on blobs writes it with the
// owner's rights, so an account that may rewrite a blob does so before the
// script has run as after, and its rewrite is recorded.
func TestPGRuntimeRights0202OnlyReadBlobRewrites(t *testing.T) {
	fixture, storage := migrationVerificationStorePG(t)
	if _, err := storage.ApplyPublicMigrations(fixture.ctx, migrationVerificationBundlePG); err != nil {
		t.Fatal(err)
	}
	writer := runtimeRightsAccount(t, fixture, "cxt_rights_writer_")
	reader := runtimeRightsAccount(t, fixture, "cxt_rights_reader_")
	other := runtimeRightsAccount(t, fixture, "cxt_rights_other_")
	for _, statement := range []string{
		"GRANT SELECT, INSERT, UPDATE ON public.repos TO " + pgx.Identifier{writer}.Sanitize(),
		// The writer may do what a rewrite of a blob touches, through the
		// other triggers on blobs, but nothing on blob_rewrites.
		"GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO " + pgx.Identifier{writer}.Sanitize(),
		"REVOKE ALL ON public.blob_rewrites FROM " + pgx.Identifier{writer}.Sanitize(),
		"GRANT SELECT ON public.repos TO " + pgx.Identifier{reader}.Sanitize(),
	} {
		if _, err := fixture.observer.Exec(fixture.ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	rewrite := func(body string) {
		t.Helper()
		hash := domain.HashContent([]byte(writer))
		tx, err := fixture.observer.Begin(fixture.ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(fixture.ctx)
		if _, err := tx.Exec(fixture.ctx, `INSERT INTO public.blobs(hash,bytes) VALUES($1,'first') ON CONFLICT DO NOTHING`, string(hash)); err != nil {
			t.Fatal(err)
		}
		for _, statement := range []string{"SET LOCAL ROLE " + pgx.Identifier{writer}.Sanitize(), "SET LOCAL search_path = public"} {
			if _, err := tx.Exec(fixture.ctx, statement); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := tx.Exec(fixture.ctx, `UPDATE blobs SET bytes=$2 WHERE hash=$1`, string(hash), []byte(body)); err != nil {
			t.Fatal("the account could not rewrite a blob", err)
		}
		if _, err := tx.Exec(fixture.ctx, "RESET ROLE"); err != nil {
			t.Fatal(err)
		}
		var recorded bool
		if err := tx.QueryRow(fixture.ctx, `SELECT EXISTS(SELECT 1 FROM public.blob_rewrites WHERE hash=$1 AND change_xid=pg_current_xact_id())`, string(hash)).Scan(&recorded); err != nil || !recorded {
			t.Fatal("the rewrite was not recorded", recorded, err)
		}
	}
	rewrite("before the script")
	script, err := os.ReadFile(runtimeRights0202)
	if err != nil {
		t.Fatal(err)
	}
	for run := 1; run <= 2; run++ {
		if _, err := fixture.observer.Exec(fixture.ctx, string(script)); err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
		for _, right := range []string{"SELECT", "INSERT", "UPDATE", "DELETE", "TRUNCATE", "REFERENCES", "TRIGGER"} {
			for _, role := range []string{writer, reader} {
				if got := runtimeRight(t, fixture, role, "blob_rewrites", right); got != (right == "SELECT") {
					t.Fatalf("run %d: %s may %s on blob_rewrites: %v", run, role, right, got)
				}
			}
			if runtimeRight(t, fixture, other, "blob_rewrites", right) {
				t.Fatalf("run %d: an account without rights on repos may %s on blob_rewrites", run, right)
			}
		}
	}
	rewrite("after the script")
}

// checkPGRuntimeRights runs the script twice; readersRead says whether an
// account that only reads repos is to read the script's tables.
func checkPGRuntimeRights(t *testing.T, path string, readersRead bool) {
	fixture, storage := migrationVerificationStorePG(t)
	if _, err := storage.ApplyPublicMigrations(fixture.ctx, migrationVerificationBundlePG); err != nil {
		t.Fatal(err)
	}
	writer := runtimeRightsAccount(t, fixture, "cxt_rights_writer_")
	reader := runtimeRightsAccount(t, fixture, "cxt_rights_reader_")
	other := runtimeRightsAccount(t, fixture, "cxt_rights_other_")
	// As on cxthub.io, the writer may not delete from repos.
	for _, statement := range []string{
		"GRANT SELECT, INSERT, UPDATE ON public.repos TO " + pgx.Identifier{writer}.Sanitize(),
		"GRANT SELECT ON public.repos TO " + pgx.Identifier{reader}.Sanitize(),
	} {
		if _, err := fixture.observer.Exec(fixture.ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	tables := runtimeRightsTables(t, path)
	deleted := map[string]bool{}
	for _, table := range runtimeRightsDeleted(t, path) {
		deleted[table] = true
	}
	for _, table := range tables {
		if runtimeRight(t, fixture, writer, table, "SELECT") {
			t.Fatalf("before the script, the writer may read %s", table)
		}
	}
	script, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for run := 1; run <= 2; run++ {
		if _, err := fixture.observer.Exec(fixture.ctx, string(script)); err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
		for _, table := range tables {
			for _, right := range []string{"SELECT", "INSERT", "UPDATE", "DELETE"} {
				if got, want := runtimeRight(t, fixture, writer, table, right), right != "DELETE" || deleted[table]; got != want {
					t.Fatalf("run %d: the writer may %s on %s: %v", run, right, table, got)
				}
				if got := runtimeRight(t, fixture, reader, table, right); got != (readersRead && right == "SELECT") {
					t.Fatalf("run %d: the reader may %s on %s: %v", run, right, table, got)
				}
				if runtimeRight(t, fixture, other, table, right) {
					t.Fatalf("run %d: an account without rights on repos may %s on %s", run, right, table)
				}
			}
			for _, right := range []string{"TRUNCATE", "REFERENCES", "TRIGGER"} {
				if runtimeRight(t, fixture, writer, table, right) {
					t.Fatalf("run %d: the writer was given %s on %s", run, right, table)
				}
			}
		}
		for _, table := range runtimeRightsLaterDeletes(t, path) {
			if !runtimeRight(t, fixture, writer, table, "DELETE") || runtimeRight(t, fixture, reader, table, "DELETE") || runtimeRight(t, fixture, other, table, "DELETE") {
				t.Fatalf("run %d: only the writer is to delete from %s", run, table)
			}
		}
		if runtimeRight(t, fixture, writer, "schema_migrations", "INSERT") {
			t.Fatalf("run %d: the writer may write the migration history", run)
		}
	}
}

// The rights script of 0175 lets the account that writes repos execute the
// billing function, and no other account: not one that only reads repos, not
// one without rights on repos, and not PUBLIC. It grants nothing on
// storage_accounts, and running it again changes nothing.
func TestPGRuntimeRights0175GiveTheBillingFunctionToWriters(t *testing.T) {
	checkPGRuntimeRightsFunction(t, runtimeRights0175, "public.cxt_billing_put_policy(text, text, bigint)", "storage_accounts", "INSERT", "UPDATE")
}

// The rights script of 0181 lets the account that writes repos execute the
// function that releases an old repository address, and no other account. It
// grants no deletion of reserved addresses, and running it again changes
// nothing.
func TestPGRuntimeRights0181GiveTheAddressFunctionToWriters(t *testing.T) {
	checkPGRuntimeRightsFunction(t, runtimeRights0181, "public.cxt_release_repository_path(text[], text)", "repository_path_aliases", "DELETE")
}

// The rights script of 0196 lets the account that writes repos execute the
// five functions that release and purge what a deleted repository,
// organization or enterprise held, and no other account. It grants no
// deletion of repos rows, and running it again changes nothing.
func TestPGRuntimeRights0196GiveTheDeletionFunctionsToWriters(t *testing.T) {
	checkPGRuntimeRightsFunctions(t, runtimeRights0196, []string{
		"public.cxt_release_deleted_repository(text)",
		"public.cxt_release_deleted_organization(text)",
		"public.cxt_release_deleted_enterprise(text)",
		"public.cxt_purge_deleted_repo_rows(text, integer)",
		"public.cxt_purge_deleted_repo(text)",
	}, "repos", "DELETE")
}

// The rights script of 0208 lets the account that writes repos execute the
// functions that archive, restore and end a deletion, and no other account.
func TestPGRuntimeRights0208GiveTheRestoreFunctionsToWriters(t *testing.T) {
	checkPGRuntimeRightsFunctions(t, runtimeRights0208, []string{
		"public.cxt_archive_deletion(text, text, text, text, text, timestamptz, text[], text[])",
		"public.cxt_restore_deletion(text, jsonb, text[], timestamptz)",
		"public.cxt_deletion_parents(text)",
		"public.cxt_deletion_roles(text, text)",
		"public.cxt_forget_archived_access(text, text)",
		"public.cxt_forget_archived_account(text, text)",
		"public.cxt_read_deletion(text)",
		"public.cxt_waiting_deletions(text, integer)",
		"public.cxt_waive_deletion_storage(text, boolean)",
		"public.cxt_finalize_deletion(text, text, text, timestamptz)",
		"public.cxt_release_deletion_holds(text, text)",
		"public.cxt_next_final_repository(text)",
		"public.cxt_finish_deletion()",
		"public.cxt_drop_final_audit_sinks(timestamptz)",
	}, "deletion_records", "SELECT", "INSERT", "UPDATE", "DELETE")
}

// The rights script of 0214 lets the account that writes repos execute the
// function that erases old audit logs, and no other account. It lets nobody
// delete audit events.
func TestPGRuntimeRights0214GiveTheAuditErasureToWriters(t *testing.T) {
	checkPGRuntimeRightsFunctions(t, runtimeRights0214, []string{"public.cxt_erase_final_audit(integer)"}, "organization_audit_events", "DELETE")
}

// Nobody but the owner has a right on the archive or on the functions that
// read its sealed secrets.
func TestPGRuntimeRights0208KeepTheArchiveClosed(t *testing.T) {
	fixture, storage := migrationVerificationStorePG(t)
	if _, err := storage.ApplyPublicMigrations(fixture.ctx, migrationVerificationBundlePG); err != nil {
		t.Fatal(err)
	}
	writer := runtimeRightsAccount(t, fixture, "cxt_rights_writer_")
	if _, err := fixture.observer.Exec(fixture.ctx, "GRANT SELECT, INSERT, UPDATE ON public.repos TO "+pgx.Identifier{writer}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{runtimeRights0208, runtimeRights0214} {
		script, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fixture.observer.Exec(fixture.ctx, string(script)); err != nil {
			t.Fatal(err)
		}
	}
	config := fixture.config.Copy()
	config.ConnConfig.RuntimeParams["search_path"] = "public"
	config.ConnConfig.RuntimeParams["role"] = writer
	pool, err := pgxpool.NewWithConfig(fixture.ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	account := &PostgresStore{pool: pool}
	t.Cleanup(account.Close)
	if missing, err := account.DeletionRightsMissing(fixture.ctx); err != nil || len(missing) != 0 {
		t.Fatalf("after the scripts the API lacks %q %v", missing, err)
	}
	if _, err := fixture.observer.Exec(fixture.ctx, "REVOKE EXECUTE ON FUNCTION public.cxt_read_deletion(text) FROM "+pgx.Identifier{writer}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	if missing, err := account.DeletionRightsMissing(fixture.ctx); err != nil || len(missing) != 1 || missing[0] != "EXECUTE on cxt_read_deletion" {
		t.Fatalf("the missing right: %q %v", missing, err)
	}
	for _, table := range []string{"deletions", "deletion_subjects", "deletion_records"} {
		for _, right := range []string{"SELECT", "INSERT", "UPDATE", "DELETE"} {
			if runtimeRight(t, fixture, writer, table, right) {
				t.Errorf("the writer has %s on %s", right, table)
			}
		}
	}
	var open string
	if err := fixture.observer.QueryRow(fixture.ctx, `SELECT coalesce(string_agg(p.proname, ','), '') FROM pg_proc p WHERE p.proname IN ('cxt_archived_secrets','cxt_reseal_archived','cxt_archive_rows','cxt_restore_rows','cxt_deletion_family','cxt_deletion_above','cxt_deletion_heir','cxt_forget_archived_repositories','cxt_deletion_repositories')
		AND has_function_privilege($1, p.oid, 'EXECUTE')`, writer).Scan(&open); err != nil || open != "" {
		t.Fatalf("the writer executes %s, %v", open, err)
	}
}

func checkPGRuntimeRightsFunction(t *testing.T, path, function, table string, withheld ...string) {
	t.Helper()
	checkPGRuntimeRightsFunctions(t, path, []string{function}, table, withheld...)
}

func checkPGRuntimeRightsFunctions(t *testing.T, path string, functions []string, table string, withheld ...string) {
	t.Helper()
	fixture, storage := migrationVerificationStorePG(t)
	if _, err := storage.ApplyPublicMigrations(fixture.ctx, migrationVerificationBundlePG); err != nil {
		t.Fatal(err)
	}
	writer := runtimeRightsAccount(t, fixture, "cxt_rights_writer_")
	reader := runtimeRightsAccount(t, fixture, "cxt_rights_reader_")
	other := runtimeRightsAccount(t, fixture, "cxt_rights_other_")
	for _, statement := range []string{
		"GRANT SELECT, INSERT, UPDATE ON public.repos TO " + pgx.Identifier{writer}.Sanitize(),
		"GRANT SELECT ON public.repos TO " + pgx.Identifier{reader}.Sanitize(),
	} {
		if _, err := fixture.observer.Exec(fixture.ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	may := func(role, function string) bool {
		t.Helper()
		var may bool
		if err := fixture.observer.QueryRow(fixture.ctx, `SELECT has_function_privilege($1, $2, 'EXECUTE')`, role, function).Scan(&may); err != nil {
			t.Fatal(err)
		}
		return may
	}
	for _, function := range functions {
		var public bool
		if err := fixture.observer.QueryRow(fixture.ctx, `SELECT EXISTS (SELECT 1 FROM pg_proc, aclexplode(coalesce(proacl, acldefault('f', proowner))) AS a WHERE oid = $1::regprocedure AND a.grantee = 0)`, function).Scan(&public); err != nil || public {
			t.Fatalf("PUBLIC may execute %s: %v %v", function, public, err)
		}
		if may(writer, function) {
			t.Fatalf("before the script, the writer may execute %s", function)
		}
	}
	script, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for run := 1; run <= 2; run++ {
		if _, err := fixture.observer.Exec(fixture.ctx, string(script)); err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
		for _, function := range functions {
			if !may(writer, function) || may(reader, function) || may(other, function) {
				t.Fatalf("run %d: %s: writer %v, reader %v, other %v", run, function, may(writer, function), may(reader, function), may(other, function))
			}
		}
		for _, right := range withheld {
			if runtimeRight(t, fixture, writer, table, right) {
				t.Fatalf("run %d: the writer was given %s on %s", run, right, table)
			}
		}
	}
}

// The rights script of 0179 lets the account that writes repos change only
// what is measured in a repository's storage account, write its objects,
// append to its ledger and execute the policy function; the account that only
// reads repos reads them; an account without rights on repos gets nothing.
// Running it again changes nothing.
func TestPGRuntimeRights0179CountStorageByRepository(t *testing.T) {
	fixture, storage := migrationVerificationStorePG(t)
	if _, err := storage.ApplyPublicMigrations(fixture.ctx, migrationVerificationBundlePG); err != nil {
		t.Fatal(err)
	}
	writer := runtimeRightsAccount(t, fixture, "cxt_rights_writer_")
	reader := runtimeRightsAccount(t, fixture, "cxt_rights_reader_")
	other := runtimeRightsAccount(t, fixture, "cxt_rights_other_")
	for _, statement := range []string{
		"GRANT SELECT, INSERT, UPDATE ON public.repos TO " + pgx.Identifier{writer}.Sanitize(),
		"GRANT SELECT ON public.repos TO " + pgx.Identifier{reader}.Sanitize(),
	} {
		if _, err := fixture.observer.Exec(fixture.ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	column := func(role, table, name, right string) bool {
		t.Helper()
		var may bool
		if err := fixture.observer.QueryRow(fixture.ctx, `SELECT has_column_privilege($1, $2, $3, $4)`, role, "public."+table, name, right).Scan(&may); err != nil {
			t.Fatal(err)
		}
		return may
	}
	execute := func(role string) bool {
		t.Helper()
		var may bool
		if err := fixture.observer.QueryRow(fixture.ctx, `SELECT has_function_privilege($1, 'public.cxt_billing_put_repository_policy(text, text, bigint)', 'EXECUTE')`, role).Scan(&may); err != nil {
			t.Fatal(err)
		}
		return may
	}
	script, err := os.ReadFile(runtimeRights0179)
	if err != nil {
		t.Fatal(err)
	}
	for run := 1; run <= 2; run++ {
		if _, err := fixture.observer.Exec(fixture.ctx, string(script)); err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
		for _, table := range []string{"storage_repository_accounts", "storage_repository_objects", "storage_repository_ledger", "storage_repository_source_objects"} {
			if !runtimeRight(t, fixture, writer, table, "SELECT") || !runtimeRight(t, fixture, reader, table, "SELECT") || runtimeRight(t, fixture, other, table, "SELECT") {
				t.Fatalf("run %d: who reads %s", run, table)
			}
		}
		for _, measured := range []string{"current_bytes", "changed_at", "last_tx", "tx_start_bytes", "tx_reconcile", "reconciled_at"} {
			if !column(writer, "storage_repository_accounts", measured, "UPDATE") || column(reader, "storage_repository_accounts", measured, "UPDATE") {
				t.Fatalf("run %d: who updates %s", run, measured)
			}
		}
		for _, policy := range []string{"plan", "included_bytes", "grace_bytes", "grace_until", "predates_limits", "policy_revision"} {
			if column(writer, "storage_repository_accounts", policy, "UPDATE") {
				t.Fatalf("run %d: the writer may write the policy column %s", run, policy)
			}
		}
		if !column(writer, "storage_repository_accounts", "repository_id", "INSERT") || column(writer, "storage_repository_accounts", "plan", "INSERT") {
			t.Fatalf("run %d: what the writer inserts in an account", run)
		}
		for _, right := range []string{"INSERT", "UPDATE", "DELETE"} {
			if !runtimeRight(t, fixture, writer, "storage_repository_objects", right) || runtimeRight(t, fixture, reader, "storage_repository_objects", right) {
				t.Fatalf("run %d: who may %s objects", run, right)
			}
		}
		if !runtimeRight(t, fixture, writer, "storage_repository_ledger", "INSERT") || runtimeRight(t, fixture, writer, "storage_repository_ledger", "UPDATE") || runtimeRight(t, fixture, writer, "storage_repository_ledger", "DELETE") {
			t.Fatalf("run %d: the writer may change the ledger", run)
		}
		if !execute(writer) || execute(reader) || execute(other) {
			t.Fatalf("run %d: who executes the policy function", run)
		}
		for _, right := range []string{"TRUNCATE", "REFERENCES", "TRIGGER"} {
			if runtimeRight(t, fixture, writer, "storage_repository_accounts", right) {
				t.Fatalf("run %d: the writer was given %s", run, right)
			}
		}
	}
}

// The script of 0062 lets only the account that writes repos delete from
// github_identities, and grants nothing else, also when it runs again.
func TestPGRuntimeRights0062LetWritersUnlinkGitHubAccounts(t *testing.T) {
	fixture, storage := migrationVerificationStorePG(t)
	if _, err := storage.ApplyPublicMigrations(fixture.ctx, migrationVerificationBundlePG); err != nil {
		t.Fatal(err)
	}
	writer := runtimeRightsAccount(t, fixture, "cxt_rights_writer_")
	reader := runtimeRightsAccount(t, fixture, "cxt_rights_reader_")
	for _, statement := range []string{
		"GRANT SELECT, INSERT, UPDATE ON public.repos TO " + pgx.Identifier{writer}.Sanitize(),
		"GRANT SELECT ON public.repos TO " + pgx.Identifier{reader}.Sanitize(),
	} {
		if _, err := fixture.observer.Exec(fixture.ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	script, err := os.ReadFile(runtimeRights0062)
	if err != nil {
		t.Fatal(err)
	}
	for run := 0; run <= 2; run++ {
		if run > 0 {
			if _, err := fixture.observer.Exec(fixture.ctx, string(script)); err != nil {
				t.Fatalf("run %d: %v", run, err)
			}
		}
		for _, right := range []string{"SELECT", "INSERT", "UPDATE", "DELETE", "TRUNCATE"} {
			if got := runtimeRight(t, fixture, writer, "github_identities", right); got != (run > 0 && right == "DELETE") {
				t.Fatalf("run %d: the writer may %s: %v", run, right, got)
			}
			if runtimeRight(t, fixture, reader, "github_identities", right) {
				t.Fatalf("run %d: the reader may %s", run, right)
			}
		}
	}
}

// The scripts stop, and grant nothing, where the migrations were not applied
// or no account but the owner may use repos.
func TestPGRuntimeRightsRefuseWhatTheyCannotDo(t *testing.T) {
	fixture, storage := migrationVerificationStorePG(t)
	scripts := map[string]string{runtimeRights0062: "apply migration 0062 first", runtimeRights0161: "apply migrations 0161 to 0170 first", runtimeRights0172: "apply migration 0172 first", runtimeRights0173: "apply migration 0173 first", runtimeRights0175: "apply migration 0175 first", runtimeRights0176: "apply migration 0176 first", runtimeRights0179: "apply migration 0179 first", runtimeRights0180: "apply migration 0180 first", runtimeRights0181: "apply migration 0181 first", runtimeRights0182: "apply migration 0182 first", runtimeRights0196: "apply migration 0196 first", runtimeRights0197: "apply migration 0197 first", runtimeRights0198: "apply migration 0198 first", runtimeRights0199: "apply migration 0199 first", runtimeRights0200: "apply migration 0200 first", runtimeRights0201: "apply migration 0201 first", runtimeRights0202: "apply migration 0202 first", runtimeRights0206: "apply migration 0206 first", runtimeRights0207: "apply migration 0207 first", runtimeRights0208: "apply migration 0208 first", runtimeRights0209: "apply migration 0209 first", runtimeRights0211: "apply migration 0211 first", runtimeRights0212: "apply migration 0212 first", runtimeRights0213: "apply migration 0213 first", runtimeRights0214: "apply migration 0214 first", runtimeRights0216: "apply migration 0216 first", runtimeRights0217: "apply migration 0217 first"}
	for path, missing := range scripts {
		script, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fixture.observer.Exec(fixture.ctx, string(script)); err == nil || !strings.Contains(err.Error(), missing) {
			t.Fatalf("%s before the migrations: %v", path, err)
		}
		if _, err := fixture.observer.Exec(fixture.ctx, "ROLLBACK"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := storage.ApplyPublicMigrations(fixture.ctx, migrationVerificationBundlePG); err != nil {
		t.Fatal(err)
	}
	for path := range scripts {
		script, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fixture.observer.Exec(fixture.ctx, string(script)); err == nil || !strings.Contains(err.Error(), "nothing was granted") {
			t.Fatalf("%s without an account on repos: %v", path, err)
		}
		if _, err := fixture.observer.Exec(fixture.ctx, "ROLLBACK"); err != nil {
			t.Fatal(err)
		}
	}
}

// The script of 0198 lets the account that writes repos read, insert and
// update both access policy tables; the account that only reads repos (the
// MCP server's) reads the policies its repository authorization needs and
// nothing of the audited refusals; nobody may delete, and an account without
// rights on repos gets nothing. Running it again changes nothing.
func TestPGRuntimeRights0198GiveThePoliciesToReadersAndTheRefusalsToWriters(t *testing.T) {
	fixture, storage := migrationVerificationStorePG(t)
	if _, err := storage.ApplyPublicMigrations(fixture.ctx, migrationVerificationBundlePG); err != nil {
		t.Fatal(err)
	}
	writer := runtimeRightsAccount(t, fixture, "cxt_rights_writer_")
	reader := runtimeRightsAccount(t, fixture, "cxt_rights_reader_")
	other := runtimeRightsAccount(t, fixture, "cxt_rights_other_")
	for _, statement := range []string{
		"GRANT SELECT, INSERT, UPDATE ON public.repos TO " + pgx.Identifier{writer}.Sanitize(),
		"GRANT SELECT ON public.repos TO " + pgx.Identifier{reader}.Sanitize(),
	} {
		if _, err := fixture.observer.Exec(fixture.ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	script, err := os.ReadFile(runtimeRights0198)
	if err != nil {
		t.Fatal(err)
	}
	for run := 1; run <= 2; run++ {
		if _, err := fixture.observer.Exec(fixture.ctx, string(script)); err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
		for _, table := range []string{"enterprise_access_policies", "enterprise_access_denials"} {
			for _, right := range []string{"SELECT", "INSERT", "UPDATE", "DELETE", "TRUNCATE", "REFERENCES", "TRIGGER"} {
				written := right == "SELECT" || right == "INSERT" || right == "UPDATE"
				if got := runtimeRight(t, fixture, writer, table, right); got != written {
					t.Fatalf("run %d: the writer may %s on %s: %v", run, right, table, got)
				}
				if got, want := runtimeRight(t, fixture, reader, table, right), table == "enterprise_access_policies" && right == "SELECT"; got != want {
					t.Fatalf("run %d: the reader may %s on %s: %v", run, right, table, got)
				}
				if runtimeRight(t, fixture, other, table, right) {
					t.Fatalf("run %d: an account without rights on repos may %s on %s", run, right, table)
				}
			}
		}
	}
}

// The script of 0199 lets an account that reads repos (the MCP server's)
// read the IP allowlists but not the refusal records, and an account that
// writes repos read and write both and delete old refusal records. Before
// the script, each server's start-up check names what its account lacks;
// after it, nothing. Running it again changes nothing.
func TestPGRuntimeRights0199ReadersApplyTheListsAndWritersRecord(t *testing.T) {
	fixture, storage := migrationVerificationStorePG(t)
	if _, err := storage.ApplyPublicMigrations(fixture.ctx, migrationVerificationBundlePG); err != nil {
		t.Fatal(err)
	}
	writer := runtimeRightsAccount(t, fixture, "cxt_rights_writer_")
	reader := runtimeRightsAccount(t, fixture, "cxt_rights_reader_")
	other := runtimeRightsAccount(t, fixture, "cxt_rights_other_")
	for _, statement := range []string{
		"GRANT SELECT, INSERT, UPDATE ON public.repos TO " + pgx.Identifier{writer}.Sanitize(),
		"GRANT SELECT ON public.repos TO " + pgx.Identifier{reader}.Sanitize(),
	} {
		if _, err := fixture.observer.Exec(fixture.ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	account := func(role string) *PostgresStore {
		config := fixture.config.Copy()
		config.ConnConfig.RuntimeParams["search_path"] = "public"
		config.ConnConfig.RuntimeParams["role"] = role
		pool, err := pgxpool.NewWithConfig(fixture.ctx, config)
		if err != nil {
			t.Fatal(err)
		}
		st := &PostgresStore{pool: pool}
		t.Cleanup(st.Close)
		return st
	}
	writerStore, readerStore := account(writer), account(reader)
	if missing, err := writerStore.EnterpriseIPPolicyRightsMissing(fixture.ctx, true); err != nil || len(missing) != 7 {
		t.Fatalf("the writer before the script: %q %v", missing, err)
	}
	if missing, err := readerStore.EnterpriseIPPolicyRightsMissing(fixture.ctx, false); err != nil || len(missing) != 1 || missing[0] != "SELECT on enterprise_ip_policies" {
		t.Fatalf("the reader before the script: %q %v", missing, err)
	}
	script, err := os.ReadFile(runtimeRights0199)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string][]string{
		writer: {"enterprise_ip_policies": {"SELECT", "INSERT", "UPDATE"}, "enterprise_ip_denials": {"SELECT", "INSERT", "UPDATE", "DELETE"}},
		reader: {"enterprise_ip_policies": {"SELECT"}},
		other:  {},
	}
	for run := 1; run <= 2; run++ {
		if _, err := fixture.observer.Exec(fixture.ctx, string(script)); err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
		for role, tables := range want {
			for _, table := range []string{"enterprise_ip_policies", "enterprise_ip_denials"} {
				for _, right := range []string{"SELECT", "INSERT", "UPDATE", "DELETE", "TRUNCATE", "REFERENCES", "TRIGGER"} {
					if got := runtimeRight(t, fixture, role, table, right); got != slices.Contains(tables[table], right) {
						t.Fatalf("run %d: %s may %s on %s: %v", run, role, right, table, got)
					}
				}
			}
		}
	}
	if missing, err := writerStore.EnterpriseIPPolicyRightsMissing(fixture.ctx, true); err != nil || len(missing) != 0 {
		t.Fatalf("the writer after the script: %q %v", missing, err)
	}
	if missing, err := readerStore.EnterpriseIPPolicyRightsMissing(fixture.ctx, false); err != nil || len(missing) != 0 {
		t.Fatalf("the reader after the script: %q %v", missing, err)
	}
	if missing, err := storage.EnterpriseIPPolicyRightsMissing(fixture.ctx, true); err != nil || len(missing) != 0 {
		t.Fatalf("the owner: %q %v", missing, err)
	}
}
