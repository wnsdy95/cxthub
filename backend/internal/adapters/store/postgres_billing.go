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

const billingSubscriptionColumns = `provider,subscription_id,subject_kind,subject_id,created_by,plan_id,tier,billing_interval,quantity,status,current_period_end,promo,activated_at,shortfall_due_at,created_at,updated_at,ended_at,payer_id,paypal_env`

func scanBillingSubscription(row pgx.Row) (domain.BillingSubscription, error) {
	var s domain.BillingSubscription
	var kind, tier, interval, status string
	var payer, env *string
	err := row.Scan(&s.Provider, &s.SubscriptionID, &kind, &s.Subject.ID, &s.CreatedBy, &s.PlanID, &tier, &interval, &s.Quantity, &status,
		&s.CurrentPeriodEnd, &s.Promo, &s.ActivatedAt, &s.ShortfallDueAt, &s.CreatedAt, &s.UpdatedAt, &s.EndedAt, &payer, &env)
	if env != nil {
		s.Environment = *env
	}
	if payer != nil {
		s.PayerID = *payer
	}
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
	// A subscription that is not active and was never activated holds no
	// paid period, whatever the provider says its next billing would be: a
	// subscription refused at activation, then cancelled, must not entitle
	// until that date.
	if sub.Status != domain.BillingActive && sub.ActivatedAt == nil {
		sub.CurrentPeriodEnd = nil
	}
	// A stored subscription keeps its subject and its buyer: a save under
	// another subject changes nothing and answers a conflict.
	out, err := scanBillingSubscription(s.db(ctx).QueryRow(ctx, `INSERT INTO billing_subscriptions(`+billingSubscriptionColumns+`)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,NULLIF($18,''),NULLIF($19,''))
		ON CONFLICT (provider,subscription_id) DO UPDATE SET
		  plan_id=excluded.plan_id, tier=excluded.tier, billing_interval=excluded.billing_interval, quantity=excluded.quantity,
		  status=excluded.status,
		  current_period_end=CASE WHEN excluded.status<>'ACTIVE' AND billing_subscriptions.activated_at IS NULL AND excluded.activated_at IS NULL THEN NULL
		    ELSE COALESCE(excluded.current_period_end, billing_subscriptions.current_period_end) END,
		  promo=excluded.promo, activated_at=COALESCE(billing_subscriptions.activated_at, excluded.activated_at),
		  shortfall_due_at=COALESCE(billing_subscriptions.shortfall_due_at, excluded.shortfall_due_at), updated_at=excluded.updated_at,
		  ended_at=COALESCE(billing_subscriptions.ended_at, excluded.ended_at),
		  payer_id=COALESCE(billing_subscriptions.payer_id, excluded.payer_id),
		  paypal_env=COALESCE(billing_subscriptions.paypal_env, excluded.paypal_env)
		WHERE billing_subscriptions.subject_kind=excluded.subject_kind AND billing_subscriptions.subject_id=excluded.subject_id
		RETURNING `+billingSubscriptionColumns,
		sub.Provider, sub.SubscriptionID, string(sub.Subject.Kind), sub.Subject.ID, sub.CreatedBy, sub.PlanID, string(sub.Tier), string(sub.Interval), sub.Quantity, string(sub.Status),
		sub.CurrentPeriodEnd, sub.Promo, sub.ActivatedAt, sub.ShortfallDueAt, sub.CreatedAt, sub.UpdatedAt, sub.EndedAt, sub.PayerID, sub.Environment))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.BillingSubscription{}, fmt.Errorf("%w: subscription belongs to another space", domain.ErrConflict)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "billing_subscriptions_promo_payer" {
		return domain.BillingSubscription{}, domain.ErrPromotionPayerUsed
	}
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "billing_subscriptions_one_active" {
		return domain.BillingSubscription{}, domain.ErrSubscriptionExists
	}
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && (pgErr.ConstraintName == "billing_subscriptions_one_trial_per_subject" || pgErr.ConstraintName == "billing_subscriptions_one_trial_per_account") {
		return domain.BillingSubscription{}, domain.ErrTrialUsed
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

// SandboxSubscriptionsToEnd answers the PayPal subscriptions recorded as
// made in the sandbox that would still entitle or renew at now.
func (s *PostgresStore) SandboxSubscriptionsToEnd(ctx context.Context, now time.Time) ([]domain.BillingSubscription, error) {
	return s.queryBillingSubscriptions(ctx, `SELECT `+billingSubscriptionColumns+` FROM billing_subscriptions
		WHERE provider='paypal' AND paypal_env='sandbox' AND ended_at IS NULL
		  AND (status IN ('ACTIVE','SUSPENDED','APPROVED') OR (status='CANCELLED' AND current_period_end>$1))
		ORDER BY subscription_id`, now)
}

// EndSandboxSubscription ends a subscription recorded as made in the
// sandbox at now; it answers false when it is not one, or already ended.
func (s *PostgresStore) EndSandboxSubscription(ctx context.Context, provider, id string, now time.Time) (bool, error) {
	tag, err := s.db(ctx).Exec(ctx, `UPDATE billing_subscriptions SET ended_at=$3
		WHERE provider=$1 AND subscription_id=$2 AND paypal_env='sandbox' AND ended_at IS NULL`, provider, id, now)
	return tag.RowsAffected() == 1, err
}

// TouchBillingSubscription records that a subscription was read at, as a
// read that found nothing to change does, so that the refresh goes on to
// the others.
func (s *PostgresStore) TouchBillingSubscription(ctx context.Context, provider, id string, at time.Time) error {
	_, err := s.db(ctx).Exec(ctx, `UPDATE billing_subscriptions SET updated_at=$3 WHERE provider=$1 AND subscription_id=$2`, provider, id, at)
	return err
}

func (s *PostgresStore) BillingSubscriptionsToRefresh(ctx context.Context, updatedBefore, pendingSince time.Time, limit int) ([]domain.BillingSubscription, error) {
	if limit <= 0 {
		return []domain.BillingSubscription{}, nil
	}
	return s.queryBillingSubscriptions(ctx, `SELECT `+billingSubscriptionColumns+` FROM billing_subscriptions
		WHERE provider='paypal' AND updated_at<$1 AND (status IN ('APPROVED','ACTIVE','SUSPENDED') OR (status='APPROVAL_PENDING' AND created_at>$2))
		ORDER BY updated_at, subscription_id LIMIT $3`, updatedBefore, pendingSince, limit)
}

func (s *PostgresStore) ActiveCountedSubscriptions(ctx context.Context) ([]domain.BillingSubscription, error) {
	return s.queryBillingSubscriptions(ctx, `SELECT `+billingSubscriptionColumns+` FROM billing_subscriptions
		WHERE provider='paypal' AND status='ACTIVE'
		  AND ((tier='basic' AND subject_kind='repository') OR (tier='pro' AND subject_kind='namespace') OR (tier='enterprise' AND subject_kind='enterprise'))
		ORDER BY subscription_id`)
}

func (s *PostgresStore) BillingPromotionUsedByPayer(ctx context.Context, payerID, except, environment string) (bool, error) {
	if payerID == "" {
		return false, nil
	}
	var used bool
	err := s.db(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM billing_subscriptions
		WHERE provider='paypal' AND payer_id=$1 AND subscription_id<>$2 AND promo AND activated_at IS NOT NULL
		  AND ($3<>'live' OR paypal_env IS DISTINCT FROM 'sandbox'))`, payerID, except, environment).Scan(&used)
	return used, err
}

func (s *PostgresStore) BillingPromotionUsed(ctx context.Context, account, except, environment string) (bool, error) {
	var used bool
	err := s.db(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM billing_subscriptions
		WHERE provider='paypal' AND created_by=$1 AND subscription_id<>$2 AND promo AND activated_at IS NOT NULL
		  AND ($3<>'live' OR paypal_env IS DISTINCT FROM 'sandbox'))`, account, except, environment).Scan(&used)
	return used, err
}

func (s *PostgresStore) RenewingSubscriptions(ctx context.Context) ([]domain.BillingSubscription, error) {
	return s.queryBillingSubscriptions(ctx, `SELECT `+billingSubscriptionColumns+` FROM billing_subscriptions
		WHERE provider='paypal' AND status IN ('ACTIVE','SUSPENDED','APPROVED') ORDER BY subscription_id`)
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
	// revision counts the changes of its storage policy.
	revision int64
}

func (s *PostgresStore) ApplyBillingPolicies(ctx context.Context, subject *domain.BillingSubject, now time.Time) (int, error) {
	return s.applyBillingPolicies(ctx, subject, false, now)
}

// applyBillingPolicies is ApplyBillingPolicies; arrived says that a
// repository just came to the spaces with what it holds (putTrialPolicy).
func (s *PostgresStore) applyBillingPolicies(ctx context.Context, subject *domain.BillingSubject, arrived bool, now time.Time) (int, error) {
	// The spaces in scope, each with the enterprise of its organization, and
	// their policies' revisions before the subscriptions are read.
	query := `SELECT n.id, coalesce(eo.enterprise_id,''), coalesce(sa.policy_revision,0) FROM namespaces n
		LEFT JOIN enterprise_organizations eo ON n.kind='organization' AND eo.organization_id=n.organization_id
		LEFT JOIN storage_accounts sa ON sa.namespace_id=n.id`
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
		// A repository's plan is a policy of the repository, not of its space,
		// except under a trial.
		return s.applyRepositoryPolicy(ctx, subject.ID, false, now)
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
		if err := rows.Scan(&r.namespace, &r.enterprise, &r.revision); err != nil {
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
	for _, space := range spaces {
		if err := s.closeEndedTrials(ctx, subs, now, domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: space.namespace}); err != nil {
			return 0, err
		}
	}
	changed := 0
	for _, space := range spaces {
		p, trial := billingPolicyFor(space, subs, now)
		var ok bool
		if trial {
			ok, err = s.putTrialPolicy(ctx, space, p, subs, arrived, now)
		} else {
			ok, err = s.putBillingPolicy(ctx, space.namespace, p)
		}
		if err != nil {
			return changed, err
		}
		if ok {
			changed++
		}
	}
	// Then the repositories of those spaces, whose limit follows from their
	// space's policy just put.
	repositories, err := s.applyBillingRepositoryPolicies(ctx, subject, "", now)
	return changed + repositories, err
}

// ApplyRepositoryStoragePolicy puts one repository's storage policy: none
// for a public repository, else Basic's 10 GiB with its own Basic, else
// Free's 1 GiB, or none where its space's plan covers it.
func (s *PostgresStore) ApplyRepositoryStoragePolicy(ctx context.Context, repositoryID string, now time.Time) (int, error) {
	if repositoryID == "" {
		return 0, domain.ErrValidation
	}
	return s.applyRepositoryPolicy(ctx, repositoryID, true, now)
}

func (s *PostgresStore) applyRepositoryPolicy(ctx context.Context, repositoryID string, arrived bool, now time.Time) (int, error) {
	around, err := s.applyTrialAround(ctx, repositoryID, arrived, now)
	if err != nil {
		return 0, err
	}
	changed, err := s.applyBillingRepositoryPolicies(ctx, nil, repositoryID, now)
	return around + changed, err
}

// billingRepositoryRow is a repository with what its storage limit follows
// from: its space, the space's enterprise and plan, and its own policy now.
type billingRepositoryRow struct {
	repository, namespace, enterprise, spacePlan string
	plan                                         string
	included                                     int64
	predates, account                            bool
	public                                       bool
}

// applyBillingRepositoryPolicies puts each repository's storage policy in
// the scope of subject (nil: every repository), or of one repository: Basic
// or Free, or none for a public repository or where its space's Pro, its
// enterprise's Enterprise or the operator's plan on its space covers it (in a
// trial beside a Basic, domain.RepositoryLikeBasic). It calls the policy
// function only for a repository whose policy changes, or whose first policy
// decides whether it predates the limits.
func (s *PostgresStore) applyBillingRepositoryPolicies(ctx context.Context, subject *domain.BillingSubject, repository string, now time.Time) (int, error) {
	query := `SELECT w.id, coalesce(w.owner_namespace_id,''), coalesce(eo.enterprise_id,''), coalesce(sa.plan,''),
		coalesce(ra.plan,''), coalesce(ra.included_bytes,0), coalesce(ra.predates_limits,false), ra.repository_id IS NOT NULL,
		coalesce(w.visibility,'')='public'
		FROM repositories w
		LEFT JOIN namespaces n ON n.id=w.owner_namespace_id
		LEFT JOIN enterprise_organizations eo ON n.kind='organization' AND eo.organization_id=n.organization_id
		LEFT JOIN storage_accounts sa ON sa.namespace_id=w.owner_namespace_id
		LEFT JOIN storage_repository_accounts ra ON ra.repository_id=w.id`
	var args []any
	switch {
	case repository != "":
		query += ` WHERE w.id=$1`
		args = append(args, repository)
	case subject == nil:
	case subject.Kind == domain.BillingSubjectNamespace:
		query += ` WHERE w.owner_namespace_id=$1`
		args = append(args, subject.ID)
	case subject.Kind == domain.BillingSubjectEnterprise:
		query += ` WHERE eo.enterprise_id=$1`
		args = append(args, subject.ID)
	default:
		return 0, domain.ErrValidation
	}
	rows, err := s.db(ctx).Query(ctx, query+` ORDER BY w.id`, args...)
	if err != nil {
		return 0, err
	}
	var repositories []billingRepositoryRow
	for rows.Next() {
		var r billingRepositoryRow
		if err := rows.Scan(&r.repository, &r.namespace, &r.enterprise, &r.spacePlan, &r.plan, &r.included, &r.predates, &r.account, &r.public); err != nil {
			rows.Close()
			return 0, err
		}
		repositories = append(repositories, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(repositories) == 0 {
		return 0, nil
	}
	subs, err := s.billingEntitlingSubscriptions(ctx, now)
	if err != nil {
		return 0, err
	}
	for _, r := range repositories {
		if err := s.closeEndedTrials(ctx, subs, now, domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: r.namespace},
			domain.BillingSubject{Kind: domain.BillingSubjectRepository, ID: r.repository}); err != nil {
			return 0, err
		}
	}
	apart, err := s.trialSpacesWithBasic(ctx, subs, now)
	if err != nil {
		return 0, err
	}
	changed := 0
	for _, r := range repositories {
		p := billingRepositoryPolicyFor(r, subs, apart[r.namespace], now)
		if r.account && !r.predates && r.plan == p.Plan && r.included == p.IncludedBytes {
			continue
		}
		// One that leaves a space under a trial has the grace of the trial's end.
		if r.plan == domain.RepositoryStorageBasic && p.Plan == domain.RepositoryStorageFree {
			if tried, err := s.likeBasicByTrial(ctx, r.repository); err != nil {
				return changed, err
			} else if tried {
				if err := s.clearRepositoryPolicy(ctx, r.repository); err != nil {
					return changed, err
				}
			}
		}
		var ok bool
		if err := s.db(ctx).QueryRow(ctx, `SELECT cxt_billing_put_repository_policy($1, NULLIF($2,''), $3)`, r.repository, p.Plan, p.IncludedBytes).Scan(&ok); err != nil {
			return changed, mapPGConstraint(err)
		}
		if ok {
			changed++
		}
	}
	return changed, nil
}

// billingRepositoryPolicyFor decides a repository's storage policy. apart says
// that its space tries Pro beside a Basic that is no trial.
func billingRepositoryPolicyFor(r billingRepositoryRow, subs map[domain.BillingSubject][]domain.BillingSubscription, apart bool, now time.Time) domain.StoragePolicy {
	cover := domain.RepositoryNotCovered
	switch {
	case domain.OperatorStoragePlan(r.spacePlan):
		cover = domain.RepositoryCoveredByOperator
	case r.namespace != "":
		if r.enterprise != "" && domain.BestEntitlement(subs[domain.BillingSubject{Kind: domain.BillingSubjectEnterprise, ID: r.enterprise}], now).Tier == domain.BillingTierEnterprise {
			cover = domain.RepositoryCoveredBySpace
		} else if apart {
			cover = domain.RepositoryLikeBasic
		} else if domain.BestEntitlement(subs[domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: r.namespace}], now).Tier == domain.BillingTierPro {
			cover = domain.RepositoryCoveredBySpace
		}
	}
	return domain.RepositoryStoragePolicy(cover, domain.BestEntitlement(subs[domain.BillingSubject{Kind: domain.BillingSubjectRepository, ID: r.repository}], now), r.public)
}

// billingPolicyFor decides a space's storage policy: its enterprise's while
// the enterprise is on Enterprise (measurement only), else its own plan's.
// It says whether a trial decides it: then the policy is what the trial
// includes, and putTrialPolicy has the last word.
func billingPolicyFor(space billingSpaceRow, subs map[domain.BillingSubject][]domain.BillingSubscription, now time.Time) (domain.StoragePolicy, bool) {
	if space.enterprise != "" {
		e := domain.BestEntitlement(subs[domain.BillingSubject{Kind: domain.BillingSubjectEnterprise, ID: space.enterprise}], now)
		if e.Tier == domain.BillingTierEnterprise {
			return e.StoragePolicy(), false
		}
	}
	own := domain.BestEntitlement(subs[domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: space.namespace}], now)
	return own.StoragePolicy(), own.Trial
}

