package store

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const (
	runtimeRights0062 = "../../../../schemas/db/runtime_rights/0062.sql"
	runtimeRights0161 = "../../../../schemas/db/runtime_rights/0161_0170.sql"
	runtimeRights0172 = "../../../../schemas/db/runtime_rights/0172.sql"
	runtimeRights0173 = "../../../../schemas/db/runtime_rights/0173.sql"
	runtimeRights0175 = "../../../../schemas/db/runtime_rights/0175.sql"
	runtimeRights0176 = "../../../../schemas/db/runtime_rights/0176.sql"
	runtimeRights0179 = "../../../../schemas/db/runtime_rights/0179.sql"
	runtimeRights0180 = "../../../../schemas/db/runtime_rights/0180.sql"
	runtimeRights0181 = "../../../../schemas/db/runtime_rights/0181.sql"
	runtimeRights0182 = "../../../../schemas/db/runtime_rights/0182.sql"
	runtimeRights0184 = "../../../../schemas/db/runtime_rights/0184.sql"
	runtimeRights0187 = "../../../../schemas/db/runtime_rights/0187.sql"
	runtimeRights0189 = "../../../../schemas/db/runtime_rights/0189.sql"
	runtimeRights0190 = "../../../../schemas/db/runtime_rights/0190.sql"
	runtimeRights0192 = "../../../../schemas/db/runtime_rights/0192.sql"
	runtimeRights0193 = "../../../../schemas/db/runtime_rights/0193.sql"
	runtimeRights0195 = "../../../../schemas/db/runtime_rights/0195.sql"
	runtimeRights0196 = "../../../../schemas/db/runtime_rights/0196.sql"
	runtimeRights0197 = "../../../../schemas/db/runtime_rights/0197.sql"
	runtimeRights0198 = "../../../../schemas/db/runtime_rights/0198.sql"
	runtimeRights0199 = "../../../../schemas/db/runtime_rights/0199.sql"
	runtimeRights0200 = "../../../../schemas/db/runtime_rights/0200.sql"
	runtimeRights0201 = "../../../../schemas/db/runtime_rights/0201.sql"
	runtimeRights0202 = "../../../../schemas/db/runtime_rights/0202.sql"
	runtimeRights0206 = "../../../../schemas/db/runtime_rights/0206.sql"
	runtimeRights0207 = "../../../../schemas/db/runtime_rights/0207.sql"
	runtimeRights0208 = "../../../../schemas/db/runtime_rights/0208.sql"
	runtimeRights0209 = "../../../../schemas/db/runtime_rights/0209.sql"
	runtimeRights0210 = "../../../../schemas/db/runtime_rights/0210.sql"
	runtimeRights0211 = "../../../../schemas/db/runtime_rights/0211.sql"
	runtimeRights0212 = "../../../../schemas/db/runtime_rights/0212.sql"
	runtimeRights0213 = "../../../../schemas/db/runtime_rights/0213.sql"
	runtimeRights0214 = "../../../../schemas/db/runtime_rights/0214.sql"
	runtimeRights0216 = "../../../../schemas/db/runtime_rights/0216.sql"
	runtimeRights0217 = "../../../../schemas/db/runtime_rights/0217.sql"
)

var (
	runtimeRightsList       = regexp.MustCompile(`(?s)new_tables text\[\] := ARRAY\[(.*?)\];`)
	runtimeRightsDeletes    = regexp.MustCompile(`(?s)deleted_from text\[\] := ARRAY\[(.*?)\];`)
	runtimeRightsWriters    = regexp.MustCompile(`(?s)writers_only text\[\] := ARRAY\[(.*?)\];`)
	runtimeRightsLater      = regexp.MustCompile(`(?s)later_deletes text\[\] := ARRAY\[(.*?)\];`)
	runtimeRightsFuncs      = regexp.MustCompile(`(?s)functions text\[\] := ARRAY\[(.*?)\];`)
	runtimeRightsFunc       = regexp.MustCompile(`'([a-z_][a-z0-9_]*\([a-z, \[\]]*\))'`)
	migrationReturnsTrigger = regexp.MustCompile(`(?i)^\s*RETURNS\s+trigger\b`)
	migrationCreatesFunc    = regexp.MustCompile(`(?im)^\s*CREATE\s+(?:OR\s+REPLACE\s+)?FUNCTION\s+(?:public\.)?([a-z_][a-z0-9_]*)\(([^)]*)\)`)
	runtimeRightsName       = regexp.MustCompile(`'([a-z_][a-z0-9_]*)'`)
	migrationCreates        = regexp.MustCompile(`(?im)^\s*CREATE\s+(?:UNLOGGED\s+)?TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?(?:public\.)?([a-z_][a-z0-9_]*)`)
	migrationDropsTable     = regexp.MustCompile(`(?is)DROP\s+TABLE\s+(?:IF\s+EXISTS\s+)?([a-z0-9_.,\s]+?)\s*(?:;|CASCADE|RESTRICT)`)
)

