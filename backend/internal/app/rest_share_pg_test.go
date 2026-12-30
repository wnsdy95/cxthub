//go:build postgres

package app

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func newPGRestShareFixture(t *testing.T) *restShareFixture {
	t.Helper()
	_, storage, _ := collaborationPG(t)
	return newRestShareFixture(t, storage, func(repo domain.ContentHash) {
		ctx := systemTestContext()
		connection, err := pgxpool.New(ctx, collaborationDSN(t))
		if err != nil {
			t.Fatal(err)
		}
		defer connection.Close()
		gone, err := connection.Exec(ctx, `DELETE FROM doc_read_indexes_v3 WHERE hash IN (SELECT hash FROM repo_blobs WHERE repo_id=$1 AND kind='doc')`, string(repo))
		if err != nil || gone.RowsAffected() == 0 {
			t.Fatal("no stored indexes", err)
		}
	})
}

// The rule of what is shown before a push, asked of every reader over the
// production store.
func TestPGOnlyWhatIsSaidSinceIsShownToTeammates(t *testing.T) {
	restShareRule(t, newPGRestShareFixture)
}

func TestPGWhatIsShownSaysWhatItIs(t *testing.T) {
	restShareRest(t, newPGRestShareFixture)
}
