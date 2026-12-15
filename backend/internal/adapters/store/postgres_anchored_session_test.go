//go:build postgres

package store

import (
	"context"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// removeAnchoredSessionsPG takes the repository's reports out of the database
// when the test ends. Tests that share a database read every stored report
// (the maintenance measurements do), so a report a test damaged on purpose
// must not outlive it.
func removeAnchoredSessionsPG(t *testing.T, st *PostgresStore, repo domain.ContentHash) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := st.pool.Exec(ctx, `DELETE FROM anchored_sessions WHERE repo_id=$1`, repo); err != nil {
			t.Errorf("removing the test's reports: %v", err)
		}
	})
}

func TestPGAnchoredSessionPersistence(t *testing.T) {
	st, ctx, repo := sessionArchivePG(t)
	checkAnchoredSessionPersistence(t, ctx, st, repo)
}

func TestPGAnchoredSessionListLeavesOutAReportItDoesNotAccept(t *testing.T) {
	st, ctx, repo := sessionArchivePG(t)
	removeAnchoredSessionsPG(t, st, repo)
	update := func(t *testing.T, statement string, args ...any) {
		t.Helper()
		tag, err := st.pool.Exec(ctx, statement, args...)
		if err != nil || tag.RowsAffected() != 1 {
			t.Fatalf("%d rows: %v", tag.RowsAffected(), err)
		}
	}
	checkAnchoredSessionListLeavesOutAReportItDoesNotAccept(t, ctx, st, repo, anchoredSessionCorruptions{
		fromANewerServer: func(t *testing.T, provider domain.ProviderKind, sessionID, content string) {
			update(t, `UPDATE anchored_sessions SET body = body || jsonb_build_object('field_of_a_newer_server', $4::text), body_hash = $5
 WHERE repo_id=$1 AND provider=$2 AND session_id=$3`, repo, provider, sessionID, content, domain.HashContent([]byte(content)))
		},
		undecodable: func(t *testing.T, provider domain.ProviderKind, sessionID, content string) string {
			update(t, `UPDATE anchored_sessions SET body = jsonb_build_object('segments', $4::text) WHERE repo_id=$1 AND provider=$2 AND session_id=$3`,
				repo, provider, sessionID, content)
			return `session "` + sessionID + `"`
		},
	})
}

// Removing a report removes its index entries with it, and the checks the
// table itself makes hold even for a writer that skips the application.
func TestPGAnchoredSessionTableConstraints(t *testing.T) {
	st, ctx, repo := sessionArchivePG(t)
	session := anchoredStoreSession(t, repo, domain.ProviderClaude, "session-1", "uploader-1", anchoredStoreSHA("a"))
	if err := st.PutAnchoredSession(ctx, session); err != nil {
		t.Fatal(err)
	}
	for name, statement := range map[string]string{
		"an unknown tool":               `UPDATE anchored_sessions SET provider='other' WHERE repo_id=$1`,
		"an identifier with a slash":    `UPDATE anchored_sessions SET session_id='a/b' WHERE repo_id=$1`,
		"a blank uploader":              `UPDATE anchored_sessions SET uploader=' ' WHERE repo_id=$1`,
		"an archive without an account": `UPDATE anchored_sessions SET archived_at=now() WHERE repo_id=$1`,
		"an account without an archive": `UPDATE anchored_sessions SET archived_by='someone' WHERE repo_id=$1`,
		"a short commit number":         `UPDATE anchored_session_commits SET commit_sha='abc1234' WHERE repo_id=$1`,
		"an unknown link rule":          `UPDATE anchored_session_commits SET rule='guessed' WHERE repo_id=$1`,
	} {
		if _, err := st.pool.Exec(ctx, statement, repo); err == nil {
			t.Errorf("%s was accepted by the table", name)
		}
	}
	// Every rule a report may name is taken (0203 added holds-written-files).
	for _, rule := range []string{domain.AnchoredLinkFolderAndTime, domain.AnchoredLinkHeldWork, domain.AnchoredLinkPrintedNumber} {
		if _, err := st.pool.Exec(ctx, `UPDATE anchored_session_commits SET rule=$2 WHERE repo_id=$1`, repo, rule); err != nil {
			t.Errorf("the rule %s was refused by the table: %v", rule, err)
		}
	}
	if _, err := st.pool.Exec(ctx, `INSERT INTO anchored_session_commits(repo_id,provider,session_id,commit_sha,segment_no,rule) VALUES($1,'claude','no-such-session',$2,1,'printed-number')`, repo, anchoredStoreSHA("b")); err == nil {
		t.Error("an index entry without its report was accepted")
	}
	if _, err := st.pool.Exec(ctx, `DELETE FROM anchored_sessions WHERE repo_id=$1`, repo); err != nil {
		t.Fatal(err)
	}
	var remaining int
	if err := st.pool.QueryRow(context.Background(), `SELECT count(*) FROM anchored_session_commits WHERE repo_id=$1`, repo).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("index entries outlived their report: %d %v", remaining, err)
	}
}