// runtimeRightsTables reads the tables a rights script gives rights on.
func runtimeRightsTables(t *testing.T, path string) []string {
	t.Helper()
	return runtimeRightsNames(t, path, runtimeRightsList)
}

// runtimeRightsWritersOnly reads the tables an account that only reads repos
// gets nothing on; most scripts name none.
func runtimeRightsWritersOnly(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	list := runtimeRightsWriters.FindSubmatch(raw)
	if list == nil {
		return nil
	}
	var names []string
	for _, name := range runtimeRightsName.FindAllSubmatch(list[1], -1) {
		names = append(names, string(name[1]))
	}
	return names
}

// runtimeRightsDeleted reads the tables a rights script lets writers delete from.
func runtimeRightsDeleted(t *testing.T, path string) []string {
	t.Helper()
	return runtimeRightsNames(t, path, runtimeRightsDeletes)
}

// runtimeRightsLaterDeletes reads the tables of earlier migrations a script
// lets writers delete from; most scripts name none.
func runtimeRightsLaterDeletes(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	list := runtimeRightsLater.FindSubmatch(raw)
	if list == nil {
		return nil
	}
	var names []string
	for _, name := range runtimeRightsName.FindAllSubmatch(list[1], -1) {
		names = append(names, string(name[1]))
	}
	return names
}

func runtimeRightsNames(t *testing.T, path string, pattern *regexp.Regexp) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	list := pattern.FindSubmatch(raw)
	if list == nil {
		t.Fatalf("%s names no tables for %s", path, pattern)
	}
	var names []string
	for _, name := range runtimeRightsName.FindAllSubmatch(list[1], -1) {
		names = append(names, string(name[1]))
	}
	return names
}

// migrationTables lists the tables migrations first to last create and
// leave, in order.
func migrationTables(t *testing.T, first, last int) []string {
	t.Helper()
	created := map[string]bool{}
	for number := first; number <= last; number++ {
		paths, err := filepath.Glob(fmt.Sprintf("../../../../schemas/db/migrations/%04d_*.sql", number))
		if err != nil || len(paths) != 1 {
			t.Fatalf("migration %04d: %v %v", number, paths, err)
		}
		raw, err := os.ReadFile(paths[0])
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range migrationCreates.FindAllSubmatch(raw, -1) {
			created[string(name[1])] = true
		}
		for _, list := range migrationDropsTable.FindAllSubmatch(raw, -1) {
			for _, name := range regexp.MustCompile(`[a-z_][a-z0-9_]*`).FindAll(list[1], -1) {
				delete(created, string(name))
			}
		}
	}
	var tables []string
	for name := range created {
		tables = append(tables, name)
	}
	slices.Sort(tables)
	return tables
}

// The rights script of migrations 0161 to 0170 names every table those
// migrations create and leave, and no other, so that no table of the release
// is left without the rights the server's accounts need.
func TestRuntimeRightsNameEveryTableTheirMigrationsCreate(t *testing.T) {
	want := migrationTables(t, 161, 170)
	got := runtimeRightsTables(t, runtimeRights0161)
	slices.Sort(got)
	if len(want) != 17 || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migrations create\n%v", got, want)
	}
}

// The rights script of migration 0172 names the table 0172 creates, and no
// other. 0171 creates none.
func TestRuntimeRights0172NameTheTableTheMigrationCreates(t *testing.T) {
	if created := migrationTables(t, 171, 171); len(created) != 0 {
		t.Fatalf("0171 creates %v, which no rights script names", created)
	}
	want := migrationTables(t, 172, 172)
	got := runtimeRightsTables(t, runtimeRights0172)
	slices.Sort(got)
	if !slices.Equal(want, []string{"anchored_session_usage"}) || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
}

// The rights script lets writers delete from exactly the new tables the
// server's PostgreSQL store deletes rows from, so that no delete is refused
// and no table that is never deleted from can be emptied.
func TestRuntimeRightsDeleteWhereTheServerDeletes(t *testing.T) {
	checkRuntimeRightsDeletes(t, runtimeRights0161)
}

func TestRuntimeRights0172DeleteWhereTheServerDeletes(t *testing.T) {
	checkRuntimeRightsDeletes(t, runtimeRights0172)
}

// The rights script of migration 0173 names the tables 0173 creates, and no
// other.
func TestRuntimeRights0173NameTheTablesTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 173, 173)
	got := runtimeRightsTables(t, runtimeRights0173)
	slices.Sort(got)
	if !slices.Equal(want, []string{"billing_events", "billing_state", "billing_subscriptions"}) || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
}

func TestRuntimeRights0173DeleteWhereTheServerDeletes(t *testing.T) {
	checkRuntimeRightsDeletes(t, runtimeRights0173)
}

