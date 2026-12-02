//go:build postgres

package store

import (
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func TestPGAnchoredUsagePersistence(t *testing.T) {
	st, ctx, _ := sessionArchivePG(t)
	suffix := domain.NewID("")[:12]
	checkAnchoredUsagePersistence(t, ctx, st, suffix)

	// The table keeps the promises for a writer that skips the application.
	repo := domain.HashContent([]byte("table " + suffix))
	if _, err := st.PutRepo(ctx, domain.Repo{ID: repo}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutAnchoredSession(ctx, anchoredStoreSession(t, repo, domain.ProviderClaude, "s1", "uploader-"+suffix, anchoredStoreSHA("a"), anchoredStoreSHA("b"))); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutAnchoredSessionUsage(ctx, repo, domain.ProviderClaude, "s1", "uploader-"+suffix,
		[]domain.AnchoredUsageSlot{{At: usageStoreTime(0), FirstOrdinal: 0, LastOrdinal: 1, Output: 5, Messages: 1}}, nil); err != nil {
		t.Fatal(err)
	}
	for name, statement := range map[string]string{
		"a slot off the 15-minute grid":    `UPDATE anchored_session_usage SET slot = slot + interval '1 minute' WHERE repo_id=$1`,
		"a slot with a fraction":           `UPDATE anchored_session_usage SET slot = slot + interval '1 millisecond' WHERE repo_id=$1`,
		"a negative token count":           `UPDATE anchored_session_usage SET cache_read_tokens = -1 WHERE repo_id=$1`,
		"a last record before the first":   `UPDATE anchored_session_usage SET first_ordinal = 2 WHERE repo_id=$1`,
		"a negative first record":          `UPDATE anchored_session_usage SET first_ordinal = -1 WHERE repo_id=$1`,
		"usage without its uploader":       `UPDATE anchored_session_usage SET uploader = ' ' WHERE repo_id=$1`,
		"a negative message count":         `UPDATE anchored_session_usage SET messages = -1 WHERE repo_id=$1`,
		"usage of a session not stored":    `UPDATE anchored_session_usage SET session_id = 'missing' WHERE repo_id=$1`,
		"the same slot of a session twice": `INSERT INTO anchored_session_usage SELECT * FROM anchored_session_usage WHERE repo_id=$1`,
	} {
		if _, err := st.pool.Exec(ctx, statement, repo); err == nil {
			t.Errorf("%s was accepted by the table", name)
		}
	}
	var estimated, open bool
	if err := st.pool.QueryRow(ctx, `SELECT estimated, open FROM anchored_session_usage WHERE repo_id=$1`, repo).Scan(&estimated, &open); err != nil || estimated || open {
		t.Fatalf("a stored slot is estimated %v, open %v: %v", estimated, open, err)
	}
	// Removing the repository removes its sessions' usage.
	if _, err := st.pool.Exec(ctx, `DELETE FROM repos WHERE id=$1`, repo); err != nil {
		t.Fatal(err)
	}
	var remaining int
	if err := st.pool.QueryRow(ctx, `SELECT count(*) FROM anchored_session_usage WHERE repo_id=$1`, repo).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("usage outlived its repository: %d %v", remaining, err)
	}
}

func TestPGTokenActivitySettingPersistence(t *testing.T) {
	st, ctx, _ := sessionArchivePG(t)
	suffix := domain.NewID("")[:12]
	checkTokenActivitySettingPersistence(t, ctx, st, suffix)
	// A user stored without the setting gets the column's default.
	user := domain.User{ID: "u_default_" + suffix, Email: "default-" + suffix + "@example.com", Name: "Default", Username: "default-" + suffix}
	if err := st.UpsertUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	var shown bool
	if err := st.pool.QueryRow(ctx, `SELECT show_token_activity FROM users WHERE id=$1`, user.ID).Scan(&shown); err != nil || shown != domain.DefaultShowTokenActivity {
		t.Fatalf("the column's default: %v %v", shown, err)
	}
}
