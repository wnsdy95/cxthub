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
var billingManagedPlans = map[string]bool{"": true, "free": true, string(domain.BillingTierBasic): true, string(domain.BillingTierPro): true, domain.StoragePlanEnterprisePool: true}

const billingSubscriptionColumns = `provider,subscription_id,subject_kind,subject_id,created_by,plan_id,tier,billing_interval,quantity,status,current_period_end,promo,activated_at,shortfall_due_at,created_at,updated_at`

func scanBillingSubscription(row pgx.Row) (domain.BillingSubscription, error) {
	var s domain.BillingSubscription
	var kind, tier, interval, status string
	err := row.Scan(&s.Provider, &s.SubscriptionID, &kind, &s.Subject.ID, &s.CreatedBy, &s.PlanID, &tier, &interval, &s.Quantity, &status,
		&s.CurrentPeriodEnd, &s.Promo, &s.ActivatedAt, &s.ShortfallDueAt, &s.CreatedAt, &s.UpdatedAt)
	s.Subject.Kind, s.Tier, s.Interval, s.Status = domain.BillingSubjectKind(kind), domain.BillingTier(tier), domain.BillingInterval(interval), domain.BillingStatus(status)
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
	if (sub.Provider != domain.BillingProviderPayPal && sub.Provider != domain.BillingProviderOperator) || !sub.Subject.Valid() || strings.TrimSpace(sub.CreatedBy) == "" || !sub.Status.Valid() || !sub.Interval.Valid() {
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
	// A stored subscription keeps its subject and its buyer: a save under
	// another subject changes nothing and answers a conflict.
	out, err := scanBillingSubscription(s.db(ctx).QueryRow(ctx, `INSERT INTO billing_subscriptions(`+billingSubscriptionColumns+`)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
		ON CONFLICT (provider,subscription_id) DO UPDATE SET
		  plan_id=excluded.plan_id, tier=excluded.tier, billing_interval=excluded.billing_interval, quantity=excluded.quantity,
		  status=excluded.status, current_period_end=COALESCE(excluded.current_period_end, billing_subscriptions.current_period_end),
		  promo=excluded.promo, activated_at=COALESCE(billing_subscriptions.activated_at, excluded.activated_at),
		  shortfall_due_at=COALESCE(billing_subscriptions.shortfall_due_at, excluded.shortfall_due_at), updated_at=excluded.updated_at
		WHERE billing_subscriptions.subject_kind=excluded.subject_kind AND billing_subscriptions.subject_id=excluded.subject_id
		RETURNING `+billingSubscriptionColumns,
		sub.Provider, sub.SubscriptionID, string(sub.Subject.Kind), sub.Subject.ID, sub.CreatedBy, sub.PlanID, string(sub.Tier), string(sub.Interval), sub.Quantity, string(sub.Status),
		sub.CurrentPeriodEnd, sub.Promo, sub.ActivatedAt, sub.ShortfallDueAt, sub.CreatedAt, sub.UpdatedAt))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.BillingSubscription{}, fmt.Errorf("%w: subscription belongs to another space", domain.ErrConflict)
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
	tag, err := s.db(ctx).Exec(ctx, `UPDATE billing_subscriptions SET current_period_end=NULL, activated_at=NULL WHERE provider=$1 AND subscription_id=$2 AND status<>'ACTIVE'`, provider, id)
	if err == nil && tag.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	return err
}

func (s *PostgresStore) SetBillingShortfall(ctx context.Context, provider, id string, due *time.Time) error {
	tag, err := s.db(ctx).Exec(ctx, `UPDATE billing_subscriptions SET shortfall_due_at=$3 WHERE provider=$1 AND subscription_id=$2`, provider, id, due)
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

func (s *PostgresStore) ListBillingSubscriptions(ctx context.Context, subject domain.BillingSubject) ([]domain.BillingSubscription, error) {
	return s.queryBillingSubscriptions(ctx, `SELECT `+billingSubscriptionColumns+` FROM billing_subscriptions WHERE subject_kind=$1 AND subject_id=$2 ORDER BY created_at DESC, subscription_id`, string(subject.Kind), subject.ID)
}

func (s *PostgresStore) BillingSubscriptionsToRefresh(ctx context.Context, updatedBefore, pendingSince time.Time, limit int) ([]domain.BillingSubscription, error) {
	if limit <= 0 {
		return []domain.BillingSubscription{}, nil
	}
	return s.queryBillingSubscriptions(ctx, `SELECT `+billingSubscriptionColumns+` FROM billing_subscriptions
		WHERE provider='paypal' AND updated_at<$1 AND (status IN ('APPROVED','ACTIVE','SUSPENDED') OR (status='APPROVAL_PENDING' AND created_at>$2))
		ORDER BY updated_at, subscription_id LIMIT $3`, updatedBefore, pendingSince, limit)
}

func (s *PostgresStore) ActiveEnterpriseSubscriptions(ctx context.Context) ([]domain.BillingSubscription, error) {
	return s.queryBillingSubscriptions(ctx, `SELECT `+billingSubscriptionColumns+` FROM billing_subscriptions
		WHERE provider='paypal' AND tier='enterprise' AND subject_kind='enterprise' AND status='ACTIVE' ORDER BY subscription_id`)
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

func (s *PostgresStore) BillingStartedAt(ctx context.Context, now time.Time) (time.Time, error) {
	var at time.Time
	err := s.db(ctx).QueryRow(ctx, `WITH stored AS (INSERT INTO billing_state(key,value) VALUES('started_at',$1) ON CONFLICT (key) DO NOTHING RETURNING value)
		SELECT value FROM stored UNION ALL SELECT value FROM billing_state WHERE key='started_at' LIMIT 1`, now).Scan(&at)
	return at, err
}

// billingEntitlingSubscriptions reads the subscriptions that can entitle at
// now (active, or cancelled with paid time left), by subject.
func (s *PostgresStore) billingEntitlingSubscriptions(ctx context.Context, now time.Time) (map[domain.BillingSubject][]domain.BillingSubscription, error) {
	subs, err := s.queryBillingSubscriptions(ctx, `SELECT `+billingSubscriptionColumns+` FROM billing_subscriptions
		WHERE status='ACTIVE' OR (status='CANCELLED' AND current_period_end>$1)`, now)
	if err != nil {
		return nil, err
	}
	out := map[domain.BillingSubject][]domain.BillingSubscription{}
	for _, sub := range subs {
		out[sub.Subject] = append(out[sub.Subject], sub)
	}
	return out, nil
}

type billingSpaceRow struct {
	namespace  string
	enterprise string
}

func (s *PostgresStore) ApplyBillingPolicies(ctx context.Context, subject *domain.BillingSubject, now time.Time) (int, error) {
	// The spaces in scope, each with the enterprise of its organization.
	query := `SELECT n.id, coalesce(eo.enterprise_id,'') FROM namespaces n
		LEFT JOIN enterprise_organizations eo ON n.kind='organization' AND eo.organization_id=n.organization_id`
	var args []any
	switch {
	case subject == nil:
	case subject.Kind == domain.BillingSubjectNamespace:
		query += ` WHERE n.id=$1`
		args = append(args, subject.ID)
	case subject.Kind == domain.BillingSubjectEnterprise:
		query += ` WHERE eo.enterprise_id=$1`
		args = append(args, subject.ID)
	case subject.Kind == domain.BillingSubjectRepository:
		// A repository's plan is not a policy of its space: storage is not
		// counted by repository yet.
		return 0, nil
	default:
		return 0, domain.ErrValidation
	}
	rows, err := s.db(ctx).Query(ctx, query+` ORDER BY n.id`, args...)
	if err != nil {
		return 0, err
	}
	var spaces []billingSpaceRow
	for rows.Next() {
		var r billingSpaceRow
		if err := rows.Scan(&r.namespace, &r.enterprise); err != nil {
			rows.Close()
			return 0, err
		}
		spaces = append(spaces, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(spaces) == 0 {
		return 0, nil
	}
	subs, err := s.billingEntitlingSubscriptions(ctx, now)
	if err != nil {
		return 0, err
	}
	changed := 0
	for _, space := range spaces {
		ok, err := s.putBillingPolicy(ctx, space.namespace, billingPolicyFor(space, subs, now))
		if err != nil {
			return changed, err
		}
		if ok {
			changed++
		}
	}
	return changed, nil
}

// billingPolicyFor decides a space's storage policy: the pool of its
// enterprise while the enterprise is on Enterprise, else its own plan.
func billingPolicyFor(space billingSpaceRow, subs map[domain.BillingSubject][]domain.BillingSubscription, now time.Time) domain.StoragePolicy {
	if space.enterprise != "" {
		e := domain.BestEntitlement(subs[domain.BillingSubject{Kind: domain.BillingSubjectEnterprise, ID: space.enterprise}], now)
		if e.Tier == domain.BillingTierEnterprise {
			return e.StoragePolicy()
		}
	}
	return domain.BestEntitlement(subs[domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: space.namespace}], now).StoragePolicy()
}

// putBillingPolicy puts a billing plan on one space in its own transaction
// (or the caller's), recording the change in the storage ledger as an
// operator's change is. It changes nothing on a space with the same policy,
// or with a plan the operator provisioned.
func (s *PostgresStore) putBillingPolicy(ctx context.Context, ns string, p domain.StoragePolicy) (bool, error) {
	// An empty plan is measurement only: no limit for the space.
	if p.Plan != "" || p.IncludedBytes != 0 {
		if err := p.Validate(); err != nil {
			return false, err
		}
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
		if _, err := db.Exec(ctx, `UPDATE storage_accounts SET plan=NULLIF($2,''),included_bytes=$3,payg=false,max_bytes=NULL,grace_bytes=0,grace_until=NULL,policy_revision=policy_revision+1,changed_at=clock_timestamp() WHERE namespace_id=$1`, ns, p.Plan, p.IncludedBytes); err != nil {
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

// billingManaged selects the subjects an account manages: its personal
// space, the organizations it owns, the repositories of both (Basic is
// managed by the owners of the repository's space), and the enterprises it
// owns. The last column is a repository's space.
const billingManaged = `WITH spaces AS (
	  SELECT n.id, 'user' AS kind, n.slug, coalesce(nullif(u.name,''), n.slug) AS name FROM namespaces n JOIN users u ON u.id=n.user_id WHERE n.kind='user' AND n.user_id=$1
	  UNION ALL
	  SELECT n.id, 'organization', n.slug, o.name FROM organization_memberships m JOIN organizations o ON o.id=m.organization_id JOIN namespaces n ON n.id=o.namespace_id
	  WHERE m.user_id=$1 AND m.role='owner')
	SELECT 'namespace', sp.id, sp.kind, sp.slug, sp.name, '' FROM spaces sp
	UNION ALL
	SELECT 'repository', r.id, 'repository', sp.slug||'/'||r.slug, r.name, sp.id FROM repositories r JOIN spaces sp ON sp.id=r.owner_namespace_id
	UNION ALL
	SELECT 'enterprise', e.id, 'enterprise', e.slug, coalesce(e.record->>'name', e.slug), '' FROM enterprise_memberships em JOIN enterprises e ON e.id=em.enterprise_id
	WHERE em.user_id=$1 AND em.role='owner'`

func (s *PostgresStore) BillingManagedSubjects(ctx context.Context, account string) ([]outbound.BillingSubjectInfo, error) {
	if strings.TrimSpace(account) == "" {
		return nil, domain.ErrValidation
	}
	rows, err := s.db(ctx).Query(ctx, billingManaged+` ORDER BY 4`, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var spaces, repositories []outbound.BillingSubjectInfo
	for rows.Next() {
		var info outbound.BillingSubjectInfo
		var kind, parent string
		if err := rows.Scan(&kind, &info.Subject.ID, &info.Kind, &info.Slug, &info.Name, &parent); err != nil {
			return nil, err
		}
		info.Subject.Kind = domain.BillingSubjectKind(kind)
		if parent != "" {
			info.Parent = &domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: parent}
			repositories = append(repositories, info)
			continue
		}
		spaces = append(spaces, info)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Each space is followed by its repositories: the personal space first,
	// then the organizations, then the enterprises.
	sort.SliceStable(spaces, func(i, j int) bool { return billingKindOrder(spaces[i].Kind) < billingKindOrder(spaces[j].Kind) })
	out := []outbound.BillingSubjectInfo{}
	for _, space := range spaces {
		out = append(out, space)
		for _, r := range repositories {
			if r.Parent.ID == space.Subject.ID {
				out = append(out, r)
			}
		}
	}
	return out, nil
}

func (s *PostgresStore) BillingFindSubject(ctx context.Context, kind domain.BillingSubjectKind, slug string) (outbound.BillingSubjectInfo, error) {
	info := outbound.BillingSubjectInfo{Subject: domain.BillingSubject{Kind: kind}}
	var err error
	switch kind {
	case domain.BillingSubjectNamespace:
		err = s.db(ctx).QueryRow(ctx, `SELECT n.id, n.kind, n.slug, coalesce(nullif(u.name,''), o.name, n.slug) FROM namespaces n
			LEFT JOIN users u ON n.kind='user' AND u.id=n.user_id LEFT JOIN organizations o ON n.kind<>'user' AND o.namespace_id=n.id
			WHERE lower(n.slug)=lower($1)`, slug).Scan(&info.Subject.ID, &info.Kind, &info.Slug, &info.Name)
	case domain.BillingSubjectEnterprise:
		info.Kind = "enterprise"
		err = s.db(ctx).QueryRow(ctx, `SELECT e.id, e.slug, coalesce(e.record->>'name', e.slug) FROM enterprises e WHERE lower(e.slug)=lower($1)`, slug).Scan(&info.Subject.ID, &info.Slug, &info.Name)
	case domain.BillingSubjectRepository:
		owner, name, ok := strings.Cut(slug, "/")
		if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
			return outbound.BillingSubjectInfo{}, domain.ErrNotFound
		}
		info.Kind = "repository"
		var parent string
		err = s.db(ctx).QueryRow(ctx, `SELECT r.id, n.slug||'/'||r.slug, r.name, n.id FROM repositories r JOIN namespaces n ON n.id=r.owner_namespace_id
			WHERE lower(n.slug)=lower($1) AND lower(r.slug)=lower($2)`, owner, name).Scan(&info.Subject.ID, &info.Slug, &info.Name, &parent)
		info.Parent = &domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: parent}
	default:
		return outbound.BillingSubjectInfo{}, domain.ErrValidation
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return outbound.BillingSubjectInfo{}, domain.ErrNotFound
	}
	return info, err
}

func (s *PostgresStore) BillingDescribeSubject(ctx context.Context, subject domain.BillingSubject) (outbound.BillingSubjectInfo, error) {
	info := outbound.BillingSubjectInfo{Subject: subject}
	var err error
	switch subject.Kind {
	case domain.BillingSubjectNamespace:
		err = s.db(ctx).QueryRow(ctx, `SELECT n.kind, n.slug, coalesce(nullif(u.name,''), o.name, n.slug) FROM namespaces n
			LEFT JOIN users u ON n.kind='user' AND u.id=n.user_id LEFT JOIN organizations o ON n.kind<>'user' AND o.namespace_id=n.id
			WHERE n.id=$1`, subject.ID).Scan(&info.Kind, &info.Slug, &info.Name)
	case domain.BillingSubjectEnterprise:
		info.Kind = "enterprise"
		err = s.db(ctx).QueryRow(ctx, `SELECT e.slug, coalesce(e.record->>'name', e.slug) FROM enterprises e WHERE e.id=$1`, subject.ID).Scan(&info.Slug, &info.Name)
	case domain.BillingSubjectRepository:
		info.Kind = "repository"
		var parent string
		err = s.db(ctx).QueryRow(ctx, `SELECT n.slug||'/'||r.slug, r.name, n.id FROM repositories r JOIN namespaces n ON n.id=r.owner_namespace_id WHERE r.id=$1`, subject.ID).Scan(&info.Slug, &info.Name, &parent)
		info.Parent = &domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: parent}
	default:
		return outbound.BillingSubjectInfo{}, domain.ErrValidation
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return outbound.BillingSubjectInfo{}, domain.ErrNotFound
	}
	return info, err
}

func (s *PostgresStore) BillingCoveredBy(ctx context.Context, subject domain.BillingSubject, now time.Time) (domain.BillingTier, error) {
	var ns, enterprise string
	var err error
	switch subject.Kind {
	case domain.BillingSubjectRepository:
		err = s.db(ctx).QueryRow(ctx, `SELECT r.owner_namespace_id, coalesce(eo.enterprise_id,'') FROM repositories r JOIN namespaces n ON n.id=r.owner_namespace_id
			LEFT JOIN enterprise_organizations eo ON n.kind='organization' AND eo.organization_id=n.organization_id WHERE r.id=$1`, subject.ID).Scan(&ns, &enterprise)
	case domain.BillingSubjectNamespace:
		err = s.db(ctx).QueryRow(ctx, `SELECT n.id, coalesce(eo.enterprise_id,'') FROM namespaces n
			LEFT JOIN enterprise_organizations eo ON n.kind='organization' AND eo.organization_id=n.organization_id WHERE n.id=$1`, subject.ID).Scan(&ns, &enterprise)
	default:
		return "", nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return "", domain.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if enterprise != "" {
		subs, err := s.ListBillingSubscriptions(ctx, domain.BillingSubject{Kind: domain.BillingSubjectEnterprise, ID: enterprise})
		if err != nil {
			return "", err
		}
		if domain.BestEntitlement(subs, now).Tier == domain.BillingTierEnterprise {
			return domain.BillingTierEnterprise, nil
		}
	}
	if subject.Kind == domain.BillingSubjectRepository {
		subs, err := s.ListBillingSubscriptions(ctx, domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: ns})
		if err != nil {
			return "", err
		}
		if domain.BestEntitlement(subs, now).Tier == domain.BillingTierPro {
			return domain.BillingTierPro, nil
		}
	}
	return "", nil
}

func billingKindOrder(kind string) int {
	switch kind {
	case "user":
		return 0
	case "organization":
		return 1
	}
	return 2
}

func (s *PostgresStore) BillingCanManage(ctx context.Context, account string, subject domain.BillingSubject) (bool, error) {
	var ok bool
	err := s.db(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM (`+billingManaged+`) m(kind,id,space_kind,slug,name,parent) WHERE m.kind=$2 AND m.id=$3)`, account, string(subject.Kind), subject.ID).Scan(&ok)
	return ok, err
}

// billingStorageTotal reads storage accounts and projects the state of their
// total against the cap of their (shared) plan.
func billingStorageTotal(rows pgx.Rows) (domain.BillingStorage, error) {
	defer rows.Close()
	var total domain.StorageUsage
	seen := false
	for rows.Next() {
		var u domain.StorageUsage
		if err := rows.Scan(&u.Policy.Plan, &u.CurrentBytes, &u.Policy.IncludedBytes, &u.Policy.PayAsYouGo, &u.Policy.MaxBytes, &u.Policy.GraceBytes, &u.Policy.GraceUntil); err != nil {
			return domain.BillingStorage{}, err
		}
		if !seen {
			total.Policy = u.Policy
			seen = true
		}
		total.CurrentBytes += u.CurrentBytes
	}
	if err := rows.Err(); err != nil {
		return domain.BillingStorage{}, err
	}
	total.ProjectState(time.Now().UTC())
	out := domain.BillingStorage{Plan: total.Policy.Plan, CurrentBytes: total.CurrentBytes, State: total.State}
	if total.Policy.Plan != "" {
		out.LimitBytes = total.Policy.IncludedBytes
		if total.Policy.MaxBytes != nil && total.Policy.PayAsYouGo {
			out.LimitBytes = *total.Policy.MaxBytes
		} else if total.Policy.MaxBytes != nil {
			out.LimitBytes = min(out.LimitBytes, *total.Policy.MaxBytes)
		}
	}
	return out, nil
}

const billingStorageColumns = `coalesce(a.plan,''), coalesce(a.current_bytes,0), coalesce(a.included_bytes,0), coalesce(a.payg,false), a.max_bytes, coalesce(a.grace_bytes,0), a.grace_until`

// billingEnterpriseSpaces selects the organization spaces of an enterprise.
const billingEnterpriseSpaces = `SELECT n.id FROM enterprise_organizations eo JOIN organizations o ON o.id=eo.organization_id
	JOIN namespaces n ON n.id=o.namespace_id AND n.kind='organization' WHERE eo.enterprise_id=$1`

func (s *PostgresStore) BillingSubjectStorage(ctx context.Context, subject domain.BillingSubject) (domain.BillingStorage, error) {
	switch subject.Kind {
	case domain.BillingSubjectNamespace:
		rows, err := s.db(ctx).Query(ctx, `SELECT `+billingStorageColumns+` FROM namespaces n LEFT JOIN storage_accounts a ON a.namespace_id=n.id WHERE n.id=$1`, subject.ID)
		if err != nil {
			return domain.BillingStorage{}, err
		}
		return billingStorageTotal(rows)
	case domain.BillingSubjectEnterprise:
		rows, err := s.db(ctx).Query(ctx, `SELECT `+billingStorageColumns+` FROM storage_accounts a WHERE a.namespace_id IN (`+billingEnterpriseSpaces+`)`, subject.ID)
		if err != nil {
			return domain.BillingStorage{}, err
		}
		return billingStorageTotal(rows)
	case domain.BillingSubjectRepository:
		// Storage is not counted by repository yet.
		return domain.BillingStorage{State: "metering"}, nil
	}
	return domain.BillingStorage{}, domain.ErrValidation
}

// billingPeople counts write access the way the server grants it
// (domain.EffectiveRepositoryRole) in an enterprise's organizations: a
// repository's creator; a direct member at member or above; every owner of
// the organization, and every member when its default role is member or
// above; and the members of a team granted member or above.
const billingPeople = `WITH orgs AS (SELECT eo.organization_id AS org, o.namespace_id AS ns FROM enterprise_organizations eo JOIN organizations o ON o.id=eo.organization_id WHERE eo.enterprise_id=$1),
	r AS (SELECT w.id, w.owner_id, orgs.org FROM repositories w JOIN orgs ON orgs.ns=w.owner_namespace_id),
	writers AS (
	  SELECT owner_id AS u FROM r
	  UNION SELECT m.user_id FROM memberships m JOIN r ON r.id=m.repository_id WHERE m.role IN ('member','maintainer','owner')
	  UNION SELECT om.user_id FROM organization_memberships om LEFT JOIN organization_policies p ON p.organization_id=om.organization_id
	        WHERE om.organization_id IN (SELECT org FROM orgs) AND (om.role='owner' OR coalesce(p.default_repository_role,'') IN ('member','maintainer','owner'))
	  UNION SELECT tm.user_id FROM team_repository_grants g
	        JOIN r ON r.id=g.repository_id AND r.org=g.organization_id
	        JOIN effective_team_memberships tm ON tm.team_id=g.team_id AND tm.organization_id=g.organization_id
	        JOIN organization_memberships om ON om.organization_id=g.organization_id AND om.user_id=tm.user_id
	        WHERE g.role IN ('member','maintainer','owner'))
	SELECT count(*) FROM writers`

func (s *PostgresStore) BillingEnterprisePeople(ctx context.Context, enterprise string) (int, error) {
	var n int
	err := s.db(ctx).QueryRow(ctx, billingPeople, enterprise).Scan(&n)
	return n, err
}

func (s *PostgresStore) BillingEnterpriseCreatedAt(ctx context.Context, enterprise string) (time.Time, error) {
	var raw string
	err := s.db(ctx).QueryRow(ctx, `SELECT coalesce(record->>'created_at','') FROM enterprises WHERE id=$1`, enterprise).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, domain.ErrNotFound
	}
	if err != nil {
		return time.Time{}, err
	}
	at, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: enterprise has no creation time", domain.ErrIntegrity)
	}
	return at, nil
}

func (s *PostgresStore) BillingOperatorAlerts(ctx context.Context, now time.Time) ([]outbound.BillingAlert, error) {
	subs, err := s.billingEntitlingSubscriptions(ctx, now)
	if err != nil {
		return nil, err
	}
	entitled := func(subject domain.BillingSubject) domain.BillingEntitlement {
		return domain.BestEntitlement(subs[subject], now)
	}
	var out []outbound.BillingAlert
	// Spaces without a paid plan: neither Pro of their own nor in an
	// enterprise on Enterprise.
	rows, err := s.db(ctx).Query(ctx, `SELECT n.id, n.slug, a.current_bytes, coalesce(eo.enterprise_id,'') FROM namespaces n JOIN storage_accounts a ON a.namespace_id=n.id
		LEFT JOIN enterprise_organizations eo ON n.kind='organization' AND eo.organization_id=n.organization_id
		WHERE a.current_bytes>$1 ORDER BY a.current_bytes DESC, n.id`, domain.FreeSpaceAlertBytes)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a outbound.BillingAlert
		var enterprise string
		if err := rows.Scan(&a.Subject.ID, &a.Slug, &a.CurrentBytes, &enterprise); err != nil {
			rows.Close()
			return nil, err
		}
		a.Subject.Kind, a.AlertBytes = domain.BillingSubjectNamespace, domain.FreeSpaceAlertBytes
		if entitled(a.Subject).Tier != domain.BillingTierFree || (enterprise != "" && entitled(domain.BillingSubject{Kind: domain.BillingSubjectEnterprise, ID: enterprise}).Tier == domain.BillingTierEnterprise) {
			continue
		}
		out = append(out, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Enterprises on Enterprise past their bundles' alert size.
	rows, err = s.db(ctx).Query(ctx, `SELECT e.id, e.slug, coalesce(sum(a.current_bytes),0) FROM enterprises e
		JOIN enterprise_organizations eo ON eo.enterprise_id=e.id JOIN organizations o ON o.id=eo.organization_id
		JOIN storage_accounts a ON a.namespace_id=o.namespace_id GROUP BY e.id, e.slug ORDER BY 3 DESC, e.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a outbound.BillingAlert
		if err := rows.Scan(&a.Subject.ID, &a.Slug, &a.CurrentBytes); err != nil {
			return nil, err
		}
		a.Subject.Kind = domain.BillingSubjectEnterprise
		e := entitled(a.Subject)
		if e.Tier != domain.BillingTierEnterprise {
			continue
		}
		a.AlertBytes = int64(e.Quantity) * domain.EnterpriseAlertBytesPerBundle
		if a.CurrentBytes > a.AlertBytes {
			out = append(out, a)
		}
	}
	return out, rows.Err()
}

// StorageWriteState answers the storage of the space that owns a
// repository.
func (s *PostgresStore) StorageWriteState(ctx context.Context, repo domain.ContentHash) (domain.StorageUsage, bool, error) {
	var u domain.StorageUsage
	err := s.db(ctx).QueryRow(ctx, `SELECT a.namespace_id, coalesce(a.plan,''), a.included_bytes, a.payg, a.max_bytes, a.grace_bytes, a.grace_until, a.current_bytes
		FROM repos r JOIN repositories w ON w.id=r.repository_id JOIN storage_accounts a ON a.namespace_id=w.owner_namespace_id
		WHERE r.id=$1`, string(repo)).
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