// The rights script of migration 0175 names the function 0175 creates, and no
// other; 0175 creates no table. The function runs with its owner's rights, so
// 0175 takes its execution away from PUBLIC: only the script gives it.
func TestRuntimeRights0175NameTheFunctionTheMigrationCreates(t *testing.T) {
	checkRuntimeRightsFunctions(t, 175, runtimeRights0175, []string{"cxt_billing_put_policy(text, text, bigint)"})
}

// The rights script of migration 0181 names the function 0181 creates, which
// releases an old repository address, and no other; 0181 creates no table and
// takes the function's execution away from PUBLIC.
func TestRuntimeRights0181NameTheFunctionTheMigrationCreates(t *testing.T) {
	checkRuntimeRightsFunctions(t, 181, runtimeRights0181, []string{"cxt_release_repository_path(text[], text)"})
}

// The rights script of migration 0196 names the five functions 0196 creates,
// in the order the migration creates them, and no other; 0196 creates no
// table.
func TestRuntimeRights0196NameTheFunctionsTheMigrationCreates(t *testing.T) {
	checkRuntimeRightsFunctions(t, 196, runtimeRights0196, []string{
		"cxt_release_deleted_repository(text)",
		"cxt_release_deleted_organization(text)",
		"cxt_release_deleted_enterprise(text)",
		"cxt_purge_deleted_repo_rows(text, integer)",
		"cxt_purge_deleted_repo(text)",
	})
}

func checkRuntimeRightsFunctions(t *testing.T, migration int, rights string, functions []string) {
	t.Helper()
	if created := migrationTables(t, migration, migration); len(created) != 0 {
		t.Fatalf("%04d creates %v, which no rights script names", migration, created)
	}
	paths, err := filepath.Glob(fmt.Sprintf("../../../../schemas/db/migrations/%04d_*.sql", migration))
	if err != nil || len(paths) != 1 {
		t.Fatalf("migration %04d: %v %v", migration, paths, err)
	}
	raw, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, at := range migrationCreatesFunc.FindAllSubmatchIndex(raw, -1) {
		match := [][]byte{raw[at[0]:at[1]], raw[at[2]:at[3]], raw[at[4]:at[5]]}
		// A trigger function (0196 replaces two) is executed by no
		// account: it runs when its trigger fires, with no right checked.
		if migrationReturnsTrigger.Match(raw[at[1]:]) {
			continue
		}
		var types []string
		for _, argument := range strings.Split(string(match[2]), ",") {
			fields := strings.Fields(argument)
			types = append(types, fields[len(fields)-1])
		}
		signature := string(match[1]) + "(" + strings.Join(types, ", ") + ")"
		want = append(want, signature)
		if !strings.Contains(string(raw), "REVOKE ALL ON FUNCTION "+signature+" FROM PUBLIC;") {
			t.Errorf("%04d leaves %s to PUBLIC", migration, signature)
		}
	}
	script, err := os.ReadFile(rights)
	if err != nil {
		t.Fatal(err)
	}
	list := runtimeRightsFuncs.FindSubmatch(script)
	if list == nil {
		t.Fatalf("the %04d rights script names no functions", migration)
	}
	var got []string
	for _, name := range runtimeRightsFunc.FindAllSubmatch(list[1], -1) {
		got = append(got, string(name[1]))
	}
	if !slices.Equal(want, functions) || !slices.Equal(got, want) {
		t.Fatalf("the script gives execution of\n%v\nthe migration creates\n%v", got, want)
	}
}

// The rights script of migration 0176 names the table 0176 creates, and no
// other, and lets no account delete from it: the server never deletes a
// transfer request.
func TestRuntimeRights0176NameTheTableTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 176, 176)
	got := runtimeRightsTables(t, runtimeRights0176)
	slices.Sort(got)
	if !slices.Equal(want, []string{"repository_transfers"}) || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	if deleted := runtimeRightsDeleted(t, runtimeRights0176); len(deleted) != 0 {
		t.Fatalf("the script lets writers delete from %v", deleted)
	}
	sources, err := filepath.Glob("postgres*.go")
	if err != nil || len(sources) == 0 {
		t.Fatalf("store sources: %v %v", sources, err)
	}
	deletes := regexp.MustCompile(`(?i)\b(?:DELETE\s+FROM|TRUNCATE(?:\s+TABLE)?)\s+(?:public\.)?repository_transfers\b`)
	for _, source := range sources {
		raw, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(source, "_test.go") && deletes.Match(raw) {
			t.Fatalf("%s deletes from repository_transfers, which the rights script does not allow", source)
		}
	}
}

// The rights script of migration 0179 names the three tables 0179 creates,
// and no other.
func TestRuntimeRights0179NameTheTablesTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 179, 179)
	got := runtimeRightsTables(t, runtimeRights0179)
	slices.Sort(got)
	if !slices.Equal(want, []string{"storage_repository_accounts", "storage_repository_ledger", "storage_repository_objects"}) || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
}

