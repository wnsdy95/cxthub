//go:build postgres

package store

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// cancelAfterStatement ends a request the moment one of its statements has
// finished, as a client that hangs up does.
type cancelAfterStatement struct {
	statement string
	cancel    context.CancelFunc
}

type tracedStatementKey struct{}

func (c *cancelAfterStatement) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, tracedStatementKey{}, data.SQL)
}

func (c *cancelAfterStatement) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	if sql, _ := ctx.Value(tracedStatementKey{}).(string); c.cancel != nil && strings.HasPrefix(sql, c.statement) {
		c.cancel()
	}
}

// pgx closes a connection whose ROLLBACK it cannot send, so a rollback in the
// context of a request that has ended costs the pool a healthy connection.
func TestPGRollbackAfterCancelledRequestKeepsConnection(t *testing.T) {
	dsn := os.Getenv("CXT_TEST_DSN")
	if dsn == "" {
		t.Skip("CXT_TEST_DSN unset")
	}
	ctx := context.Background()
	st, err := NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { st.Close() }()
	if _, err = st.ApplyMigrations(ctx, "../../../../schemas/db/migrations"); err != nil {
		t.Fatal(err)
	}
	config := st.pool.Config()
	config.MinConns, config.MaxConns = 0, 1
	trace := &cancelAfterStatement{}
	config.ConnConfig.Tracer = trace
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	st.pool.Close()
	st.pool = pool

	connection := func() (pid int) {
		t.Helper()
		if err := st.pool.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
			t.Fatal(err)
		}
		return pid
	}
	now, organization := time.Now().UTC(), domain.NewID("ent_")
	for _, row := range []struct {
		name, statement string
		refused         func(context.Context) error
	}{
		{"device pairing", "DELETE FROM device_pairings", func(request context.Context) error {
			session := domain.Session{Token: domain.HashToken("no-such-token"), UserID: "dev:rollback", ExpiresAt: now.Add(time.Hour)}
			return st.RedeemDevicePairing(request, "no-such-code", "no-such-poll", session, now)
		}},
		{"organization member", "DELETE FROM organization_memberships", func(request context.Context) error {
			return st.RemoveOrganizationMemberWithAudit(request, organization, "dev:none", domain.OrganizationAuditEvent{
				ID: domain.NewID("aud_"), OrganizationID: organization, ActorID: "dev:rollback", Action: "organization.member.removed",
				TargetType: "user", TargetID: "dev:none", CreatedAt: now})
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			before := connection()
			request, cancel := context.WithCancel(ctx)
			defer cancel()
			trace.statement, trace.cancel = row.statement, cancel
			err := row.refused(request)
			if !errors.Is(err, domain.ErrNotFound) || request.Err() == nil {
				t.Fatalf("refusal = %v, request = %v; want a refusal in a request that has ended", err, request.Err())
			}
			if after := connection(); after != before {
				t.Fatalf("the rollback closed connection %d; the pool opened %d in its place", before, after)
			}
		})
	}
}
