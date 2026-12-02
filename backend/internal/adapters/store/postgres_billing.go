//go:build postgres

package store

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.BillingStore = (*PostgresStore)(nil)
var _ outbound.StorageWriteState = (*PostgresStore)(nil)

// billingManagedPlans are the plans billing may replace on a space: none yet,
// or one billing put there. team and enterprise are the operator's.
var billingManagedPlans = map[string]bool{"": true, "free": true, string(domain.BillingTierBasic): true, string(domain.BillingTierPro): true, string(domain.BillingTierUnlimited): true}

const billingSubscriptionColumns = `provider,subscription_id,account_id,plan_id,tier,billing_interval,quantity,status,current_period_end,promo,activated_at,promo_ends_at,created_at,updated_at`

func scanBillingSubscription(row pgx.Row) (domain.BillingSubscription, error) {
	var s domain.BillingSubscription
	var tier, interval, status string
	err := row.Scan(&s.Provider, &s.SubscriptionID, &s.AccountID, &s.PlanID, &tier, &interval, &s.Quantity, &status, &s.CurrentPeriodEnd, &s.Promo, &s.ActivatedAt, &s.PromoEndsAt, &s.CreatedAt, &s.UpdatedAt)
	s.Tier, s.Interval, s.Status = domain.BillingTier(tier), domain.BillingInterval(interval), domain.BillingStatus(status)
	return s, err
}