// The rights script of migration 0180 names the table 0180 creates, and lets
// no account delete from it: the server never deletes a join request.
func TestRuntimeRights0180NameTheTableTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 180, 180)
	got := runtimeRightsTables(t, runtimeRights0180)
	if !slices.Equal(want, []string{"enterprise_join_requests"}) || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	if deleted := runtimeRightsDeleted(t, runtimeRights0180); len(deleted) != 0 {
		t.Fatalf("the script lets writers delete from %v", deleted)
	}
}

// The rights script of migration 0182 names the table 0182 creates, and lets
// no account delete from it: a refund is the record of what was paid back.
func TestRuntimeRights0182NameTheTableTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 182, 182)
	got := runtimeRightsTables(t, runtimeRights0182)
	if !slices.Equal(want, []string{"billing_coverage_refunds"}) || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	if deleted := runtimeRightsDeleted(t, runtimeRights0182); len(deleted) != 0 {
		t.Fatalf("the script lets writers delete from %v", deleted)
	}
}

// The rights script of migration 0184 names the table 0184 creates, and no
// other, and lets writers delete from it: a kept report is deleted when its
// repository's retention period ends or its session is removed. 0183
// creates no table.
func TestRuntimeRights0184NameTheTableTheMigrationCreates(t *testing.T) {
	if created := migrationTables(t, 183, 183); len(created) != 0 {
		t.Fatalf("0183 creates %v, which no rights script names", created)
	}
	want := migrationTables(t, 184, 184)
	got := runtimeRightsTables(t, runtimeRights0184)
	slices.Sort(got)
	if !slices.Equal(want, []string{"anchored_session_replaced_reports"}) || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	checkRuntimeRightsDeletes(t, runtimeRights0184)
}

// The rights script of migration 0187 names the two tables 0187 creates, and
// no other, and lets no account delete from them: the server never deletes a
// setting change request or its e-mail.
func TestRuntimeRights0187NameTheTablesTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 187, 187)
	got := runtimeRightsTables(t, runtimeRights0187)
	slices.Sort(got)
	if !slices.Equal(want, []string{"setting_change_emails", "setting_change_requests"}) || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	if deleted := runtimeRightsDeleted(t, runtimeRights0187); len(deleted) != 0 {
		t.Fatalf("the script lets writers delete from %v", deleted)
	}
	// The MCP server's account only reads repos: it gets nothing on the
	// requesters' notes and the recipients' addresses.
	if writersOnly := runtimeRightsWritersOnly(t, runtimeRights0187); !slices.Equal(slices.Sorted(slices.Values(writersOnly)), want) {
		t.Fatalf("the script lets readers read %v of %v", writersOnly, want)
	}
	sources, err := filepath.Glob("postgres*.go")
	if err != nil || len(sources) == 0 {
		t.Fatalf("store sources: %v %v", sources, err)
	}
	deletes := regexp.MustCompile(`(?i)\b(?:DELETE\s+FROM|TRUNCATE(?:\s+TABLE)?)\s+(?:public\.)?setting_change_(?:requests|emails)\b`)
	for _, source := range sources {
		raw, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(source, "_test.go") && deletes.Match(raw) {
			t.Fatalf("%s deletes from a setting change table, which the rights script does not allow", source)
		}
	}
}

// The rights script of migration 0190 names the table 0190 creates, and no
// other, lets no account delete from it (a revoked token keeps its row), and
// gives the account that only reads repos nothing on it.
func TestRuntimeRights0190NameTheTableTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 190, 190)
	got := runtimeRightsTables(t, runtimeRights0190)
	if !slices.Equal(want, []string{"upload_tokens"}) || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	if deleted := runtimeRightsDeleted(t, runtimeRights0190); len(deleted) != 0 {
		t.Fatalf("the script lets writers delete from %v", deleted)
	}
	if writersOnly := runtimeRightsWritersOnly(t, runtimeRights0190); !slices.Equal(writersOnly, want) {
		t.Fatalf("the script lets readers read %v of %v", writersOnly, want)
	}
	sources, err := filepath.Glob("postgres*.go")
	if err != nil || len(sources) == 0 {
		t.Fatalf("store sources: %v %v", sources, err)
	}
	deletes := regexp.MustCompile(`(?i)\b(?:DELETE\s+FROM|TRUNCATE(?:\s+TABLE)?)\s+(?:public\.)?upload_tokens\b`)
	for _, source := range sources {
		raw, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(source, "_test.go") && deletes.Match(raw) {
			t.Fatalf("%s deletes from upload_tokens, which the rights script does not allow", source)
		}
	}
}

