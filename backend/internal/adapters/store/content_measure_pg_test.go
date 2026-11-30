//go:build postgres

package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const contentMeasureDir = "../../../../schemas/db/maintenance"

// contentMeasureStatements reads the measurement script as the statements psql
// sends: its psql commands and comments left out, one statement per semicolon
// that ends a line.
func contentMeasureStatements(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, `\`) || strings.HasPrefix(trimmed, "--") {
			continue
		}
		kept = append(kept, line)
	}
	var statements []string
	for _, part := range strings.Split(strings.Join(kept, "\n"), ";\n") {
		if s := strings.TrimSpace(part); s != "" {
			statements = append(statements, s)
		}
	}
	return statements
}

// Every statement of the measurements the Render job runs
// (deploy/render-content-measure.yaml) runs on the schema of this release, in
// a read-only transaction: a column a migration renames or a table it drops
// fails here, not in the one-off job on the real database, and nothing in the
// script can write. Only reading the write-ahead log's folder may be refused,
// to an account without pg_monitor, as psql then prints and goes on.
func TestPGContentMeasureRunsReadOnlyOnThisSchema(t *testing.T) {
	st, ctx := chunkReusePG(t)
	files, err := filepath.Glob(filepath.Join(contentMeasureDir, "*.sql"))
	if err != nil || len(files) < 2 {
		t.Fatalf("measurements in %s: %v %v", contentMeasureDir, files, err)
	}
	var statements []string
	for _, file := range files {
		read := contentMeasureStatements(t, file)
		if len(read) < 10 {
			t.Fatalf("read %d statements from %s", len(read), file)
		}
		statements = append(statements, read...)
	}
	for _, statement := range statements {
		tx, err := st.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
		if err != nil {
			t.Fatal(err)
		}
		rows, err := tx.Query(ctx, statement)
		if err == nil {
			for rows.Next() {
			}
			rows.Close()
			err = rows.Err()
		}
		_ = tx.Rollback(ctx)
		var pgErr *pgconn.PgError
		if err != nil && strings.Contains(statement, "pg_ls_waldir") && errors.As(err, &pgErr) && pgErr.Code == "42501" {
			continue
		}
		if err != nil {
			t.Errorf("%v\n%s", err, statement)
		}
	}
}
