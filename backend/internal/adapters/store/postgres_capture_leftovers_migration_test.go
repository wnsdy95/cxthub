//go:build postgres

package store

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// The tables 0171 drops. Nothing that stays names them.
var captureLeftoverTables = []string{
	"context_history", "doc_legacy_byte_stage_checkpoint_objects_v1", "doc_legacy_checkpoint_edges_v1",
	"doc_legacy_checkpoint_staging_v1", "doc_legacy_checkpoint_structures_v1", "git_commit_deltas", "git_commit_trees",
	"git_context_heads", "git_contribution_admissions", "git_contribution_proofs", "git_contributions",
	"git_head_receipts", "git_ref_observations", "git_tree_nodes", "graph_projection_work", "memory_read_object_wakes",
	"memory_read_wakes", "pending_contexts", "pending_projection_work", "pr_contributions", "pr_history_checkpoints",
	"pr_participations", "reflog", "refs", "repository_catalog_changes", "repository_graph_source_changes",
	"repository_graph_source_state", "repository_memory_source_state", "repository_view_source_changes",
	"repository_view_source_state", "session_archives", "settings_objects", "snapshots", "unsync_contexts",
}

// The tables that stay whose rows 0171 changes on purpose. Each is checked on
// its own.
var captureLeftoverChanged = []string{
	"doc_legacy_byte_stages_v1", "doc_legacy_byte_usage_v1", "schema_migrations",
	"storage_accounts", "storage_usage_ledger", "storage_usage_objects",
}

// What the migrations after 0171 add and drop. The operator path applies the
// whole release bundle, so they run with 0171: the tables they create or drop,
// and the columns they add to tables that stay, are left out of the image and
// checked on their own.
var (
	captureLeftoverLaterTables  = []string{"anchored_session_usage", "billing_subscriptions", "billing_events", "billing_state", "repository_transfers", "storage_repository_accounts", "storage_repository_objects", "storage_repository_ledger", "enterprise_join_requests", "billing_coverage_refunds", "anchored_session_replaced_reports", "setting_change_requests", "setting_change_emails", "collector_names", "upload_tokens", "billing_contracts", "billing_contract_invoices", "billing_contract_events", "enterprise_audit_sinks", "enterprise_audit_outbox", "storage_kept_blobs", "blob_remote_bodies", "blob_remote_deletions", "enterprise_access_policies", "enterprise_access_denials", "enterprise_ip_policies", "enterprise_ip_denials", "enterprise_scim_tokens", "enterprise_scim_users", "enterprise_retention_policies", "repository_legal_holds", "blob_rewrites", "identity_groups", "identity_group_members", "identity_group_mappings", "identity_group_grants", "identity_group_changes", "identity_group_ended", "identity_group_pending", "deletions", "deletion_subjects", "deletion_records", "deletion_emails", "email_outcomes", "notice_emails", "search_packs", "search_pack_groups", "search_repositories", "billing_pauses", "identity_group_leavers", "identity_group_sources", "billing_trial_answers", "marketing_consents", "rest_shares"}
	captureLeftoverLaterColumns = map[string][]string{"users": {"show_token_activity", "show_computer_name", "computer_key", "computer_numbers"}, "repositories": {"replaced_report_retention_days", "deleted_at", "deleted_by", "purged_at", "storage_waived"}, "repos": {"push_origin_wait_days"}, "repo_blobs": {"change_xid"},
		"namespaces": {"deleted_at"}, "organizations": {"deleted_at"}, "enterprises": {"deleted_at"},
		"reported_collectors": {"short_lived", "cloud_provider", "cloud_session", "cloud_transcript", "stopped_at", "stopped_by"}}
	// The tables a later migration drops: 0194 drops the v2 read index.
	captureLeftoverLaterDropped = []string{"doc_read_events_v2", "doc_read_indexes_v2"}
)