// 0194 creates no table and needs no rights script: the two views it replaces
// and the trigger function of the search rows keep their rights, and the
// rights on the v2 read index go with its tables. No rights script names a
// table it drops.
func TestRuntimeRights0194NeedNoScript(t *testing.T) {
	if created := migrationTables(t, 194, 194); len(created) != 0 {
		t.Fatalf("0194 creates %v, which no rights script names", created)
	}
	scripts, err := filepath.Glob("../../../../schemas/db/runtime_rights/*.sql")
	if err != nil || len(scripts) == 0 {
		t.Fatalf("rights scripts: %v %v", scripts, err)
	}
	dropped := regexp.MustCompile(`\bdoc_read_(?:events|indexes)_v2\b`)
	for _, script := range scripts {
		raw, err := os.ReadFile(script)
		if err != nil {
			t.Fatal(err)
		}
		if name := dropped.Find(raw); name != nil {
			t.Errorf("%s gives rights on %s, which 0194 drops", filepath.Base(script), name)
		}
	}
}

// Every rights script is in the image of the one-off rights job, and the job
// runs every one of them, in order.
func TestRuntimeRightsJobRunsEveryScript(t *testing.T) {
	scripts, err := filepath.Glob("../../../../schemas/db/runtime_rights/*.sql")
	if err != nil || len(scripts) < 2 {
		t.Fatalf("rights scripts: %v %v", scripts, err)
	}
	image, err := os.ReadFile("../../../../deploy/runtime-rights.Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	job, err := os.ReadFile("../../../../deploy/runtime-rights.sh")
	if err != nil {
		t.Fatal(err)
	}
	runs := regexp.MustCompile(`/runtime_rights/([0-9_]+\.sql)`).FindAllSubmatch(job, -1)
	var ran []string
	for _, name := range runs {
		ran = append(ran, string(name[1]))
	}
	var want []string
	for _, script := range scripts {
		name := filepath.Base(script)
		want = append(want, name)
		if !strings.Contains(string(image), "COPY schemas/db/runtime_rights/"+name+" /runtime_rights/"+name) {
			t.Errorf("the rights job's image does not hold %s", name)
		}
	}
	if !slices.Equal(ran, want) {
		t.Fatalf("the rights job runs %v; the scripts are %v", ran, want)
	}
}

func checkRuntimeRightsDeletes(t *testing.T, script string) {
	t.Helper()
	tables := runtimeRightsTables(t, script)
	new := map[string]bool{}
	for _, table := range tables {
		new[table] = true
	}
	sources, err := filepath.Glob("postgres*.go")
	if err != nil || len(sources) == 0 {
		t.Fatalf("store sources: %v %v", sources, err)
	}
	deletes := regexp.MustCompile(`(?i)\b(?:DELETE\s+FROM|TRUNCATE(?:\s+TABLE)?)\s+(?:public\.)?([a-z_][a-z0-9_]*)`)
	deleted := map[string]bool{}
	for _, source := range sources {
		if strings.HasSuffix(source, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range deletes.FindAllSubmatch(raw, -1) {
			if name := string(match[1]); new[name] {
				deleted[name] = true
			}
		}
	}
	// A later script gives DELETE on some tables of earlier ones.
	if script != runtimeRights0189 {
		for _, name := range runtimeRightsLaterDeletes(t, runtimeRights0189) {
			delete(deleted, name)
		}
	}
	var want []string
	for name := range deleted {
		want = append(want, name)
	}
	slices.Sort(want)
	got := runtimeRightsDeleted(t, script)
	slices.Sort(got)
	if len(want) == 0 || !slices.Equal(got, want) {
		t.Fatalf("the script lets writers delete from\n%v\nthe server deletes from\n%v", got, want)
	}
	for _, name := range got {
		if !new[name] {
			t.Fatalf("%s is not a table the script gives rights on", name)
		}
	}
}

// The rights script of migration 0189 names the table 0189 creates, and no
// other; lets writers delete from it, as a member removes the name they gave
// a collector; keeps it from accounts that only read repos; and lets writers
// delete from reported_collectors, where the server forgets short-lived
// collectors, which the script of 0161 to 0170 did not. 0188 creates no
// table.
func TestRuntimeRights0189NameTheTableTheMigrationCreates(t *testing.T) {
	if created := migrationTables(t, 188, 188); len(created) != 0 {
		t.Fatalf("0188 creates %v, which no rights script names", created)
	}
	want := migrationTables(t, 189, 189)
	got := runtimeRightsTables(t, runtimeRights0189)
	slices.Sort(got)
	if !slices.Equal(want, []string{"collector_names"}) || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	checkRuntimeRightsDeletes(t, runtimeRights0189)
	if writersOnly := runtimeRightsWritersOnly(t, runtimeRights0189); !slices.Equal(writersOnly, want) {
		t.Fatalf("the script lets readers read %v of %v", writersOnly, want)
	}
	if later := runtimeRightsLaterDeletes(t, runtimeRights0189); !slices.Equal(later, []string{"reported_collectors"}) {
		t.Fatalf("the script lets writers delete from the earlier tables %v", later)
	}
	sources, err := filepath.Glob("postgres*.go")
	if err != nil || len(sources) == 0 {
		t.Fatalf("store sources: %v %v", sources, err)
	}
	deletes := regexp.MustCompile(`(?i)\bDELETE\s+FROM\s+(?:public\.)?reported_collectors\b`)
	found := false
	for _, source := range sources {
		raw, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		found = found || (!strings.HasSuffix(source, "_test.go") && deletes.Match(raw))
	}
	if !found {
		t.Fatal("the store no longer deletes from reported_collectors: the script need not let it")
	}
}

// The rights script of migration 0192 names the three tables 0192 creates,
// and no other. The server only reads contracts and invoices: an account
// that writes repos (the API's) gets SELECT on those two and nothing else,
// an account that only reads repos nothing, and no account anything on the
// contracts' history, which only the operator reads. No account may write
// or delete: the operator writes them as their owner.
func TestRuntimeRights0192NameTheTablesTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 192, 192)
	got := runtimeRightsTables(t, runtimeRights0192)
	slices.Sort(got)
	if !slices.Equal(want, []string{"billing_contract_events", "billing_contract_invoices", "billing_contracts"}) || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	if deleted := runtimeRightsDeleted(t, runtimeRights0192); len(deleted) != 0 {
		t.Fatalf("the script lets writers delete from %v", deleted)
	}
	if writersOnly := runtimeRightsWritersOnly(t, runtimeRights0192); !slices.Equal(slices.Sorted(slices.Values(writersOnly)), want) {
		t.Fatalf("the script lets readers read %v of %v", writersOnly, want)
	}
	raw, err := os.ReadFile(runtimeRights0192)
	if err != nil {
		t.Fatal(err)
	}
	readOnly := runtimeRightsNames(t, runtimeRights0192, regexp.MustCompile(`(?s)read_only text\[\] := ARRAY\[(.*?)\];`))
	slices.Sort(readOnly)
	if !slices.Equal(readOnly, []string{"billing_contract_invoices", "billing_contracts"}) {
		t.Fatalf("the server reads %v", readOnly)
	}
	grants := regexp.MustCompile(`GRANT ([A-Z, ]+) ON`).FindAllSubmatch(raw, -1)
	if len(grants) != 1 || string(grants[0][1]) != "SELECT" {
		t.Fatalf("the script grants %q, not SELECT alone", grants)
	}
	sources, err := filepath.Glob("postgres*.go")
	if err != nil || len(sources) == 0 {
		t.Fatalf("store sources: %v %v", sources, err)
	}
	deletes := regexp.MustCompile(`(?i)\b(?:DELETE\s+FROM|TRUNCATE(?:\s+TABLE)?)\s+(?:public\.)?billing_contract(?:s|_invoices|_events)\b`)
	for _, source := range sources {
		body, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		if deletes.Match(body) {
			t.Fatalf("%s deletes from a contract table", source)
		}
	}
}

