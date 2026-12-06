//go:build postgres

package http

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// Billing's periodic pass tells the operator, once a day, about a space
// without a paid plan whose Free repositories hold more than 10 GiB together,
// with how many repositories hold it; a second pass the same day says
// nothing more.
func TestPGFreeSpaceAlertIsLoggedOnceADay(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(time.Hour))
	alice, _ := f.login("alert-pass")
	var space string
	if err := f.db.QueryRow(f.ctx, `SELECT id FROM namespaces WHERE kind='user' AND user_id=$1`, alice.ID).Scan(&space); err != nil {
		t.Fatal(err)
	}
	for i, size := range []int64{6 * domain.GiB, 7 * domain.GiB} {
		repository, err := f.ids.CreateRepository(f.ctx, alice, fmt.Sprintf("alert-%d-%s", i, domain.NewID("")[:8]))
		if err != nil {
			t.Fatal(err)
		}
		// What the repository holds, as the storage worker counts it: in its
		// own account and once in its space's.
		key := fmt.Sprintf("blob:alert-pass-%d", i)
		if _, err := f.db.Exec(f.ctx, `SELECT cxt_storage_repository_apply($1,$2,$3,'test',true)`, repository.ID, key, size); err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.Exec(f.ctx, `SELECT cxt_storage_apply($1,$2,$3,'test',true)`, space, key, size); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = f.db.Exec(f.ctx, `SELECT cxt_storage_repository_apply($1,$2,0,'test',true)`, repository.ID, key)
			_, _ = f.db.Exec(f.ctx, `SELECT cxt_storage_apply($1,$2,0,'test',true)`, space, key)
		})
	}
	logged := captureLog(t)
	for range 2 {
		if err := f.billing.Pass(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	line := fmt.Sprintf("billing: operator alert: space %s (personal) without a paid plan holds %d bytes in its 2 Free repositories together, over %d bytes", space, 13*domain.GiB, domain.FreeSpaceAlertBytes)
	if n := strings.Count(logged.String(), line); n != 1 {
		t.Fatalf("told %d times, want once:\n%s", n, logged.String())
	}
}