// The rows of every table that stays and that 0171 must not change.
func captureLeftoverImage(test *testing.T, ctx context.Context, storage *PostgresStore) map[string]string {
	test.Helper()
	rows, err := storage.pool.Query(ctx, `SELECT relname FROM pg_class
 WHERE relnamespace='public'::regnamespace AND relkind='r' ORDER BY relname`)
	if err != nil {
		test.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		test.Fatal(err)
	}
	image := map[string]string{}
	for _, table := range tables {
		if slices.Contains(captureLeftoverTables, table) || slices.Contains(captureLeftoverChanged, table) || slices.Contains(captureLeftoverLaterTables, table) || slices.Contains(captureLeftoverLaterDropped, table) {
			continue
		}
		row := "to_jsonb(stored)"
		for _, column := range captureLeftoverLaterColumns[table] {
			row += " - '" + column + "'"
		}
		var body string
		if err := storage.pool.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(`+row+` ORDER BY (`+row+`)::text),'[]'::jsonb)::text FROM `+
			pgx.Identifier{"public", table}.Sanitize()+` stored`).Scan(&body); err != nil {
			test.Fatal(table, err)
		}
		image[table] = body
	}
	return image
}

func captureLeftoverText(test *testing.T, ctx context.Context, storage *PostgresStore, query string, arguments ...any) string {
	test.Helper()
	var text string
	if err := storage.pool.QueryRow(ctx, query, arguments...).Scan(&text); err != nil {
		test.Fatalf("%s: %v", query, err)
	}
	return text
}

func TestPGDropCaptureLeftoversKeepsWhatStays(test *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	storage, err := NewPostgresStore(ctx, rootProjectionIsolatedDSN(test, ctx))
	if err != nil {
		test.Fatal(err)
	}
	test.Cleanup(storage.Close)
	const bundle = "../../../../schemas/db/migrations"
	earlier := test.TempDir()
	entries, err := os.ReadDir(bundle)
	if err != nil {
		test.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".sql" || entry.Name() > "0170_collector_reports.sql" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(bundle, entry.Name()))
		if err != nil {
			test.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(earlier, entry.Name()), raw, 0600); err != nil {
			test.Fatal(err)
		}
	}
	if n, err := storage.ApplyMigrations(ctx, earlier); err != nil || n != 170 {
		test.Fatal("migrate a fresh database to 0170", n, err)
	}

	// What stays: a repository with a document, its settings and secrets.
	repo, namespace := rootPGRepo(test, ctx, storage)
	document := []byte(`{"document":"held by a capture and by its repository"}`)
	documentHash := string(domain.HashContent(document))
	exec := func(statement string, arguments ...any) {
		test.Helper()
		if _, err := storage.pool.Exec(ctx, statement, arguments...); err != nil {
			test.Fatalf("%s: %v", statement, err)
		}
	}
	exec(`INSERT INTO blobs(hash,bytes) VALUES($1,$2)`, documentHash, document)
	exec(`INSERT INTO repo_blobs(repo_id,kind,hash) VALUES($1,'doc',$2)`, repo, documentHash)
	if err := storage.PutSettingsBundle(ctx, repo, domain.SettingsBundle{Kind: "claude", Files: []domain.SettingsFile{{Path: "settings.json", ContentB64: "e30="}},
		UpdatedAt: time.Now().UTC().Truncate(time.Second)}); err != nil {
		test.Fatal(err)
	}
	// The repository transaction PutSecretsEnvelope runs in reads a column
	// 0196 adds, so at 0170 the envelope is written as it would be stored.
	exec(`INSERT INTO repo_secrets (repo_id, data) VALUES ($1,$2)`, repo, `{"version":1}`)

	// What goes: a capture of that document with its ref, history, archive and
	// settings object, and a legacy normalization checkpoint of the document.
	settingsHash := string(domain.HashContent([]byte("settings object of a capture")))
	exec(`INSERT INTO settings_objects(repo_id,hash,data) VALUES($1,$2,'{"settings":"of a capture"}')`, repo, settingsHash)
	exec(`INSERT INTO snapshots(id,repo_id,branch,doc_hash,provider,fidelity) VALUES($2,$1,'main',$2,'claude','full')`, repo, documentHash)
	exec(`INSERT INTO refs(repo_id,kind,name,target) VALUES($1,'branch','main',$2)`, repo, documentHash)
	exec(`INSERT INTO reflog(repo_id,kind,name,new) VALUES($1,'branch','main',$2)`, repo, documentHash)
	exec(`INSERT INTO context_history(repo_id,id,event) VALUES($1,$2,'{"kind":"birth"}')`, repo, strings.Repeat("a", 32))
	exec(`INSERT INTO session_archives(repo_id,key,snapshot_id,provider,session_id,archived_at,archived_by) VALUES($1,$2,$2,'claude','old',now(),'someone')`, repo, documentHash)
	exec(`INSERT INTO pending_contexts(repo_id,session_id,data) VALUES($1,'pending','{}')`, repo)
	// The root is an index structure of the staged object, so that the root
	// also has a structure row and an edge.
	staged := []byte(`{"checkpoint":"staged"}`)
	root := []byte(`{"e":[{"h":"` + string(domain.HashContent(staged)) + `","n":` + strconv.Itoa(len(staged)) + `}],"v":"1"}`)
	checkpoint, err := storage.pool.Begin(ctx)
	if err != nil {
		test.Fatal(err)
	}
	defer rollbackPG(checkpoint)
	for _, statement := range []struct {
		sql       string
		arguments []any
	}{
		{`SET LOCAL cxt.legacy_byte_stage_protocol='1'`, nil},
		{`SET LOCAL cxt.legacy_byte_checkpoint_protocol='1'`, nil},
		{`INSERT INTO doc_legacy_byte_stages_v1(doc_hash,source_id,source_version,next_block,complete)
 SELECT source.hash,incarnation.incarnation,source.doc_range_source_version,0,false
 FROM blobs source JOIN blob_source_incarnations incarnation ON incarnation.hash=source.hash WHERE source.hash=$1`, []any{documentHash}},
		{`INSERT INTO doc_legacy_byte_stage_checkpoint_objects_v1(doc_hash,stage_id,hash,bytes)
 SELECT stage.doc_hash,stage.stage_id,'sha256:'||encode(sha256(object.bytes),'hex'),object.bytes
 FROM doc_legacy_byte_stages_v1 stage CROSS JOIN unnest(ARRAY[$2::bytea,$3::bytea]) object(bytes) WHERE stage.doc_hash=$1`, []any{documentHash, root, staged}},
		{`INSERT INTO doc_legacy_checkpoint_structures_v1(doc_hash,stage_id,hash,kind)
 SELECT doc_hash,stage_id,'sha256:'||encode(sha256($2::bytea),'hex'),1 FROM doc_legacy_byte_stages_v1 WHERE doc_hash=$1`, []any{documentHash, root}},
		{`UPDATE doc_legacy_byte_stages_v1 SET checkpoint_sequence=1,checkpoint_hash='sha256:'||encode(sha256($2::bytea),'hex'),checkpoint_bytes=octet_length($2::bytea)
 WHERE doc_hash=$1`, []any{documentHash, root}},
		{`INSERT INTO doc_legacy_checkpoint_staging_v1(doc_hash,stage_id,hash,last_sequence)
 SELECT doc_hash,stage_id,'sha256:'||encode(sha256($2::bytea),'hex'),1 FROM doc_legacy_byte_stages_v1 WHERE doc_hash=$1`, []any{documentHash, staged}},
	} {
		if _, err := checkpoint.Exec(ctx, statement.sql, statement.arguments...); err != nil {
			test.Fatalf("%s: %v", statement.sql, err)
		}
	}
	if err := checkpoint.Commit(ctx); err != nil {
		test.Fatal(err)
	}
	if counted := captureLeftoverText(test, ctx, storage, `SELECT checkpoint_objects||' '||checkpoint_bytes||' '||(SELECT count(*) FROM doc_legacy_checkpoint_edges_v1)
 FROM doc_legacy_byte_usage_v1 WHERE doc_hash=$1`, documentHash); counted != "2 "+strconv.Itoa(len(root)+len(staged))+" 1" {
		test.Fatal("the checkpoint objects were not counted before the migration", counted)
	}
	settingsBytes := captureLeftoverText(test, ctx, storage, `SELECT bytes::text FROM storage_usage_objects WHERE namespace_id=$1 AND object_key='settings:'||$2`, namespace, settingsHash)
	usedBefore := captureLeftoverText(test, ctx, storage, `SELECT current_bytes::text FROM storage_accounts WHERE namespace_id=$1`, namespace)
	stageBefore := captureLeftoverText(test, ctx, storage, `SELECT (to_jsonb(stage)-'checkpoint_hash'-'checkpoint_bytes')::text FROM doc_legacy_byte_stages_v1 stage WHERE doc_hash=$1`, documentHash)
	usageBefore := captureLeftoverText(test, ctx, storage, `SELECT (to_jsonb(usage)-'checkpoint_objects'-'checkpoint_bytes')::text FROM doc_legacy_byte_usage_v1 usage WHERE doc_hash=$1`, documentHash)
	epochBefore := captureLeftoverText(test, ctx, storage, `SELECT epoch::text FROM repository_catalog_state WHERE repo_id=$1`, repo)
	ledgerBefore := captureLeftoverText(test, ctx, storage, `SELECT COALESCE(max(seq),0)::text FROM storage_usage_ledger WHERE namespace_id=$1`, namespace)
	before := captureLeftoverImage(test, ctx, storage)

	users := captureLeftoverText(test, ctx, storage, `SELECT count(*)::text FROM users`)
	if n, err := storage.ApplyPublicMigrations(ctx, bundle); err != nil || n != 46 {
		test.Fatal("apply 0171 to 0217 with the operator path", n, err)
	}
	// 0184 adds a column no repository has a value in: no retention period.
	if set := captureLeftoverText(test, ctx, storage, `SELECT count(*)::text FROM repositories WHERE replaced_report_retention_days IS NOT NULL`); set != "0" {
		test.Fatal("0184 gave repositories a retention period", set)
	}
	// 0172 adds an empty table, and a column every user has at its default.
	if added := captureLeftoverText(test, ctx, storage, `SELECT (SELECT count(*) FROM anchored_session_usage)||' '||(SELECT count(*) FROM users WHERE show_token_activity)`); added != "0 "+users {
		test.Fatal("what 0172 added", added, users)
	}
	// 0173 adds three empty tables and changes no storage account; 0174
	// changes only constraints; 0175 adds a function; 0176 adds an empty
	// table.
	if added := captureLeftoverText(test, ctx, storage, `SELECT (SELECT count(*) FROM billing_subscriptions)||' '||(SELECT count(*) FROM billing_events)||' '||(SELECT count(*) FROM billing_state)`); added != "0 0 0" {
		test.Fatal("what 0173 and 0174 added", added)
	}
	if added := captureLeftoverText(test, ctx, storage, `SELECT count(*)::text FROM repository_transfers`); added != "0" {
		test.Fatal("what 0176 added", added)
	}
	// 0187 adds two empty tables.
	if added := captureLeftoverText(test, ctx, storage, `SELECT (SELECT count(*) FROM setting_change_requests)||' '||(SELECT count(*) FROM setting_change_emails)`); added != "0 0" {
		test.Fatal("what 0187 added", added)
	}
	// 0189 adds an empty table, and gives every repository the default wait.
	if added := captureLeftoverText(test, ctx, storage, `SELECT (SELECT count(*) FROM collector_names)||' '||(SELECT count(*) FROM repos WHERE push_origin_wait_days <> 3)`); added != "0 0" {
		test.Fatal("what 0189 added", added)
	}
	// 0190 adds an empty table.
	if added := captureLeftoverText(test, ctx, storage, `SELECT count(*)::text FROM upload_tokens`); added != "0" {
		test.Fatal("what 0190 added", added)
	}
	// 0192 adds three empty tables.
	if added := captureLeftoverText(test, ctx, storage, `SELECT (SELECT count(*) FROM billing_contracts)||' '||(SELECT count(*) FROM billing_contract_invoices)||' '||(SELECT count(*) FROM billing_contract_events)`); added != "0 0 0" {
		test.Fatal("what 0192 added", added)
	}
	// 0193 adds two empty tables.
	if added := captureLeftoverText(test, ctx, storage, `SELECT (SELECT count(*) FROM enterprise_audit_sinks)||' '||(SELECT count(*) FROM enterprise_audit_outbox)`); added != "0 0" {
		test.Fatal("what 0193 added", added)
	}
	// 0195 adds an empty table and settles no kept report.
	if added := captureLeftoverText(test, ctx, storage, `SELECT (SELECT count(*) FROM storage_kept_blobs)||' '||(SELECT count(*) FROM anchored_session_replaced_reports WHERE storage_settled)`); added != "0 0" {
		test.Fatal("0195 lists blobs or settles kept reports", added)
	}
	// 0196 adds tombstone columns no row has a value in: nothing is deleted.
	if deleted := captureLeftoverText(test, ctx, storage, `SELECT (SELECT count(*) FROM repositories WHERE deleted_at IS NOT NULL OR deleted_by IS NOT NULL OR purged_at IS NOT NULL)
 ||' '||(SELECT count(*) FROM namespaces WHERE deleted_at IS NOT NULL)||' '||(SELECT count(*) FROM organizations WHERE deleted_at IS NOT NULL)
 ||' '||(SELECT count(*) FROM enterprises WHERE deleted_at IS NOT NULL)`); deleted != "0 0 0 0" {
		test.Fatal("0196 marked something deleted", deleted)
	}
	// 0197 adds two empty tables: no body is moved.
	if added := captureLeftoverText(test, ctx, storage, `SELECT (SELECT count(*) FROM blob_remote_bodies)||' '||(SELECT count(*) FROM blob_remote_deletions)||' '||(SELECT count(*) FROM blobs WHERE octet_length(bytes)=0)`); added != "0 0 0" {
		test.Fatal("0197 moved a body", added)
	}
	// 0198 adds two empty tables: no Enterprise enforces Require SSO.
	if policies := captureLeftoverText(test, ctx, storage, `SELECT (SELECT count(*) FROM enterprise_access_policies)||' '||(SELECT count(*) FROM enterprise_access_denials)`); policies != "0 0" {
		test.Fatal("0198 saved a policy", policies)
	}
	// 0199 adds two empty tables: no enterprise has an IP allowlist.
	if added := captureLeftoverText(test, ctx, storage, `SELECT (SELECT count(*) FROM enterprise_ip_policies)||' '||(SELECT count(*) FROM enterprise_ip_denials)`); added != "0 0" {
		test.Fatal("0199 added an IP allowlist", added)
	}
	// 0200 adds two empty tables.
	if added := captureLeftoverText(test, ctx, storage, `SELECT (SELECT count(*) FROM enterprise_scim_tokens)||' '||(SELECT count(*) FROM enterprise_scim_users)`); added != "0 0" {
		test.Fatal("what 0200 added", added)
	}
	// 0201 adds two empty tables: no retention period and no legal hold.
	if added := captureLeftoverText(test, ctx, storage, `SELECT (SELECT count(*) FROM enterprise_retention_policies)||' '||(SELECT count(*) FROM repository_legal_holds)`); added != "0 0" {
		test.Fatal("0201 set a retention period or a hold", added)
	}
	// 0206 adds two empty tables: no enterprise has a group.
	if added := captureLeftoverText(test, ctx, storage, `SELECT (SELECT count(*) FROM identity_groups)||' '||(SELECT count(*) FROM identity_group_members)`); added != "0 0" {
		test.Fatal("what 0206 added", added)
	}
	// 0207 adds five empty tables: no group gives access to anything.
	if added := captureLeftoverText(test, ctx, storage, `SELECT (SELECT count(*) FROM identity_group_mappings)||' '||(SELECT count(*) FROM identity_group_grants)||' '||(SELECT count(*) FROM identity_group_changes)
 ||' '||(SELECT count(*) FROM identity_group_ended)||' '||(SELECT count(*) FROM identity_group_pending)`); added != "0 0 0 0 0" {
		test.Fatal("what 0207 added", added)
	}
	// 0208 adds four empty tables and a column every repository has at its
	// default: nothing was deleted.
	if added := captureLeftoverText(test, ctx, storage, `SELECT (SELECT count(*) FROM deletions)||' '||(SELECT count(*) FROM deletion_subjects)||' '||(SELECT count(*) FROM deletion_records)
 ||' '||(SELECT count(*) FROM deletion_emails)||' '||(SELECT count(*) FROM repositories WHERE storage_waived)`); added != "0 0 0 0 0" {
		test.Fatal("what 0208 added", added)
	}
	// 0209 adds two empty tables: no e-mail has an outcome.
	if added := captureLeftoverText(test, ctx, storage, `SELECT (SELECT count(*) FROM email_outcomes)||' '||(SELECT count(*) FROM notice_emails)`); added != "0 0" {
		test.Fatal("what 0209 added", added)
	}
	// 0211 adds an empty table: no deletion paused a plan.
	if added := captureLeftoverText(test, ctx, storage, `SELECT count(*)::text FROM billing_pauses`); added != "0" {
		test.Fatal("what 0211 added", added)
	}
	// 0212 adds an empty table: nobody left an organization of GitHub teams.
	if added := captureLeftoverText(test, ctx, storage, `SELECT count(*)::text FROM identity_group_leavers`); added != "0" {
		test.Fatal("what 0212 added", added)
	}
	// 0213 adds an empty table: no GitHub team is mapped.
	if added := captureLeftoverText(test, ctx, storage, `SELECT count(*)::text FROM identity_group_sources`); added != "0" {
		test.Fatal("what 0213 added", added)
	}
	// 0216 adds two empty tables: nobody started a trial or was asked about mail.
	if added := captureLeftoverText(test, ctx, storage, `SELECT ((SELECT count(*) FROM billing_trial_answers) + (SELECT count(*) FROM marketing_consents))::text`); added != "0" {
		test.Fatal("what 0216 added", added)
	}
	// 0217 adds an empty table: nobody shows what is not pushed.
	if added := captureLeftoverText(test, ctx, storage, `SELECT count(*)::text FROM rest_shares`); added != "0" {
		test.Fatal("what 0217 added", added)
	}
	// 0177 gives a repository without a space its user's personal space;
	// every repository of the fixture has one already.
	if spaceless := captureLeftoverText(test, ctx, storage, `SELECT count(*)::text FROM repositories WHERE NULLIF(owner_namespace_id,'') IS NULL`); spaceless != "0" {
		test.Fatal("what 0177 left", spaceless)
	}
	// 0179 gives every repository a storage account and puts no policy on
	// any; it measures nothing: every space and repository waits for the
	// storage worker.
	if added := captureLeftoverText(test, ctx, storage, `SELECT (SELECT count(*) FROM storage_repository_accounts)||' '||(SELECT count(*) FROM repositories)||' '||(SELECT count(*) FROM storage_repository_accounts WHERE plan IS NOT NULL OR NOT predates_limits OR measured OR current_bytes<>0)`); added != captureLeftoverText(test, ctx, storage, `SELECT count(*)||' '||count(*)||' 0' FROM repositories`) {
		test.Fatal("what 0179 added", added)
	}
	if measured := captureLeftoverText(test, ctx, storage, `SELECT (SELECT count(*) FROM storage_accounts WHERE measured)||' '||(SELECT count(*) FROM storage_accounts)||' '||(SELECT count(*) FROM namespaces)`); measured != captureLeftoverText(test, ctx, storage, `SELECT '0 '||count(*)||' '||count(*) FROM namespaces`) {
		test.Fatal("0179 measured spaces", measured)
	}
	// The storage worker then measures each, and each account holds what its
	// objects hold.
	for {
		kind, err := storage.MeasureNextStorage(ctx)
		if err != nil {
			test.Fatal("measure", err)
		}
		if kind == "" {
			break
		}
	}
	if wrong := captureLeftoverText(test, ctx, storage, `SELECT (SELECT count(*) FROM storage_accounts a WHERE NOT measured OR current_bytes<>(SELECT coalesce(sum(bytes),0) FROM storage_source_objects s WHERE s.namespace_id=a.namespace_id))
		+(SELECT count(*) FROM storage_repository_accounts a WHERE NOT measured OR current_bytes<>(SELECT coalesce(sum(bytes),0) FROM storage_repository_source_objects s WHERE s.repository_id=a.repository_id))`); wrong != "0" {
		test.Fatal("accounts the first measurement left wrong", wrong)
	}
	// 0183 replaces a function and finds no subscription at the earlier
	// prices.
	// 0184 adds an empty table.
	if added := captureLeftoverText(test, ctx, storage, `SELECT count(*)::text FROM anchored_session_replaced_reports`); added != "0" {
		test.Fatal("what 0184 added", added)
	}
	if err := storage.VerifyMigrations(ctx, bundle); err != nil {
		test.Fatal("the migrated database must pass startup verification", err)
	}

	for _, table := range captureLeftoverTables {
		if gone := captureLeftoverText(test, ctx, storage, `SELECT (to_regclass('public.'||$1) IS NULL)::text`, table); gone != "true" {
			test.Errorf("table %s is still there", table)
		}
	}
	for _, object := range []string{"repository_view_source_images", "repository_graph_source_images", "graph_serving_fence",
		"memory_read_object_wake_fence_seq", "memory_read_wake_seq", "memory_read_work_fence_seq"} {
		if gone := captureLeftoverText(test, ctx, storage, `SELECT (to_regclass('public.'||$1) IS NULL)::text`, object); gone != "true" {
			test.Errorf("%s is still there", object)
		}
	}
	if left := captureLeftoverText(test, ctx, storage, `SELECT COALESCE(string_agg(proname,' ' ORDER BY proname),'')
 FROM pg_proc function WHERE pronamespace='public'::regnamespace
 AND NOT EXISTS(SELECT 1 FROM pg_depend WHERE classid='pg_proc'::regclass AND objid=function.oid AND deptype='e')
 AND NOT EXISTS(SELECT 1 FROM pg_trigger WHERE tgfoid=function.oid)
 AND proname NOT IN ('cxt_archive_deletion','cxt_archive_rows','cxt_archived_secrets','cxt_deletion_family','cxt_deletion_above','cxt_deletion_heir','cxt_forget_archived_repositories','cxt_forget_archived_access','cxt_forget_archived_account','cxt_deletion_parents','cxt_deletion_repositories','cxt_deletion_roles','cxt_drop_final_audit_sinks','cxt_erase_final_audit','cxt_blank_final_names','cxt_finalize_deletion','cxt_finish_deletion','cxt_next_final_repository','cxt_read_deletion','cxt_release_deletion_holds','cxt_reseal_archived','cxt_restore_deletion','cxt_restore_rows','cxt_waiting_deletions','cxt_waive_deletion_storage',
  'cxt_billing_put_policy','cxt_billing_put_repository_policy','cxt_purge_deleted_repo','cxt_purge_deleted_repo_rows','cxt_release_deleted_enterprise','cxt_release_deleted_organization','cxt_release_deleted_repository','cxt_release_repository_path','cxt_reset_catalog','cxt_storage_apply','cxt_storage_move','cxt_storage_reconcile','cxt_storage_recount','cxt_storage_refresh_key','cxt_storage_repository_apply','cxt_storage_repository_reconcile','cxt_storage_repository_refresh_key','cxt_storage_settle_repository_measure','cxt_storage_settle_space_measure','prune_doc_read_block_hashes_v3')`); left != "" {
		test.Fatal("functions that nothing calls are left", left)
	}
	after := captureLeftoverImage(test, ctx, storage)
	for table, rows := range before {
		if after[table] != rows {
			test.Errorf("the rows of %s changed:\n%s\n%s", table, rows, after[table])
		}
	}
	if len(after) != len(before) {
		test.Fatal("the tables that stay changed", len(before), len(after))
	}

	// Storage accounting released the settings object through its own trigger.
	if left := captureLeftoverText(test, ctx, storage, `SELECT count(*)::text FROM storage_usage_objects WHERE object_key LIKE 'settings:%'`); left != "0" {
		test.Fatal("settings objects are still counted", left)
	}
	if released := captureLeftoverText(test, ctx, storage, `SELECT string_agg(reason||' '||object_key||' '||(-delta_bytes)::text,',' ORDER BY seq)
 FROM storage_usage_ledger WHERE namespace_id=$1 AND seq>$2::bigint`, namespace, ledgerBefore); released != "payload.delete settings:"+settingsHash+" "+settingsBytes {
		test.Fatal("the release of the settings object was not recorded", released, settingsBytes)
	}
	if used := captureLeftoverText(test, ctx, storage, `SELECT (current_bytes+$2::bigint)::text FROM storage_accounts WHERE namespace_id=$1`, namespace, settingsBytes); used != usedBefore {
		test.Fatal("the namespace still counts the settings object", used, usedBefore)
	}
	if balanced := captureLeftoverText(test, ctx, storage, `SELECT (current_bytes=(SELECT COALESCE(sum(bytes),0) FROM storage_usage_objects WHERE namespace_id=$1))::text
 FROM storage_accounts WHERE namespace_id=$1`, namespace); balanced != "true" {
		test.Fatal("the namespace's usage does not add up after the migration")
	}

	// The legacy stage lost only its checkpoint root, and its usage only the
	// checkpoint objects.
	if stage := captureLeftoverText(test, ctx, storage, `SELECT (checkpoint_hash IS NULL AND checkpoint_bytes=0)::text||' '||(to_jsonb(stage)-'checkpoint_hash'-'checkpoint_bytes')::text
 FROM doc_legacy_byte_stages_v1 stage WHERE doc_hash=$1`, documentHash); stage != "true "+stageBefore {
		test.Fatal("the legacy stage changed beyond its checkpoint root", stage, stageBefore)
	}
	if usage := captureLeftoverText(test, ctx, storage, `SELECT (checkpoint_objects=0 AND checkpoint_bytes=0)::text||' '||(to_jsonb(usage)-'checkpoint_objects'-'checkpoint_bytes')::text
 FROM doc_legacy_byte_usage_v1 usage WHERE doc_hash=$1`, documentHash); usage != "true "+usageBefore {
		test.Fatal("the legacy usage changed beyond its checkpoint objects", usage, usageBefore)
	}

	// The triggers that stay still do their work.
	added, addedNamespace := rootPGRepo(test, ctx, storage)
	if state := captureLeftoverText(test, ctx, storage, `SELECT count(*)::text FROM repository_catalog_state WHERE repo_id=$1`, added); state != "1" {
		test.Fatal("a new repository has no catalog state", state)
	}
	fresh := []byte(`{"document":"stored after the migration"}`)
	freshHash := string(domain.HashContent(fresh))
	exec(`INSERT INTO blobs(hash,bytes) VALUES($1,$2)`, freshHash, fresh)
	exec(`INSERT INTO repo_blobs(repo_id,kind,hash) VALUES($1,'doc',$2)`, added, freshHash)
	if incarnation := captureLeftoverText(test, ctx, storage, `SELECT count(*)::text FROM blob_source_incarnations WHERE hash=$1`, freshHash); incarnation != "1" {
		test.Fatal("a new blob has no source incarnation", incarnation)
	}
	if counted := captureLeftoverText(test, ctx, storage, `SELECT bytes::text FROM storage_usage_objects WHERE namespace_id=$1 AND object_key='blob:'||$2`, addedNamespace, freshHash); counted != strconv.Itoa(len(fresh)) {
		test.Fatal("a new document is not counted", counted)
	}
	// From 0195 storage_kept_blobs refers to repo_blobs, so only TRUNCATE
	// ... CASCADE reaches the storage trigger that refuses it.
	if _, err := storage.pool.Exec(ctx, `TRUNCATE repo_blobs CASCADE`); err == nil || !strings.Contains(err.Error(), "TRUNCATE is unsupported") {
		test.Fatal("TRUNCATE of repo_blobs was not refused", err)
	}
	exec(`SELECT cxt_storage_reconcile($1)`, namespace)
	if used := captureLeftoverText(test, ctx, storage, `SELECT (current_bytes+$2::bigint)::text FROM storage_accounts WHERE namespace_id=$1`, namespace, settingsBytes); used != usedBefore {
		test.Fatal("a reconcile changed the usage the migration left", used, usedBefore)
	}
	exec(`SELECT cxt_reset_catalog($1)`, repo)
	if state := captureLeftoverText(test, ctx, storage, `SELECT (epoch::text<>$2 AND head_seq=0 AND floor_seq=0 AND writer_xid IS NULL)::text FROM repository_catalog_state WHERE repo_id=$1`, repo, epochBefore); state != "true" {
		test.Fatal("the reset did not rotate the epoch", state)
	}
	// The document a capture held can be deleted now.
	if err := storage.DeleteDoc(ctx, repo, domain.ContentHash(documentHash)); err != nil {
		test.Fatal("delete the document the capture held", err)
	}
	if left := captureLeftoverText(test, ctx, storage, `SELECT (SELECT count(*) FROM blobs WHERE hash=$1)+(SELECT count(*) FROM doc_legacy_byte_stages_v1 WHERE doc_hash=$1)||''`, documentHash); left != "0" {
		test.Fatal("the document or its stage is still stored", left)
	}
}
