//go:build postgres

package store

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// Each user has a computer name setting, off by default and changed only as
// a preference, and a random key of its own (0205); an unknown account is
// left out.
func TestPGComputerNameSettings(test *testing.T) {
	fixture, storage := authorityScopePG(test)
	first := userPreferencesUserPG(test, fixture.ctx, storage)
	second := userPreferencesUserPG(test, fixture.ctx, storage)
	var settings outbound.ComputerNameStore = storage
	read := func() map[string]domain.ComputerNameSetting {
		test.Helper()
		got, err := settings.ComputerNameSettings(fixture.ctx, []string{first.ID, second.ID, "user_unknown"})
		if err != nil {
			test.Fatal(err)
		}
		return got
	}
	before := read()
	if len(before) != 2 || before[first.ID].Shown || before[second.ID].Shown || first.ComputerNameShown() {
		test.Fatal("computer names are shown by default", before, first)
	}
	if len(before[first.ID].Key) != 16 || bytes.Equal(before[first.ID].Key, before[second.ID].Key) {
		test.Fatal("each user needs a key of its own", before)
	}
	shown := true
	updated, err := storage.UpdateUserPreferences(fixture.ctx, first.ID, domain.UserPreferencesPatch{ShowComputerName: &shown})
	if err != nil || !updated.ComputerNameShown() {
		test.Fatal("the setting was not turned on", updated, err)
	}
	// Storing the user again, as a login does, keeps the setting and the key.
	if err := storage.UpsertUser(fixture.ctx, first); err != nil {
		test.Fatal(err)
	}
	after := read()
	if !after[first.ID].Shown || after[second.ID].Shown || !bytes.Equal(after[first.ID].Key, before[first.ID].Key) {
		test.Fatal("the setting or the key changed", before, after)
	}
	if stored, err := storage.GetUser(fixture.ctx, first.ID); err != nil || !stored.ComputerNameShown() {
		test.Fatal("the stored user does not show its computers' names", stored, err)
	}
	if empty, err := settings.ComputerNameSettings(fixture.ctx, nil); err != nil || len(empty) != 0 {
		test.Fatal("no accounts", empty, err)
	}
}

// 0205 numbers the computers each user already uploaded from, in the order
// the server first saw them, with the digest the server computes; a cloud
// session is not a computer. The server then numbers a new computer next,
// once, and never renumbers one.
func TestPGComputerNumbersFrom0205(test *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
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
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".sql" || entry.Name() >= "0205" {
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
	if _, err := storage.ApplyMigrations(ctx, earlier); err != nil {
		test.Fatal("migrate a fresh database to 0204", err)
	}
	repo, _ := rootPGRepo(test, ctx, storage)
	var account string
	if err := storage.pool.QueryRow(ctx, `SELECT uploader_id FROM (SELECT owner_id AS uploader_id FROM repositories WHERE id=(SELECT repository_id FROM repos WHERE id=$1)) AS owner`, string(repo)).Scan(&account); err != nil {
		test.Fatal(err)
	}
	exec := func(statement string, arguments ...any) {
		test.Helper()
		if _, err := storage.pool.Exec(ctx, statement, arguments...); err != nil {
			test.Fatal(statement, err)
		}
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	session := func(id, machine string, created time.Time) {
		exec(`INSERT INTO anchored_sessions (repo_id, provider, session_id, uploader, body, body_hash, revision, created_at, updated_at)
VALUES ($1, 'claude', $2, $3, jsonb_build_object('machine', $4::text), 'sha256:'||repeat('0', 64), 1, $5, $5)`, string(repo), id, account, machine, created)
	}
	session("s-desk", "desk", at.Add(time.Hour))
	session("s-laptop", "laptop", at)
	session("s-laptop-2", "laptop", at.Add(3*time.Hour))
	session("s-none", "", at.Add(-time.Hour))
	exec(`INSERT INTO reported_collectors (repo_id, account, machine, cxt_version, run_error, heard_at) VALUES ($1, $2, 'build-box', '1.0.0', '', $3)`, string(repo), account, at.Add(2*time.Hour))
	exec(`INSERT INTO reported_collectors (repo_id, account, machine, cxt_version, run_error, heard_at, cloud_provider, cloud_session) VALUES ($1, $2, 'cloud-key', '1.0.0', '', $3, 'claude', 'cse_0123456789')`, string(repo), account, at.Add(-2*time.Hour))

	if n, err := storage.ApplyMigrations(ctx, bundle); err != nil || n != 11 {
		test.Fatal("apply 0205 to 0215", n, err)
	}
	settings, err := storage.ComputerNameSettings(ctx, []string{account})
	if err != nil {
		test.Fatal(err)
	}
	setting := settings[account]
	want := map[string]int{domain.ComputerDigest(setting.Key, "laptop"): 1, domain.ComputerDigest(setting.Key, "desk"): 2, domain.ComputerDigest(setting.Key, "build-box"): 3}
	if !reflect.DeepEqual(setting.Numbers, want) {
		test.Fatalf("numbers after 0205\n got %v\nwant %v", setting.Numbers, want)
	}
	// Two writers number two new computers at once: each gets its own next
	// number. Numbering one again changes nothing.
	var group sync.WaitGroup
	for _, machine := range []string{"tablet", "phone"} {
		group.Add(1)
		go func(machine string) {
			defer group.Done()
			if err := storage.NumberComputer(ctx, account, domain.ComputerDigest(setting.Key, machine)); err != nil {
				test.Error(err)
			}
		}(machine)
	}
	group.Wait()
	if err := storage.NumberComputer(ctx, account, domain.ComputerDigest(setting.Key, "laptop")); err != nil {
		test.Fatal(err)
	}
	if err := storage.NumberComputer(ctx, "user_unknown", "0123456789ab"); err != nil {
		test.Fatal(err)
	}
	settings, err = storage.ComputerNameSettings(ctx, []string{account})
	if err != nil {
		test.Fatal(err)
	}
	got := settings[account].Numbers
	tablet, phone := got[domain.ComputerDigest(setting.Key, "tablet")], got[domain.ComputerDigest(setting.Key, "phone")]
	if len(got) != 5 || got[domain.ComputerDigest(setting.Key, "laptop")] != 1 || tablet+phone != 9 || tablet == phone {
		test.Fatalf("numbers after numbering: %v", got)
	}
}