// putBillingPolicy puts a billing plan on one space (in the caller's
// transaction, if any) through cxt_billing_put_policy (0175, 0179, 0183): the server's
// runtime account may not write the policy columns of storage_accounts
// itself. The function changes nothing on a space with the same policy or
// with a plan the operator provisioned, records a change in the storage
// ledger, and answers whether it changed the space.
func (s *PostgresStore) putBillingPolicy(ctx context.Context, ns string, p domain.StoragePolicy) (bool, error) {
	// An empty plan is measurement only: no limit for the space.
	if p.Plan != "" || p.IncludedBytes != 0 {
		if err := p.Validate(); err != nil {
			return false, err
		}
	}
	var changed bool
	if err := s.db(ctx).QueryRow(ctx, `SELECT cxt_billing_put_policy($1, NULLIF($2,''), $3)`, ns, p.Plan, p.IncludedBytes).Scan(&changed); err != nil {
		return false, mapPGConstraint(err)
	}
	return changed, nil
}

// billingManaged selects the subjects an account manages: its personal
// space, the organizations it owns, the repositories of both (Basic is
// managed by the owners of the repository's space), the repositories of
// other spaces it holds the owner role on (every owner of a repository may
// pay for it: its primary owner, owner_id, as domain.RepositoryRole has it,
// or an owner through its own membership), and the enterprises it owns. The
// sixth column is a repository's space, the last whether it is public. A
// repository appears once: one of a space the account manages is not
// repeated for its membership.
const billingManaged = `WITH spaces AS (
	  SELECT n.id, 'user' AS kind, n.slug, coalesce(nullif(u.name,''), n.slug) AS name FROM namespaces n JOIN users u ON u.id=n.user_id WHERE n.kind='user' AND n.user_id=$1 AND n.deleted_at IS NULL
	  UNION ALL
	  SELECT n.id, 'organization', n.slug, o.name FROM organization_memberships m JOIN organizations o ON o.id=m.organization_id JOIN namespaces n ON n.id=o.namespace_id
	  WHERE m.user_id=$1 AND m.role='owner' AND o.deleted_at IS NULL AND n.deleted_at IS NULL)
	SELECT 'namespace', sp.id, sp.kind, sp.slug, sp.name, '', false FROM spaces sp
	UNION ALL
	SELECT 'repository', r.id, 'repository', sp.slug||'/'||r.slug, r.name, sp.id, coalesce(r.visibility,'')='public' FROM repositories r JOIN spaces sp ON sp.id=r.owner_namespace_id WHERE r.deleted_at IS NULL
	UNION ALL
	SELECT 'repository', r.id, 'repository', n.slug||'/'||r.slug, r.name, n.id, coalesce(r.visibility,'')='public' FROM repositories r JOIN namespaces n ON n.id=r.owner_namespace_id
	WHERE r.deleted_at IS NULL AND (r.owner_id=$1 OR EXISTS (SELECT 1 FROM memberships rm WHERE rm.repository_id=r.id AND rm.user_id=$1 AND rm.role='owner'))
	  AND NOT EXISTS (SELECT 1 FROM spaces sp WHERE sp.id=r.owner_namespace_id)
	UNION ALL
	SELECT 'enterprise', e.id, 'enterprise', e.slug, coalesce(e.record->>'name', e.slug), '', false FROM enterprise_memberships em JOIN enterprises e ON e.id=em.enterprise_id
	WHERE em.user_id=$1 AND em.role='owner' AND e.deleted_at IS NULL`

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
		if err := rows.Scan(&kind, &info.Subject.ID, &info.Kind, &info.Slug, &info.Name, &parent, &info.Public); err != nil {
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
	// then the organizations, then the enterprises; last, the repositories
	// the account owns in spaces it does not manage.
	sort.SliceStable(spaces, func(i, j int) bool { return billingKindOrder(spaces[i].Kind) < billingKindOrder(spaces[j].Kind) })
	out := []outbound.BillingSubjectInfo{}
	managed := map[string]bool{}
	for _, space := range spaces {
		out = append(out, space)
		if space.Subject.Kind == domain.BillingSubjectNamespace {
			managed[space.Subject.ID] = true
		}
		for _, r := range repositories {
			if r.Parent.ID == space.Subject.ID {
				out = append(out, r)
			}
		}
	}
	for _, r := range repositories {
		if !managed[r.Parent.ID] {
			r.Elsewhere = true
			out = append(out, r)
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
			WHERE lower(n.slug)=lower($1) AND n.deleted_at IS NULL`, slug).Scan(&info.Subject.ID, &info.Kind, &info.Slug, &info.Name)
	case domain.BillingSubjectEnterprise:
		info.Kind = "enterprise"
		err = s.db(ctx).QueryRow(ctx, `SELECT e.id, e.slug, coalesce(e.record->>'name', e.slug) FROM enterprises e WHERE lower(e.slug)=lower($1) AND e.deleted_at IS NULL`, slug).Scan(&info.Subject.ID, &info.Slug, &info.Name)
	case domain.BillingSubjectRepository:
		owner, name, ok := strings.Cut(slug, "/")
		if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
			return outbound.BillingSubjectInfo{}, domain.ErrNotFound
		}
		info.Kind = "repository"
		var parent string
		err = s.db(ctx).QueryRow(ctx, `SELECT r.id, n.slug||'/'||r.slug, r.name, n.id, coalesce(r.visibility,'')='public' FROM repositories r JOIN namespaces n ON n.id=r.owner_namespace_id
			WHERE lower(n.slug)=lower($1) AND lower(r.slug)=lower($2) AND r.deleted_at IS NULL AND n.deleted_at IS NULL`, owner, name).Scan(&info.Subject.ID, &info.Slug, &info.Name, &parent, &info.Public)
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
		err = s.db(ctx).QueryRow(ctx, `SELECT n.slug||'/'||r.slug, r.name, n.id, coalesce(r.visibility,'')='public' FROM repositories r JOIN namespaces n ON n.id=r.owner_namespace_id WHERE r.id=$1`, subject.ID).Scan(&info.Slug, &info.Name, &parent, &info.Public)
		info.Parent = &domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: parent}
	default:
		return outbound.BillingSubjectInfo{}, domain.ErrValidation
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return outbound.BillingSubjectInfo{}, domain.ErrNotFound
	}
	return info, err
}

func (s *PostgresStore) BillingCoveredBy(ctx context.Context, subject domain.BillingSubject, now time.Time) (domain.BillingCoverage, error) {
	var ns, enterprise, spacePlan string
	var err error
	switch subject.Kind {
	case domain.BillingSubjectRepository:
		err = s.db(ctx).QueryRow(ctx, `SELECT r.owner_namespace_id, coalesce(eo.enterprise_id,''), coalesce(sa.plan,'') FROM repositories r JOIN namespaces n ON n.id=r.owner_namespace_id
			LEFT JOIN enterprise_organizations eo ON n.kind='organization' AND eo.organization_id=n.organization_id
			LEFT JOIN storage_accounts sa ON sa.namespace_id=r.owner_namespace_id WHERE r.id=$1`, subject.ID).Scan(&ns, &enterprise, &spacePlan)
	case domain.BillingSubjectNamespace:
		err = s.db(ctx).QueryRow(ctx, `SELECT n.id, coalesce(eo.enterprise_id,'') FROM namespaces n
			LEFT JOIN enterprise_organizations eo ON n.kind='organization' AND eo.organization_id=n.organization_id WHERE n.id=$1`, subject.ID).Scan(&ns, &enterprise)
	default:
		return domain.BillingCoverage{}, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.BillingCoverage{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.BillingCoverage{}, err
	}
	var out domain.BillingCoverage
	if enterprise != "" {
		subs, err := s.ListBillingSubscriptions(ctx, domain.BillingSubject{Kind: domain.BillingSubjectEnterprise, ID: enterprise})
		if err != nil {
			return out, err
		}
		if domain.BestEntitlement(subs, now).Tier == domain.BillingTierEnterprise {
			return domain.BillingCoverage{By: domain.BillingTierEnterprise, Lasting: domain.BillingTierEnterprise}, nil
		}
	}
	if subject.Kind == domain.BillingSubjectRepository {
		// A plan the operator provisioned on the space limits it, as
		// billingRepositoryPolicyFor has it.
		if domain.OperatorStoragePlan(spacePlan) {
			return domain.BillingCoverage{By: domain.BillingCoveredByOperator, Lasting: domain.BillingCoveredByOperator}, nil
		}
		subs, err := s.ListBillingSubscriptions(ctx, domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: ns})
		if err != nil {
			return out, err
		}
		if best := domain.BestEntitlement(subs, now); best.Tier == domain.BillingTierPro {
			out.By = domain.BillingTierPro
			for _, sub := range subs {
				if best.Trial && sub.SubscriptionID == best.SubscriptionID {
					out.Until = sub.CurrentPeriodEnd
				}
			}
		}
		if domain.LastingEntitlement(subs, now).Tier == domain.BillingTierPro {
			out.Lasting = domain.BillingTierPro
		}
	}
	return out, nil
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
	err := s.db(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM (`+billingManaged+`) m(kind,id,space_kind,slug,name,parent,public) WHERE m.kind=$2 AND m.id=$3)`, account, string(subject.Kind), subject.ID).Scan(&ok)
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
	return billingStorageOf(total), nil
}

// billingStorageOf is what billing shows of a usage: its plan's cap, and the
// grace while it lasts.
func billingStorageOf(usage domain.StorageUsage) domain.BillingStorage {
	now := time.Now().UTC()
	usage.ProjectState(now)
	p := usage.Policy
	out := domain.BillingStorage{Plan: p.Plan, CurrentBytes: usage.CurrentBytes, State: usage.State}
	if p.Plan != "" {
		out.LimitBytes = p.IncludedBytes
		if p.MaxBytes != nil && p.PayAsYouGo {
			out.LimitBytes = *p.MaxBytes
		} else if p.MaxBytes != nil {
			out.LimitBytes = min(out.LimitBytes, *p.MaxBytes)
		}
		if p.GraceUntil != nil && now.Before(*p.GraceUntil) && p.GraceBytes > 0 {
			until := *p.GraceUntil
			out.GraceUntil = &until
			out.GraceLimitBytes = out.LimitBytes + p.GraceBytes
		}
	}
	return out
}

const billingStorageColumns = `coalesce(a.plan,''), coalesce(a.current_bytes,0), coalesce(a.included_bytes,0), coalesce(a.payg,false), a.max_bytes, coalesce(a.grace_bytes,0), a.grace_until`

// billingEnterpriseSpaces selects the organization spaces of an enterprise.
const billingEnterpriseSpaces = `SELECT n.id FROM enterprise_organizations eo JOIN organizations o ON o.id=eo.organization_id
	JOIN namespaces n ON n.id=o.namespace_id AND n.kind='organization' WHERE eo.enterprise_id=$1`

// RepositoryBillingStorage answers a repository's own storage: Basic's
// 10 GiB, Free's 1 GiB with its grace, or measured only where its space's
// plan covers it.
func (s *PostgresStore) RepositoryBillingStorage(ctx context.Context, repositoryID string) (domain.BillingStorage, error) {
	usage, found, err := s.repositoryStorageUsage(ctx, `w.id=$1`, repositoryID)
	if err != nil || !found {
		return domain.BillingStorage{State: "metering"}, err
	}
	return billingStorageOf(usage), nil
}

func (s *PostgresStore) BillingSubjectStorage(ctx context.Context, subject domain.BillingSubject) (domain.BillingStorage, error) {
	switch subject.Kind {
	case domain.BillingSubjectNamespace:
		rows, err := s.db(ctx).Query(ctx, `SELECT `+billingStorageColumns+` FROM namespaces n LEFT JOIN storage_accounts a ON a.namespace_id=n.id WHERE n.id=$1`, subject.ID)
		if err != nil {
			return domain.BillingStorage{}, err
		}
		return billingStorageTotal(rows)
	case domain.BillingSubjectEnterprise:
		// What the organizations hold together. Enterprise has no limit, and
		// each organization's own policy limits only that organization, so
		// the total is measured only.
		var total int64
		if err := s.db(ctx).QueryRow(ctx, `SELECT coalesce(sum(a.current_bytes),0)::bigint FROM storage_accounts a WHERE a.namespace_id IN (`+billingEnterpriseSpaces+`)`, subject.ID).Scan(&total); err != nil {
			return domain.BillingStorage{}, err
		}
		return domain.BillingStorage{CurrentBytes: total, State: "metering"}, nil
	case domain.BillingSubjectRepository:
		return s.RepositoryBillingStorage(ctx, subject.ID)
	}
	return domain.BillingStorage{}, domain.ErrValidation
}

// billingPeople counts write access the way the server grants it
// (domain.EffectiveRepositoryRole) in a set of spaces: a repository's
// creator; a direct member at member or above; every owner of an
// organization, and every member when its default role is member or above;
// and the members of a team granted member or above. The scope is one
// namespace ($2 'namespace'), one repository ($2 'repository': only its own
// grants, within its space), or an enterprise's organizations ($2
// 'enterprise'). The user of a personal space always counts for the space
// and for each of its repositories, as an organization's owners do.
//
// For a space or an enterprise (Pro, Enterprise) a person whose only write
// access is to public repositories, which are free, is not counted: a
// creator, a direct member or a team member counts through a private
// repository only, and an organization's owners (and its members, when its
// default role grants write access) are left out only while every
// repository of the organization is public (an organization without
// repositories still counts its owners). For one repository (Basic) every writer counts; Basic
// is not sold for a public repository.
const billingPeople = `WITH target AS (
	  SELECT id AS ns FROM namespaces WHERE $2='namespace' AND id=$1
	  UNION SELECT owner_namespace_id FROM repositories WHERE $2='repository' AND id=$1),
	orgs AS (
	  SELECT o.id AS org, o.namespace_id AS ns FROM organizations o
	  WHERE ($2='enterprise' AND o.id IN (SELECT organization_id FROM enterprise_organizations WHERE enterprise_id=$1))
	     OR ($2<>'enterprise' AND o.namespace_id IN (SELECT ns FROM target))),
	spaces AS (SELECT ns FROM orgs UNION SELECT ns FROM target),
	r AS (SELECT w.id, w.owner_id, orgs.org FROM repositories w JOIN spaces ON spaces.ns=w.owner_namespace_id LEFT JOIN orgs ON orgs.ns=w.owner_namespace_id
	      WHERE ($2='repository' AND w.id=$1) OR ($2<>'repository' AND coalesce(w.visibility,'')<>'public')),
	writers AS (
	  SELECT n.user_id AS u FROM namespaces n WHERE n.id IN (SELECT ns FROM target) AND n.kind='user'
	  UNION SELECT owner_id FROM r
	  UNION SELECT m.user_id FROM memberships m JOIN r ON r.id=m.repository_id WHERE m.role IN ('member','maintainer','owner')
	  UNION SELECT om.user_id FROM organization_memberships om LEFT JOIN organization_policies p ON p.organization_id=om.organization_id
	        WHERE om.organization_id IN (SELECT org FROM orgs) AND (om.role='owner' OR coalesce(p.default_repository_role,'') IN ('member','maintainer','owner'))
          AND (EXISTS (SELECT 1 FROM r WHERE r.org=om.organization_id)
               OR NOT EXISTS (SELECT 1 FROM orgs o2 JOIN repositories w2 ON w2.owner_namespace_id=o2.ns WHERE o2.org=om.organization_id))
	  UNION SELECT tm.user_id FROM team_repository_grants g
	        JOIN r ON r.id=g.repository_id AND r.org=g.organization_id
	        JOIN effective_team_memberships tm ON tm.team_id=g.team_id AND tm.organization_id=g.organization_id
	        JOIN organization_memberships om ON om.organization_id=g.organization_id AND om.user_id=tm.user_id
	        WHERE g.role IN ('member','maintainer','owner'))
	SELECT count(*) FROM writers WHERE nullif(u,'') IS NOT NULL`

func (s *PostgresStore) BillingPeople(ctx context.Context, subject domain.BillingSubject) (int, error) {
	if !subject.Valid() {
		return 0, domain.ErrValidation
	}
	var n int
	err := s.db(ctx).QueryRow(ctx, billingPeople, subject.ID, string(subject.Kind)).Scan(&n)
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

func (s *PostgresStore) ClaimBillingAlert(ctx context.Context, subject domain.BillingSubject, now time.Time) (bool, error) {
	if !subject.Valid() {
		return false, domain.ErrValidation
	}
	var claimed bool
	err := s.db(ctx).QueryRow(ctx, `INSERT INTO billing_state(key,value) VALUES('alerted:'||$1,$2)
		ON CONFLICT (key) DO UPDATE SET value=excluded.value WHERE billing_state.value<=excluded.value-interval '24 hours'
		RETURNING true`, subject.String(), now).Scan(&claimed)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return claimed, err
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
	// Spaces without a paid plan whose Free repositories hold more than
	// domain.FreeSpaceAlertBytes together, counted once: someone spreading
	// what they store over many repositories, each within Free's 1 GiB.
	//
	// What is excluded before anything is counted: a space on Pro (its own
	// entitlement), an organization of an enterprise on Enterprise, a space
	// with Pro's storage or a plan the operator provisioned, and a space the
	// storage worker has not measured yet. A space's own account leaves out
	// its public repositories (migration 0204), so the candidates come from
	// the repositories' accounts: their sum counts a document two of them
	// share twice, so it is past the threshold whenever the count below is,
	// and only such a space is read further.
	//
	// The number has one source: the objects of the space's Free and public
	// repositories (not on Basic, which pays for its own 10 GiB; a public
	// repository has no limit, so fair use is watched here) that hold
	// something, each object once (a document two of them share counts
	// once), read in one grouped pass over the candidates' repositories.
	// The repositories counted are the same ones. A space with a Free
	// repository the storage worker has not measured yet is skipped until it
	// is: its count is not whole (a measurement that keeps failing is
	// already told as "storage: operator alert").
	// Never nil: pgx sends a nil slice as NULL, and "<> ALL(NULL)" keeps no
	// space at all.
	paid, enterprises := []string{}, []string{}
	for subject := range subs {
		switch e := entitled(subject); {
		case subject.Kind == domain.BillingSubjectNamespace && e.Tier != domain.BillingTierFree:
			paid = append(paid, subject.ID)
		case subject.Kind == domain.BillingSubjectEnterprise && e.Tier == domain.BillingTierEnterprise:
			enterprises = append(enterprises, subject.ID)
		}
	}
	rows, err := s.db(ctx).Query(ctx, `WITH held AS (
		SELECT w.owner_namespace_id AS ns, sum(ra.current_bytes) AS bytes
		FROM repositories w JOIN storage_repository_accounts ra ON ra.repository_id=w.id
		WHERE w.owner_namespace_id IS NOT NULL AND ra.plan IS DISTINCT FROM 'basic' GROUP BY w.owner_namespace_id),
	spaces AS MATERIALIZED (
		SELECT n.id, CASE WHEN n.kind='organization' THEN n.slug ELSE '' END AS slug
		FROM namespaces n JOIN storage_accounts a ON a.namespace_id=n.id JOIN held h ON h.ns=n.id
		LEFT JOIN enterprise_organizations eo ON n.kind='organization' AND eo.organization_id=n.organization_id
		WHERE h.bytes>$1 AND a.measured
		  AND coalesce(a.plan,'') NOT IN ('pro','team','enterprise','enterprise_pool')
		  AND n.id <> ALL($2::text[]) AND (eo.enterprise_id IS NULL OR eo.enterprise_id <> ALL($3::text[]))),
	free AS MATERIALIZED (
		SELECT w.owner_namespace_id AS ns, w.id, ra.measured
		FROM repositories w JOIN storage_repository_accounts ra ON ra.repository_id=w.id
		WHERE w.owner_namespace_id IN (SELECT id FROM spaces) AND ra.plan IS DISTINCT FROM 'basic' AND ra.current_bytes>0),
	counted AS (
		SELECT d.ns, sum(d.bytes)::bigint AS bytes FROM (
		 SELECT DISTINCT ON (f.ns, o.object_key) f.ns, o.bytes FROM storage_repository_objects o JOIN free f ON f.id=o.repository_id
		 ORDER BY f.ns, o.object_key) d
		GROUP BY d.ns),
	repositories AS (
		SELECT ns, count(*) AS repositories, bool_and(measured) AS measured FROM free GROUP BY ns)
	SELECT sp.id, sp.slug, c.bytes, r.repositories FROM spaces sp JOIN repositories r ON r.ns=sp.id JOIN counted c ON c.ns=sp.id
	WHERE r.measured AND c.bytes>$1 ORDER BY c.bytes DESC, sp.id`, domain.FreeSpaceAlertBytes, paid, enterprises)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a outbound.BillingAlert
		if err := rows.Scan(&a.Subject.ID, &a.Slug, &a.CurrentBytes, &a.Repositories); err != nil {
			rows.Close()
			return nil, err
		}
		a.Subject.Kind, a.AlertBytes = domain.BillingSubjectNamespace, domain.FreeSpaceAlertBytes
		out = append(out, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// The grants that are contracts, and the storage each agreed, which
	// moves an enterprise's alert.
	agreed := map[string]int64{}
	rows, err = s.db(ctx).Query(ctx, `SELECT subscription_id, coalesce(storage_bytes, 0) FROM billing_contracts`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		var bytes int64
		if err := rows.Scan(&id, &bytes); err != nil {
			rows.Close()
			return nil, err
		}
		agreed[id] = bytes
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Enterprises on Enterprise past their bundles' alert size, or past the
	// storage their contract agreed when it is more.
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
		contractStorage, contract := agreed[e.SubscriptionID]
		a.AlertBytes, a.Contract = max(int64(e.Quantity)*domain.EnterpriseAlertBytesPerBundle, contractStorage), contract
		if a.CurrentBytes > a.AlertBytes {
			out = append(out, a)
		}
	}
	return out, rows.Err()
}

// StorageWriteState answers the storage of the space that owns a
// repository, or the repository's own when it has a limit that refuses, or
// when it is public.
func (s *PostgresStore) StorageWriteState(ctx context.Context, repo domain.ContentHash) (domain.StorageUsage, bool, error) {
	now := time.Now().UTC()
	// The repository's own limit (Free, Basic) first: it is the one an upload
	// meets before its space's.
	own, ownFound, err := s.repositoryStorageUsage(ctx, `w.id=(SELECT repository_id FROM repos WHERE id=$1)`, string(repo))
	if err != nil {
		return own, false, err
	}
	if ownFound {
		own.ProjectState(now)
		if own.State == "read_only" {
			return own, true, nil
		}
	}
	// A public repository counts nothing in its space (migration 0204), so
	// its space's limit does not hold its uploads.
	var u domain.StorageUsage
	err = s.db(ctx).QueryRow(ctx, `SELECT a.namespace_id, coalesce(a.plan,''), a.included_bytes, a.payg, a.max_bytes, a.grace_bytes, a.grace_until, a.current_bytes, NOT a.measured
		FROM repos r JOIN repositories w ON w.id=r.repository_id JOIN storage_accounts a ON a.namespace_id=w.owner_namespace_id
		WHERE r.id=$1 AND w.visibility IS DISTINCT FROM 'public'`, string(repo)).
		Scan(&u.NamespaceID, &u.Policy.Plan, &u.Policy.IncludedBytes, &u.Policy.PayAsYouGo, &u.Policy.MaxBytes, &u.Policy.GraceBytes, &u.Policy.GraceUntil, &u.CurrentBytes, &u.Unmeasured)
	if errors.Is(err, pgx.ErrNoRows) {
		return own, ownFound, nil
	}
	if err != nil {
		return u, false, err
	}
	u.ProjectState(now)
	return u, true, nil
}

// repositoryStorageUsage reads a repository's own storage account, the
// repository chosen by where (over repositories w, with one argument).
func (s *PostgresStore) repositoryStorageUsage(ctx context.Context, where string, arg string) (domain.StorageUsage, bool, error) {
	var u domain.StorageUsage
	err := s.db(ctx).QueryRow(ctx, `SELECT w.id, coalesce(w.owner_namespace_id,''), coalesce(ra.plan,''), coalesce(ra.included_bytes,0), coalesce(ra.grace_bytes,0), ra.grace_until, coalesce(ra.current_bytes,0), coalesce(ra.policy_revision,0), NOT coalesce(ra.measured,true)
		FROM repositories w LEFT JOIN storage_repository_accounts ra ON ra.repository_id=w.id WHERE `+where, arg).
		Scan(&u.RepositoryID, &u.NamespaceID, &u.Policy.Plan, &u.Policy.IncludedBytes, &u.Policy.GraceBytes, &u.Policy.GraceUntil, &u.CurrentBytes, &u.PolicyRevision, &u.Unmeasured)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, false, nil
	}
	return u, err == nil, err
}