func (s *PostgresStore) WithinBilling(ctx context.Context, fn func(context.Context) error) error {
	if prior, ok := ctx.Value(repositoryTxKey{}).(*repositoryTx); ok {
		if prior.owner != s || prior.readOnly {
			return domain.ErrConflict
		}
		return fn(ctx)
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer rollbackPG(tx)
	if err = fn(context.WithValue(ctx, repositoryTxKey{}, &repositoryTx{Tx: tx, owner: s})); err != nil {
		return err
	}
	return storageWriteError(tx.Commit(ctx))
}

func (s *PostgresStore) SaveBillingSubscription(ctx context.Context, sub domain.BillingSubscription) (domain.BillingSubscription, error) {
	if sub.Provider != domain.BillingProviderPayPal || strings.TrimSpace(sub.AccountID) == "" || !sub.Status.Valid() || !sub.Interval.Valid() {
		return domain.BillingSubscription{}, domain.ErrValidation
	}
	if _, ok := domain.BillingTerms(sub.Tier); !ok {
		return domain.BillingSubscription{}, domain.ErrValidation
	}
	now := time.Now().UTC()
	if sub.CreatedAt.IsZero() {
		sub.CreatedAt = now
	}
	if sub.UpdatedAt.IsZero() {
		sub.UpdatedAt = now
	}
	// A stored subscription keeps the account it was created for: a save
	// under another account changes nothing and answers a conflict.
	out, err := scanBillingSubscription(s.db(ctx).QueryRow(ctx, `INSERT INTO billing_subscriptions(`+billingSubscriptionColumns+`)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
		ON CONFLICT (provider,subscription_id) DO UPDATE SET
		  plan_id=excluded.plan_id, tier=excluded.tier, billing_interval=excluded.billing_interval, quantity=excluded.quantity,
		  status=excluded.status, current_period_end=COALESCE(excluded.current_period_end, billing_subscriptions.current_period_end),
		  promo=excluded.promo, activated_at=COALESCE(billing_subscriptions.activated_at, excluded.activated_at),
		  promo_ends_at=COALESCE(billing_subscriptions.promo_ends_at, excluded.promo_ends_at), updated_at=excluded.updated_at
		WHERE billing_subscriptions.account_id=excluded.account_id
		RETURNING `+billingSubscriptionColumns,
		sub.Provider, sub.SubscriptionID, sub.AccountID, sub.PlanID, string(sub.Tier), string(sub.Interval), sub.Quantity, string(sub.Status),
		sub.CurrentPeriodEnd, sub.Promo, sub.ActivatedAt, sub.PromoEndsAt, sub.CreatedAt, sub.UpdatedAt))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.BillingSubscription{}, fmt.Errorf("%w: subscription belongs to another account", domain.ErrConflict)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "billing_subscriptions_one_active" {
		return domain.BillingSubscription{}, domain.ErrSubscriptionExists
	}
	if err != nil {
		return domain.BillingSubscription{}, mapPGConstraint(err)
	}
	return out, nil
}

func (s *PostgresStore) ClearBillingPeriod(ctx context.Context, provider, id string) error {
	tag, err := s.db(ctx).Exec(ctx, `UPDATE billing_subscriptions SET current_period_end=NULL, activated_at=NULL, promo_ends_at=NULL WHERE provider=$1 AND subscription_id=$2 AND status<>'ACTIVE'`, provider, id)
	if err == nil && tag.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	return err
}

func (s *PostgresStore) GetBillingSubscription(ctx context.Context, provider, id string) (domain.BillingSubscription, error) {
	out, err := scanBillingSubscription(s.db(ctx).QueryRow(ctx, `SELECT `+billingSubscriptionColumns+` FROM billing_subscriptions WHERE provider=$1 AND subscription_id=$2`, provider, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return out, domain.ErrNotFound
	}
	return out, err
}

func (s *PostgresStore) queryBillingSubscriptions(ctx context.Context, sql string, args ...any) ([]domain.BillingSubscription, error) {
	rows, err := s.db(ctx).Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.BillingSubscription{}
	for rows.Next() {
		sub, err := scanBillingSubscription(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sub)
	}
	return out, rows.Err()
}

func (s *PostgresStore) ListBillingSubscriptions(ctx context.Context, account string) ([]domain.BillingSubscription, error) {
	return s.queryBillingSubscriptions(ctx, `SELECT `+billingSubscriptionColumns+` FROM billing_subscriptions WHERE account_id=$1 ORDER BY created_at DESC, subscription_id`, account)
}

func (s *PostgresStore) BillingSubscriptionsToRefresh(ctx context.Context, updatedBefore, pendingSince time.Time, limit int) ([]domain.BillingSubscription, error) {
	if limit <= 0 {
		return []domain.BillingSubscription{}, nil
	}
	return s.queryBillingSubscriptions(ctx, `SELECT `+billingSubscriptionColumns+` FROM billing_subscriptions
		WHERE updated_at<$1 AND (status IN ('APPROVED','ACTIVE','SUSPENDED') OR (status='APPROVAL_PENDING' AND created_at>$2))
		ORDER BY updated_at, subscription_id LIMIT $3`, updatedBefore, pendingSince, limit)
}

func (s *PostgresStore) RecordBillingEvent(ctx context.Context, provider, id, kind, resource string) (bool, error) {
	tag, err := s.db(ctx).Exec(ctx, `INSERT INTO billing_events(provider,event_id,event_type,resource_id) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, provider, id, kind, resource)
	if err != nil {
		return false, mapPGConstraint(err)
	}
	return tag.RowsAffected() == 1, nil
}

func (s *PostgresStore) BillingEventRecorded(ctx context.Context, provider, id string) (bool, error) {
	var seen bool
	err := s.db(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM billing_events WHERE provider=$1 AND event_id=$2)`, provider, id).Scan(&seen)
	return seen, err
}

func (s *PostgresStore) PruneBillingEvents(ctx context.Context, before time.Time) (int64, error) {
	tag, err := s.db(ctx).Exec(ctx, `DELETE FROM billing_events WHERE received_at<$1`, before)
	return tag.RowsAffected(), err
}

// An organization is billed to the account that created it, for as long as
// that account is one of its owners. No other owner's plan ever reaches it:
// making a paying account an owner borrows nothing from it and counts nobody
// against its seats, whoever leaves later. An organization whose creator is
// no longer an owner is billed to nobody; it has Free, and its people count
// against Free on their own.
const billingOrganizationOwner = `(SELECT o.created_by FROM organizations o
	JOIN organization_memberships m ON m.organization_id=o.id AND m.user_id=o.created_by AND m.role='owner'
	WHERE o.id=n.organization_id)`

// billingOwnedSpaces selects the spaces billed to an account: its personal
// space and the organizations it is the billing owner of. An empty account
// selects every space.
const billingOwnedSpaces = `SELECT n.id FROM namespaces n
	WHERE $1='' OR (n.kind='user' AND n.user_id=$1)
	   OR (n.kind='organization' AND ` + billingOrganizationOwner + `=$1)`

// billingSpaceOwners pairs each selected space with the account it is
// billed to.
const billingSpaceOwners = `SELECT n.id, n.user_id FROM namespaces n WHERE n.kind='user' AND n.id = ANY($1)
	UNION ALL
	SELECT n.id, ` + billingOrganizationOwner + ` FROM namespaces n WHERE n.kind='organization' AND n.id = ANY($1)
	ORDER BY 1`

type billingOwner struct {
	namespace, user string
}

// billingOwnership reads the billing owners of the given spaces and the
// subscriptions of those owners that can entitle (active, or cancelled with
// time left).
func (s *PostgresStore) billingOwnership(ctx context.Context, spaces []string, now time.Time) ([]billingOwner, map[string][]domain.BillingSubscription, error) {
	rows, err := s.db(ctx).Query(ctx, billingSpaceOwners, spaces)
	if err != nil {
		return nil, nil, err
	}
	var owners []billingOwner
	users := map[string]bool{}
	for rows.Next() {
		var o billingOwner
		var user *string
		if err := rows.Scan(&o.namespace, &user); err != nil {
			rows.Close()
			return nil, nil, err
		}
		if user == nil {
			continue
		}
		o.user = *user
		owners = append(owners, o)
		users[o.user] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	ids := make([]string, 0, len(users))
	for id := range users {
		ids = append(ids, id)
	}
	subs, err := s.queryBillingSubscriptions(ctx, `SELECT `+billingSubscriptionColumns+` FROM billing_subscriptions
		WHERE account_id = ANY($1) AND (status='ACTIVE' OR (status='CANCELLED' AND current_period_end>$2))`, ids, now)
	if err != nil {
		return nil, nil, err
	}
	byAccount := map[string][]domain.BillingSubscription{}
	for _, sub := range subs {
		byAccount[sub.AccountID] = append(byAccount[sub.AccountID], sub)
	}
	return owners, byAccount, nil
}

func (s *PostgresStore) ApplyBillingPolicies(ctx context.Context, account string, now time.Time) (int, error) {
	rows, err := s.db(ctx).Query(ctx, billingOwnedSpaces, account)
	if err != nil {
		return 0, err
	}
	var spaces []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		spaces = append(spaces, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(spaces) == 0 {
		return 0, nil
	}
	owners, subs, err := s.billingOwnership(ctx, spaces, now)
	if err != nil {
		return 0, err
	}
	want := map[string]domain.StoragePolicy{}
	for _, ns := range spaces {
		want[ns] = domain.FreeEntitlement().StoragePolicy()
	}
	held := map[string][]domain.BillingSubscription{}
	for _, o := range owners {
		held[o.namespace] = append(held[o.namespace], subs[o.user]...)
	}
	for ns, list := range held {
		want[ns] = domain.BestEntitlement(list, now).StoragePolicy()
	}
	sort.Strings(spaces)
	changed := 0
	for _, ns := range spaces {
		ok, err := s.putBillingPolicy(ctx, ns, want[ns])
		if err != nil {
			return changed, err
		}
		if ok {
			changed++
		}
	}
	return changed, nil
}

// putBillingPolicy puts a billing plan on one space in its own transaction
// (or the caller's), recording the change in the storage ledger as an
// operator's change is. It changes nothing on a space with the same policy,
// or with a plan the operator provisioned.
func (s *PostgresStore) putBillingPolicy(ctx context.Context, ns string, p domain.StoragePolicy) (bool, error) {
	if err := p.Validate(); err != nil {
		return false, err
	}
	changed := false
	err := s.WithinBilling(ctx, func(ctx context.Context) error {
		db := s.db(ctx)
		if _, err := db.Exec(ctx, `INSERT INTO storage_accounts(namespace_id) VALUES($1) ON CONFLICT DO NOTHING`, ns); err != nil {
			return err
		}
		var plan string
		var included, grace int64
		var payg bool
		var maxBytes *int64
		var graceUntil *time.Time
		if err := db.QueryRow(ctx, `SELECT coalesce(plan,''),included_bytes,payg,max_bytes,grace_bytes,grace_until FROM storage_accounts WHERE namespace_id=$1 FOR UPDATE`, ns).Scan(&plan, &included, &payg, &maxBytes, &grace, &graceUntil); err != nil {
			return err
		}
		if !billingManagedPlans[plan] {
			return nil
		}
		if plan == p.Plan && included == p.IncludedBytes && !payg && maxBytes == nil && grace == 0 && graceUntil == nil {
			return nil
		}
		if _, err := db.Exec(ctx, `UPDATE storage_accounts SET plan=$2,included_bytes=$3,payg=false,max_bytes=NULL,grace_bytes=0,grace_until=NULL,policy_revision=policy_revision+1,changed_at=clock_timestamp() WHERE namespace_id=$1`, ns, p.Plan, p.IncludedBytes); err != nil {
			return mapPGConstraint(err)
		}
		if _, err := db.Exec(ctx, `INSERT INTO storage_usage_ledger(namespace_id,delta_bytes,bytes_after,included_bytes,payg,plan,reason,occurred_at) SELECT namespace_id,0,current_bytes,included_bytes,payg,plan,'policy.billing',changed_at FROM storage_accounts WHERE namespace_id=$1`, ns); err != nil {
			return err
		}
		changed = true
		return nil
	})
	return changed, err
}

const billingSpaceColumns = `n.id, n.slug, n.kind, coalesce(a.plan,''), coalesce(a.current_bytes,0), coalesce(a.included_bytes,0), coalesce(a.payg,false), a.max_bytes, coalesce(a.grace_bytes,0), a.grace_until`

func (s *PostgresStore) queryBillingSpaces(ctx context.Context, sql string, args ...any) ([]domain.BillingSpace, error) {
	rows, err := s.db(ctx).Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := time.Now().UTC()
	out := []domain.BillingSpace{}
	for rows.Next() {
		var space domain.BillingSpace
		var u domain.StorageUsage
		if err := rows.Scan(&space.NamespaceID, &space.Slug, &space.Kind, &u.Policy.Plan, &u.CurrentBytes, &u.Policy.IncludedBytes, &u.Policy.PayAsYouGo, &u.Policy.MaxBytes, &u.Policy.GraceBytes, &u.Policy.GraceUntil); err != nil {
			return nil, err
		}
		u.ProjectState(now)
		space.Plan, space.CurrentBytes, space.State = u.Policy.Plan, u.CurrentBytes, u.State
		if u.Policy.Plan != "" {
			space.LimitBytes = u.Policy.IncludedBytes
			if u.Policy.PayAsYouGo && u.Policy.MaxBytes != nil {
				space.LimitBytes = *u.Policy.MaxBytes
			} else if u.Policy.MaxBytes != nil {
				space.LimitBytes = min(space.LimitBytes, *u.Policy.MaxBytes)
			}
		}
		out = append(out, space)
	}
	return out, rows.Err()
}

func (s *PostgresStore) BillingSpaces(ctx context.Context, account string) ([]domain.BillingSpace, error) {
	if strings.TrimSpace(account) == "" {
		return nil, domain.ErrValidation
	}
	return s.queryBillingSpaces(ctx, `SELECT `+billingSpaceColumns+` FROM namespaces n LEFT JOIN storage_accounts a ON a.namespace_id=n.id
		WHERE n.id IN (`+billingOwnedSpaces+`) ORDER BY n.kind DESC, n.slug`, account)
}

func (s *PostgresStore) BillingSpacesOver(ctx context.Context, bytes int64) ([]domain.BillingSpace, error) {
	return s.queryBillingSpaces(ctx, `SELECT `+billingSpaceColumns+` FROM namespaces n JOIN storage_accounts a ON a.namespace_id=n.id
		WHERE a.current_bytes>$1 ORDER BY a.current_bytes DESC, n.id`, bytes)
}

func (s *PostgresStore) BillingSeatPool(ctx context.Context, ns string, now time.Time) (domain.BillingSeatPool, bool, error) {
	var kind string
	if err := s.db(ctx).QueryRow(ctx, `SELECT kind FROM namespaces WHERE id=$1`, ns).Scan(&kind); errors.Is(err, pgx.ErrNoRows) {
		return domain.BillingSeatPool{}, false, nil
	} else if err != nil {
		return domain.BillingSeatPool{}, false, err
	}
	owners, subs, err := s.billingOwnership(ctx, []string{ns}, now)
	if err != nil {
		return domain.BillingSeatPool{}, false, err
	}
	if len(owners) == 0 {
		// An organization billed to nobody counts on its own, on Free.
		return domain.BillingSeatPool{Namespace: ns, Entitlement: domain.FreeEntitlement()}, true, nil
	}
	account := owners[0].user
	return domain.BillingSeatPool{Account: account, Entitlement: domain.BestEntitlement(subs[account], now)}, true, nil
}

// billingSeatHolders counts write access the way the server grants it
// (domain.EffectiveRepositoryRole), in the spaces billed to the account: a
// repository's creator; a direct member at member or above; in an
// organization every owner, and every member when its default role is member
// or above, whether or not it has a repository yet (so that creating one
// adds nobody); and the members of a team granted member or above. Archived
// repositories count: they can be brought back.
const billingSeatHolders = `WITH owned AS (
	  SELECT n.id AS ns, NULL::text AS org FROM namespaces n WHERE $1<>'' AND n.kind='user' AND n.user_id=$1
	  UNION ALL
	  SELECT n.id, n.organization_id FROM namespaces n WHERE n.kind='organization' AND (($1<>'' AND ` + billingOrganizationOwner + `=$1) OR ($1='' AND n.id=$2))),
	r AS (
	  SELECT w.id, w.owner_id, ow.org FROM repositories w JOIN owned ow ON ow.ns=w.owner_namespace_id
	  UNION SELECT w.id, w.owner_id, NULL FROM repositories w WHERE w.owner_namespace_id IS NULL AND w.owner_id=$1),
	writers AS (
	  SELECT $1::text AS u WHERE $1<>''
	  UNION SELECT owner_id FROM r
	  UNION SELECT m.user_id FROM memberships m JOIN r ON r.id=m.repository_id WHERE m.role IN ('member','maintainer','owner')
	  UNION SELECT om.user_id FROM organization_memberships om LEFT JOIN organization_policies p ON p.organization_id=om.organization_id
	        WHERE om.organization_id IN (SELECT org FROM owned WHERE org IS NOT NULL)
	          AND (om.role='owner' OR coalesce(p.default_repository_role,'') IN ('member','maintainer','owner'))
	  UNION SELECT tm.user_id FROM team_repository_grants g
	        JOIN r ON r.id=g.repository_id AND r.org=g.organization_id
	        JOIN effective_team_memberships tm ON tm.team_id=g.team_id AND tm.organization_id=g.organization_id
	        JOIN organization_memberships om ON om.organization_id=g.organization_id AND om.user_id=tm.user_id
	        WHERE g.role IN ('member','maintainer','owner'))
	SELECT w.u, lower(coalesce(u.email,'')) FROM writers w LEFT JOIN users u ON u.id=w.u`

func (s *PostgresStore) BillingSeatHolders(ctx context.Context, pool domain.BillingSeatPool) (map[string]string, error) {
	if (strings.TrimSpace(pool.Account) == "") == (strings.TrimSpace(pool.Namespace) == "") {
		return nil, domain.ErrValidation
	}
	key := "account:" + pool.Account
	if pool.Account == "" {
		key = "namespace:" + pool.Namespace
	}
	db := s.db(ctx)
	if s.InTransaction(ctx) {
		if _, err := db.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('cxt-billing-seats:'||$1,0))`, key); err != nil {
			return nil, err
		}
	}
	rows, err := db.Query(ctx, billingSeatHolders, pool.Account, pool.Namespace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, email string
		if err := rows.Scan(&id, &email); err != nil {
			return nil, err
		}
		out[id] = email
	}
	return out, rows.Err()
}

func (s *PostgresStore) StorageWriteState(ctx context.Context, repo domain.ContentHash) (domain.StorageUsage, bool, error) {
	var u domain.StorageUsage
	err := s.db(ctx).QueryRow(ctx, `SELECT a.namespace_id, coalesce(a.plan,''), a.included_bytes, a.payg, a.max_bytes, a.grace_bytes, a.grace_until, a.current_bytes
		FROM repos r JOIN repositories w ON w.id=r.repository_id JOIN storage_accounts a ON a.namespace_id=w.owner_namespace_id WHERE r.id=$1`, string(repo)).
		Scan(&u.NamespaceID, &u.Policy.Plan, &u.Policy.IncludedBytes, &u.Policy.PayAsYouGo, &u.Policy.MaxBytes, &u.Policy.GraceBytes, &u.Policy.GraceUntil, &u.CurrentBytes)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, false, nil
	}
	if err != nil {
		return u, false, err
	}
	u.ProjectState(time.Now().UTC())
	return u, true, nil
}