// The rights script of migration 0193 names the two tables 0193 creates, and
// no other, lets writers delete exactly where the server deletes (a removed
// sink, delivered outbox rows), and gives an account that only reads repos
// nothing on them: the sinks hold sealed credentials.
func TestRuntimeRights0193NameTheTablesTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 193, 193)
	got := runtimeRightsTables(t, runtimeRights0193)
	slices.Sort(got)
	if !slices.Equal(want, []string{"enterprise_audit_outbox", "enterprise_audit_sinks"}) || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	if writersOnly := runtimeRightsWritersOnly(t, runtimeRights0193); !slices.Equal(slices.Sorted(slices.Values(writersOnly)), want) {
		t.Fatalf("the script lets readers read %v of %v", writersOnly, want)
	}
	checkRuntimeRightsDeletes(t, runtimeRights0193)
}

// The rights script of migration 0195 names the table 0195 creates, and no
// other, and lets writers delete from it: a row goes when a stored report
// names its document again.
func TestRuntimeRights0195NameTheTableTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 195, 195)
	got := runtimeRightsTables(t, runtimeRights0195)
	slices.Sort(got)
	if !slices.Equal(want, []string{"storage_kept_blobs"}) || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	checkRuntimeRightsDeletes(t, runtimeRights0195)
}

// The rights script of migration 0197 names the two tables 0197 creates, and
// no other, and lets writers delete where the server deletes: the queued
// deletions the worker has carried out.
func TestRuntimeRights0197NameTheTablesTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 197, 197)
	got := runtimeRightsTables(t, runtimeRights0197)
	slices.Sort(got)
	if !slices.Equal(want, []string{"blob_remote_bodies", "blob_remote_deletions"}) || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	checkRuntimeRightsDeletes(t, runtimeRights0197)
}

