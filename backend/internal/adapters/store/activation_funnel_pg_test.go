//go:build postgres

package store

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// The funnel script counts what docs/TELEMETRY.md says it counts. The people
// are made in a transaction that is rolled back; whoever else the database
// holds is left out with the script's own setting.
func TestPGActivationFunnelCountsPlansAndPayments(t *testing.T) {
	st, ctx := chunkReusePG(t)
	tx, err := st.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%v\n%s", err, sql)
		}
	}

	// Wednesday noon in Seoul, six weeks ago: every step below stays in the week.
	seoul := time.FixedZone("KST", 9*60*60)
	now := time.Now().In(seoul)
	monday := time.Date(now.Year(), now.Month(), now.Day()-(int(now.Weekday())+6)%7-42, 0, 0, 0, 0, seoul)
	signedUp := monday.Add(2*24*time.Hour + 12*time.Hour)
	week := monday.Format(time.DateOnly)
	day, hour := 24*time.Hour, time.Hour
	run := fmt.Sprintf("funnel%d", time.Now().UnixNano())
	id := func(name string) string { return run + "-" + name }

	// A bare null among the names is no name, and must not empty the counts.
	exec(`SELECT set_config('cxthub.excluded_accounts', (
		SELECT array_append(array_agg(DISTINCT x.id), NULL)::text FROM (
			SELECT id FROM users UNION SELECT uploader FROM anchored_sessions UNION SELECT created_by FROM billing_subscriptions
			UNION SELECT $1::text) x), true)`, id("operator"))
	people := []string{"regular", "free-month", "past-free-month", "sandbox", "granted", "refused", "only-opened", "late", "on-hold", "nothing", "operator"}
	for _, name := range people {
		exec(`INSERT INTO users(id, email, username, created_at) VALUES($1, $2, $1, $3)`, id(name), id(name)+"@example.com", signedUp)
	}
	repo, operators := domain.HashContent([]byte(run)), domain.HashContent([]byte(run+"-operator"))
	for _, r := range []domain.ContentHash{repo, operators} {
		exec(`INSERT INTO repos(id, remote_url, team, created_at) VALUES($1, $2, 'x', $3)`, string(r), "https://example.com/"+string(r), signedUp)
	}
	upload := func(name string, repo domain.ContentHash, session string, after time.Duration) {
		exec(`INSERT INTO anchored_sessions(repo_id, provider, session_id, uploader, body, body_hash, revision, created_at, updated_at)
			VALUES($1, 'claude', $2, $3, '{}', $4, 1, $5, $5)`, string(repo), session, id(name), string(repo), signedUp.Add(after))
	}
	upload("operator", operators, "s0", hour)
	upload("regular", repo, "s1", 2*hour)
	upload("regular", repo, "s2", 3*hour)
	upload("regular", operators, "s3", 26*hour)
	upload("free-month", repo, "s4", 4*hour)
	upload("nothing", repo, "s5", 8*day)

	type plan struct {
		buyer, provider, env, interval, status string
		promo                                  bool
		opened                                 time.Duration
		active, period                         time.Duration // 0: never
	}
	month := 30 * day
	for i, p := range []plan{
		{"regular", "paypal", "live", "monthly", "ACTIVE", false, day, day + hour, day + 2*month},
		{"free-month", "paypal", "live", "monthly", "CANCELLED", true, 2 * day, 2 * day, 2*day + month},
		{"past-free-month", "paypal", "live", "monthly", "ACTIVE", true, 3 * day, 3 * day, 3*day + 2*month},
		{"past-free-month", "paypal", "live", "annual", "CANCELLED", true, 3 * day, 0, 0},
		{"sandbox", "paypal", "sandbox", "monthly", "ACTIVE", false, day, day, day + month},
		{"granted", "operator", "", "monthly", "ACTIVE", false, day, day, day + month},
		{"refused", "paypal", "live", "annual", "CANCELLED", true, day, 0, 0},
		{"only-opened", "paypal", "live", "annual", "APPROVAL_PENDING", true, day, 0, 0},
		// In its free month, with a first payment PayPal put later.
		{"late", "paypal", "live", "monthly", "ACTIVE", true, day, 30 * day, 30*day + 2*month},
		{"on-hold", "paypal", "live", "monthly", "SUSPENDED", false, day, day, day + month},
		{"operator", "paypal", "live", "annual", "ACTIVE", true, day, day, day + 365*day},
	} {
		at := func(after time.Duration) *time.Time {
			if after == 0 {
				return nil
			}
			v := signedUp.Add(after)
			return &v
		}
		exec(`INSERT INTO billing_subscriptions(provider, subscription_id, subject_kind, subject_id, created_by, plan_id, tier, billing_interval,
				quantity, status, current_period_end, promo, activated_at, created_at, updated_at, paypal_env)
			VALUES($1, $2, 'namespace', $2, $3, 'P-1', 'pro', $4, 1, $5, $6, $7, $8, $9, $9, NULLIF($10, ''))`,
			p.provider, id(fmt.Sprint(i)), id(p.buyer), p.interval, p.status, at(p.period), p.promo, at(p.active), at(p.opened), p.env)
	}

	results := map[string][]map[string]any{}
	for _, statement := range contentMeasureStatements(t, filepath.Join(contentMeasureDir, "activation_funnel.sql")) {
		if strings.HasPrefix(statement, "SET ") {
			continue
		}
		rows, err := tx.Query(ctx, statement)
		if err != nil {
			t.Fatalf("%v\n%s", err, statement)
		}
		got, err := pgx.CollectRows(rows, pgx.RowToMap)
		if err != nil {
			t.Fatalf("%v\n%s", err, statement)
		}
		key := fmt.Sprintf("F%d", len(results))
		results[key] = got
		for _, row := range got {
			for column, value := range row {
				if strings.Contains(fmt.Sprint(value), run) || strings.Contains(fmt.Sprint(value), string(repo)) || strings.Contains(fmt.Sprint(value), string(operators)) {
					t.Errorf("%s prints an ID in %s: %v", key, column, value)
				}
			}
		}
	}
	if len(results) != 7 {
		t.Fatalf("%d statements, want F0 to F6", len(results))
	}

	// pick answers one row's values as text, for the columns asked for.
	pick := func(row map[string]any, columns ...string) string {
		var out []string
		for _, c := range columns {
			v, ok := row[c]
			if !ok {
				t.Fatalf("no column %s in %v", c, slices.Sorted(maps.Keys(row)))
			}
			if d, ok := v.(time.Time); ok {
				v = d.Format(time.DateOnly)
			}
			if n, ok := v.(pgtype.Numeric); ok {
				f, err := n.Float64Value()
				if err != nil {
					t.Fatal(err)
				}
				v = fmt.Sprintf("%.1f", f.Float64)
			}
			out = append(out, fmt.Sprint(v))
		}
		return strings.Join(out, " ")
	}
	check := func(key string, want []string, columns ...string) {
		t.Helper()
		var got []string
		for _, row := range results[key] {
			got = append(got, pick(row, columns...))
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s (%s):\n got %q\nwant %q", key, strings.Join(columns, " "), got, want)
		}
	}
	dayOf := func(after time.Duration) string { return signedUp.Add(after).Format(time.DateOnly) }

	check("F1", []string{dayOf(0) + " 2 2 2", dayOf(8*day) + " 1 0 0"}, "day", "accounts", "within_1_day", "within_7_days")
	check("F2", []string{week + " 10 2"}, "sign_up_week", "accounts", "uploaded_within_7_days")
	// The repository whose first upload was the operator's is left out, not
	// counted from someone else's later one.
	check("F3", []string{dayOf(0) + " 1 1"}, "day", "repositories", "within_1_day")
	check("F4", []string{
		week + " 1 signed_up 10 100.0",
		week + " 2 connected_github 0 0.0",
		week + " 3 joined_repository 0 0.0",
		week + " 4 set_up_cxt 0 0.0",
		week + " 5 first_upload 2 20.0",
		week + " 6 came_back 1 10.0",
		week + " 7 started_plan 4 40.0",
	}, "sign_up_week", "step", "name", "accounts", "percent_of_sign_ups")
	// Three of the five that started have reached a payment; one was cancelled
	// in its free month and one is still in it.
	check("F5", []string{week + " 10 7 5 3 30.0"}, "sign_up_week", "accounts", "opened_checkout", "started_plan", "reached_first_payment", "percent_reaching_payment")
	check("F6", []string{
		week + " pro annual 3 3 0 0 0 0 0 0",
		week + " pro monthly 5 5 5 3 3 1 3 1",
	}, "checkout_week", "tier", "billing_interval", "checkouts", "accounts", "started_plan", "with_free_month", "reached_first_payment", "cancelled_since", "running_now", "on_hold_now")
}