// The rights script of migration 0198 names the two tables 0198 creates, and
// no other, lets an account that only reads repos (the MCP server's) read the
// policies its repository authorization needs and nothing of the refusals it
// never audits, and gives no account DELETE: the server deletes no row of
// either table.
func TestRuntimeRights0198NameTheTablesTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 198, 198)
	got := runtimeRightsTables(t, runtimeRights0198)
	slices.Sort(got)
	if !slices.Equal(want, []string{"enterprise_access_denials", "enterprise_access_policies"}) || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	if writersOnly := runtimeRightsWritersOnly(t, runtimeRights0198); !slices.Equal(writersOnly, []string{"enterprise_access_denials"}) {
		t.Fatalf("the script keeps %v from readers", writersOnly)
	}
	raw, err := os.ReadFile(runtimeRights0198)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "DELETE") || strings.Contains(string(raw), "deleted_from") {
		t.Fatal("the script gives DELETE on tables the server never deletes from")
	}
	sources, err := filepath.Glob("postgres*.go")
	if err != nil || len(sources) == 0 {
		t.Fatalf("store sources: %v %v", sources, err)
	}
	deletes := regexp.MustCompile(`(?i)\b(?:DELETE\s+FROM|TRUNCATE(?:\s+TABLE)?)\s+(?:public\.)?enterprise_access_(?:policies|denials)\b`)
	for _, source := range sources {
		body, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		if deletes.Match(body) {
			t.Fatalf("%s deletes from an access policy table", source)
		}
	}
}

// The rights script of migration 0199 names the two tables 0199 creates, and
// no other, lets writers delete where the server deletes (refusal records
// older than a day), and gives an account that only reads repos the list of
// networks but not the refusal records: the read-only MCP server applies
// the lists and records nothing.
func TestRuntimeRights0199NameTheTablesTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 199, 199)
	got := runtimeRightsTables(t, runtimeRights0199)
	slices.Sort(got)
	if !slices.Equal(want, []string{"enterprise_ip_denials", "enterprise_ip_policies"}) || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	if writers := runtimeRightsWritersOnly(t, runtimeRights0199); !slices.Equal(writers, []string{"enterprise_ip_denials"}) {
		t.Fatalf("only writers get rights on %v", writers)
	}
	checkRuntimeRightsDeletes(t, runtimeRights0199)
}

// The rights script of migration 0200 names the two tables 0200 creates, and
// no other, lets writers delete only provisioned identities (tokens are
// revoked, never deleted), and gives an account that only reads repos
// nothing on them: the tokens' hashes stay with the API.
func TestRuntimeRights0200NameTheTablesTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 200, 200)
	got := runtimeRightsTables(t, runtimeRights0200)
	slices.Sort(got)
	if !slices.Equal(want, []string{"enterprise_scim_tokens", "enterprise_scim_users"}) || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	if writersOnly := runtimeRightsWritersOnly(t, runtimeRights0200); !slices.Equal(slices.Sorted(slices.Values(writersOnly)), want) {
		t.Fatalf("the script lets readers read %v of %v", writersOnly, want)
	}
	checkRuntimeRightsDeletes(t, runtimeRights0200)
}

// The rights script of migration 0206 names the two tables 0206 creates, and
// no other, lets writers delete from both (the identity provider deletes
// groups and members), and gives an account that only reads repos nothing on
// them.
func TestRuntimeRights0206NameTheTablesTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 206, 206)
	got := runtimeRightsTables(t, runtimeRights0206)
	slices.Sort(got)
	if !slices.Equal(want, []string{"identity_group_members", "identity_groups"}) || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	if writersOnly := runtimeRightsWritersOnly(t, runtimeRights0206); !slices.Equal(slices.Sorted(slices.Values(writersOnly)), want) {
		t.Fatalf("the script lets readers read %v of %v", writersOnly, want)
	}
	checkRuntimeRightsDeletes(t, runtimeRights0206)
}

// The rights script of migration 0207 names the five tables 0207 creates, and
// no other, lets writers delete from all of them, and gives an account that
// only reads repos nothing on them.
func TestRuntimeRights0207NameTheTablesTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 207, 207)
	got := runtimeRightsTables(t, runtimeRights0207)
	slices.Sort(got)
	if len(want) != 5 || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	if writersOnly := runtimeRightsWritersOnly(t, runtimeRights0207); !slices.Equal(slices.Sorted(slices.Values(writersOnly)), want) {
		t.Fatalf("the script lets readers read %v of %v", writersOnly, want)
	}
	checkRuntimeRightsDeletes(t, runtimeRights0207)
}

// The rights script of migration 0213 names the one table 0213 creates, lets
// writers delete from it, and gives an account that only reads repos nothing
// on it.
func TestRuntimeRights0213NameTheTableTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 213, 213)
	got := runtimeRightsTables(t, runtimeRights0213)
	if len(want) != 1 || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	if writersOnly := runtimeRightsWritersOnly(t, runtimeRights0213); !slices.Equal(writersOnly, want) {
		t.Fatalf("the script lets readers read %v of %v", writersOnly, want)
	}
	checkRuntimeRightsDeletes(t, runtimeRights0213)
}

// The rights script of migration 0217 names the one table 0217 creates and
// lets writers delete from it; an account that only reads repos reads it,
// because the MCP server asks it what a teammate may read.
func TestRuntimeRights0217NameTheTableTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 217, 217)
	got := runtimeRightsTables(t, runtimeRights0217)
	if len(want) != 1 || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	checkRuntimeRightsDeletes(t, runtimeRights0217)
}

// The rights script of migration 0216 names the two tables 0216 creates, lets
// writers delete from both, and gives an account that only reads repos nothing
// on them.
func TestRuntimeRights0216NameTheTablesTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 216, 216)
	got := runtimeRightsTables(t, runtimeRights0216)
	if len(want) != 2 || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	if writersOnly := runtimeRightsWritersOnly(t, runtimeRights0216); !slices.Equal(writersOnly, want) {
		t.Fatalf("the script lets readers read %v of %v", writersOnly, want)
	}
	// Both go with an account, whose deletion names its tables in a list and
	// not in a statement (accountDeletedRows).
	if deleted := runtimeRightsDeleted(t, runtimeRights0216); !slices.Equal(deleted, want) {
		t.Fatalf("the script lets writers delete from %v of %v", deleted, want)
	}
}

// The rights script of migration 0212 names the one table 0212 creates, lets
// writers delete from it, and gives an account that only reads repos nothing
// on it.
func TestRuntimeRights0212NameTheTableTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 212, 212)
	got := runtimeRightsTables(t, runtimeRights0212)
	if len(want) != 1 || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	if writersOnly := runtimeRightsWritersOnly(t, runtimeRights0212); !slices.Equal(writersOnly, want) {
		t.Fatalf("the script lets readers read %v of %v", writersOnly, want)
	}
	checkRuntimeRightsDeletes(t, runtimeRights0212)
}

// The rights script of migration 0211 names the one table 0211 creates, from
// which nothing is deleted, and gives an account that only reads repos nothing
// on it.
func TestRuntimeRights0211NameTheTableTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 211, 211)
	got := runtimeRightsTables(t, runtimeRights0211)
	if len(want) != 1 || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	if writersOnly := runtimeRightsWritersOnly(t, runtimeRights0211); !slices.Equal(writersOnly, want) {
		t.Fatalf("the script lets readers read %v of %v", writersOnly, want)
	}
	if deleted := runtimeRightsDeleted(t, runtimeRights0211); len(deleted) != 0 {
		t.Fatalf("the script lets writers delete from %v", deleted)
	}
}

// The rights script of migration 0209 names the two tables 0209 creates, and
// no other, lets writers delete from both, and gives an account that only
// reads repos nothing on them.
func TestRuntimeRights0209NameTheTablesTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 209, 209)
	got := runtimeRightsTables(t, runtimeRights0209)
	slices.Sort(got)
	if len(want) != 2 || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	if writersOnly := runtimeRightsWritersOnly(t, runtimeRights0209); !slices.Equal(slices.Sorted(slices.Values(writersOnly)), want) {
		t.Fatalf("the script lets readers read %v of %v", writersOnly, want)
	}
	checkRuntimeRightsDeletes(t, runtimeRights0209)
}

// The rights script of migration 0201 names the two tables 0201 creates, and
// no other, and lets writers delete from both: an owner removes a retention
// period or releases a legal hold.
func TestRuntimeRights0201NameTheTablesTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 201, 201)
	got := runtimeRightsTables(t, runtimeRights0201)
	slices.Sort(got)
	if !slices.Equal(want, []string{"enterprise_retention_policies", "repository_legal_holds"}) || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	checkRuntimeRightsDeletes(t, runtimeRights0201)
}

// The rights script of migration 0202 names the one table 0202 creates and
// lets no account delete from it: a row goes with its blob.
func TestRuntimeRights0202NameTheTableTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 202, 202)
	got := runtimeRightsTables(t, runtimeRights0202)
	if !slices.Equal(want, []string{"blob_rewrites"}) || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	if deleted := runtimeRightsDeleted(t, runtimeRights0202); len(deleted) != 0 {
		t.Fatal("the script lets accounts delete from", deleted)
	}
}

// The rights script of migration 0210 names the three tables 0210 creates,
// and no other, and lets writers delete from search_packs: the API puts packs
// together and deletes those.
func TestRuntimeRights0210NameTheTablesTheMigrationCreates(t *testing.T) {
	want := migrationTables(t, 210, 210)
	got := runtimeRightsTables(t, runtimeRights0210)
	slices.Sort(got)
	if !slices.Equal(want, []string{"search_pack_groups", "search_packs", "search_repositories"}) || !slices.Equal(got, want) {
		t.Fatalf("the script gives rights on\n%v\nthe migration creates\n%v", got, want)
	}
	checkRuntimeRightsDeletes(t, runtimeRights0210)
}
