//go:build postgres

package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// billingActiveTrial selects a subject's trial marked active: at most one
// (billing_subscriptions_one_active).
const billingActiveTrial = `provider='operator' AND plan_id='` + domain.BillingPlanTrial + `' AND status='ACTIVE'`

// billingSpaceInTrial says whether a namespace n has a trial marked active.
const billingSpaceInTrial = `EXISTS (SELECT 1 FROM billing_subscriptions WHERE ` + billingActiveTrial + ` AND subject_kind='namespace' AND subject_id=n.id)`

func (s *PostgresStore) EndBillingTrial(ctx context.Context, subject domain.BillingSubject, now time.Time) (bool, error) {
	if subject.Kind != domain.BillingSubjectRepository && subject.Kind != domain.BillingSubjectNamespace {
		// An enterprise has no trial.
		return false, nil
	}
	ended := false
	err := s.WithinBilling(ctx, func(ctx context.Context) error {
		// The space first, as an upload locks it: a repository's trial may
		// change the policies of its space.
		if _, err := s.db(ctx).Exec(ctx, `SELECT 1 FROM storage_accounts WHERE namespace_id=coalesce((SELECT owner_namespace_id FROM repositories WHERE id=$1),$1) FOR UPDATE`, subject.ID); err != nil {
			return mapPGConstraint(err)
		}
		tag, err := s.db(ctx).Exec(ctx, `UPDATE billing_subscriptions SET status=CASE WHEN current_period_end>$3 THEN 'CANCELLED' ELSE 'EXPIRED' END,
			current_period_end=least(current_period_end,$3), updated_at=$3 WHERE subject_kind=$1 AND subject_id=$2 AND `+billingActiveTrial, string(subject.Kind), subject.ID, now)
		if err != nil || tag.RowsAffected() == 0 {
			return mapPGConstraint(err)
		}
		ended = true
		// The policy functions give a grace only to what had no limit before.
		if subject.Kind == domain.BillingSubjectRepository {
			return s.clearRepositoryPolicy(ctx, subject.ID)
		}
		if _, err := s.db(ctx).Exec(ctx, `SELECT cxt_billing_put_policy(id, NULL, 0) FROM namespaces WHERE id=$1`, subject.ID); err != nil {
			return mapPGConstraint(err)
		}
		subs, err := s.billingEntitlingSubscriptions(ctx, now)
		if err != nil {
			return err
		}
		_, err = s.db(ctx).Exec(ctx, `SELECT cxt_billing_put_repository_policy(id, NULL, 0) FROM repositories WHERE owner_namespace_id=$1 AND id<>ALL($2::text[])`, subject.ID, lastingBasics(subs, now))
		return mapPGConstraint(err)
	})
	return ended && err == nil, err
}

// clearRepositoryPolicy leaves a repository without a limit, so that its next
// one comes with the grace of a first limit.
func (s *PostgresStore) clearRepositoryPolicy(ctx context.Context, id string) error {
	_, err := s.db(ctx).Exec(ctx, `SELECT cxt_billing_put_repository_policy(id, NULL, 0) FROM repositories WHERE id=$1`, id)
	return mapPGConstraint(err)
}

// lastingBasics answers the repositories with a Basic that is no trial: what
// somebody pays for or was granted, which no trial above may take from. Never
// nil: pgx sends a nil slice as NULL.
func lastingBasics(subs map[domain.BillingSubject][]domain.BillingSubscription, now time.Time) []string {
	ids := []string{}
	for subject, own := range subs {
		if subject.Kind == domain.BillingSubjectRepository && domain.LastingEntitlement(own, now).Tier == domain.BillingTierBasic {
			ids = append(ids, subject.ID)
		}
	}
	return ids
}

// trialSpacesWithBasic answers the spaces that try Pro and hold a private
// repository with such a Basic (domain.RepositoryLikeBasic).
func (s *PostgresStore) trialSpacesWithBasic(ctx context.Context, subs map[domain.BillingSubject][]domain.BillingSubscription, now time.Time) (map[string]bool, error) {
	trials := []string{}
	for subject, own := range subs {
		if subject.Kind == domain.BillingSubjectNamespace && domain.BestEntitlement(own, now).Trial {
			trials = append(trials, subject.ID)
		}
	}
	basics := lastingBasics(subs, now)
	if len(trials) == 0 || len(basics) == 0 {
		return nil, nil
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT DISTINCT owner_namespace_id FROM repositories
		WHERE owner_namespace_id=ANY($1) AND id=ANY($2) AND deleted_at IS NULL AND coalesce(visibility,'')<>'public'`, trials, basics)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	out := map[string]bool{}
	for _, id := range ids {
		out[id] = true
	}
	return out, err
}

// likeBasicByTrial says whether a repository's Basic limit came from its
// space's trial and not from a Basic of its own that ended: it has had none.
func (s *PostgresStore) likeBasicByTrial(ctx context.Context, id string) (bool, error) {
	subs, err := s.ListBillingSubscriptions(ctx, domain.BillingSubject{Kind: domain.BillingSubjectRepository, ID: id})
	return !slices.ContainsFunc(subs, func(sub domain.BillingSubscription) bool { return sub.ActivatedAt != nil && !sub.IsPlanTrial() }), err
}

func (s *PostgresStore) ActiveBillingTrials(ctx context.Context) ([]domain.BillingSubscription, error) {
	return s.queryBillingSubscriptions(ctx, `SELECT `+billingSubscriptionColumns+` FROM billing_subscriptions WHERE `+billingActiveTrial+` ORDER BY subscription_id`)
}

func (s *PostgresStore) RaiseBillingTrial(ctx context.Context, subscriptionID string, quantity int, now time.Time) error {
	_, err := s.db(ctx).Exec(ctx, `UPDATE billing_subscriptions SET quantity=$2, updated_at=$3 WHERE subscription_id=$1 AND quantity<$2 AND `+billingActiveTrial, subscriptionID, quantity, now)
	return err
}

// closeEndedTrials closes, among subs, the trials of subjects that are past
// their end but still marked active, each with all the policies it decided,
// before the caller puts one of them. It takes them out of subs: they no
// longer entitle.
func (s *PostgresStore) closeEndedTrials(ctx context.Context, subs map[domain.BillingSubject][]domain.BillingSubscription, now time.Time, subjects ...domain.BillingSubject) error {
	for _, subject := range subjects {
		ended := func(sub domain.BillingSubscription) bool {
			return sub.IsPlanTrial() && sub.Status == domain.BillingActive && !sub.Entitles(now)
		}
		if !slices.ContainsFunc(subs[subject], ended) {
			continue
		}
		subs[subject] = slices.DeleteFunc(subs[subject], ended)
		if err := s.WithinBilling(ctx, func(ctx context.Context) error {
			closed, err := s.EndBillingTrial(ctx, subject, now)
			if err != nil || !closed {
				return err
			}
			_, err = s.ApplyBillingPolicies(ctx, &subject, now)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

// putTrialPolicy puts on a space the storage policy of the trial that decides
// it, given what the trial includes: never less than the space's private
// repositories may hold together on their own plans, nor than the space had a
// moment before. A limit that sank during the trial (a Basic that ended, a
// repository deleted) would come without a grace. When the trial starts, or a
// repository arrived, a repository that holds more than its limit counts with
// what it holds: without the trial it does not stop the others' uploads. Any
// other pass counts the limits alone, or uploads would raise the space's.
//
// Beside a Basic that is no trial the space has no limit: each repository has
// one of its own (domain.RepositoryLikeBasic).
//
// A space whose policy changed since the caller read it, before the
// subscriptions, is left to the next pass: a purchase, or a trial that closed,
// put a limit with a grace, which the trial's limit would take away.
func (s *PostgresStore) putTrialPolicy(ctx context.Context, space billingSpaceRow, p domain.StoragePolicy, subs map[domain.BillingSubject][]domain.BillingSubscription, arrived bool, now time.Time) (bool, error) {
	changed := false
	err := s.WithinBilling(ctx, func(ctx context.Context) error {
		var before, revision int64
		if err := s.db(ctx).QueryRow(ctx, `SELECT CASE WHEN plan='pro' THEN included_bytes ELSE 0 END, policy_revision FROM storage_accounts WHERE namespace_id=$1 FOR UPDATE`,
			space.namespace).Scan(&before, &revision); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if revision != space.revision {
			return nil
		}
		rows, err := s.db(ctx).Query(ctx, `SELECT w.id, coalesce(ra.current_bytes,0) FROM repositories w LEFT JOIN storage_repository_accounts ra ON ra.repository_id=w.id
			WHERE w.owner_namespace_id=$1 AND w.deleted_at IS NULL AND coalesce(w.visibility,'')<>'public'`, space.namespace)
		if err != nil {
			return err
		}
		defer rows.Close()
		var own int64
		apart := false
		for rows.Next() {
			var id string
			var held int64
			if err := rows.Scan(&id, &held); err != nil {
				return err
			}
			plans := subs[domain.BillingSubject{Kind: domain.BillingSubjectRepository, ID: id}]
			apart = apart || domain.LastingEntitlement(plans, now).Tier == domain.BillingTierBasic
			limit := domain.RepositoryStoragePolicy(domain.RepositoryNotCovered, domain.BestEntitlement(plans, now), false).IncludedBytes
			if before == 0 || arrived {
				limit = max(limit, held)
			}
			own += limit
		}
		if err := rows.Err(); err != nil {
			return err
		}
		p.IncludedBytes = domain.TrialStorage(max(p.IncludedBytes, before), own)
		if apart {
			p = domain.StoragePolicy{}
		}
		changed, err = s.putBillingPolicy(ctx, space.namespace, p)
		return err
	})
	return changed && err == nil, err
}

// applyTrialAround puts the policies of the space of a repository again when
// that is under a trial and the repository changes them: it came with what it
// holds (arrived: made private, moved in or restored), which raises the
// space's limit, or its own Basic began or ended. It locks the space first, so
// that the trial it finds still decides.
func (s *PostgresStore) applyTrialAround(ctx context.Context, repositoryID string, arrived bool, now time.Time) (int, error) {
	changed := 0
	err := s.WithinBilling(ctx, func(ctx context.Context) error {
		space := domain.BillingSubject{Kind: domain.BillingSubjectNamespace}
		var holds bool
		err := s.db(ctx).QueryRow(ctx, `SELECT sa.namespace_id, coalesce((SELECT current_bytes>0 FROM storage_repository_accounts WHERE repository_id=w.id),false)
			FROM repositories w JOIN storage_accounts sa ON sa.namespace_id=w.owner_namespace_id
			JOIN namespaces n ON n.id=w.owner_namespace_id
			WHERE w.id=$1 AND w.deleted_at IS NULL AND coalesce(w.visibility,'')<>'public' AND `+billingSpaceInTrial+` FOR UPDATE OF sa`, repositoryID).Scan(&space.ID, &holds)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		changed, err = s.applyBillingPolicies(ctx, &space, arrived && holds, now)
		return err
	})
	return changed, err
}

func (s *PostgresStore) BillingTrialTiers(ctx context.Context, account string) ([]domain.BillingTier, error) {
	var tiers []domain.BillingTier
	err := s.db(ctx).QueryRow(ctx, `SELECT ARRAY(SELECT tier FROM billing_subscriptions WHERE provider='operator' AND plan_id='`+domain.BillingPlanTrial+`' AND created_by=$1 ORDER BY tier)`, account).Scan(&tiers)
	return tiers, err
}

func (s *PostgresStore) SaveBillingTrialAnswers(ctx context.Context, account string, a domain.BillingTrialAnswers, now time.Time) error {
	if err := s.lockAccount(ctx, account); err != nil {
		return err
	}
	_, err := s.db(ctx).Exec(ctx, `INSERT INTO billing_trial_answers(`+billingTrialAnswerColumns+`) VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,''),$8)
		ON CONFLICT (account_id) DO UPDATE SET name=excluded.name, job_level=excluded.job_level, role=excluded.role, company_size=excluded.company_size,
		  purposes=excluded.purposes, purpose_other=excluded.purpose_other, answered_at=excluded.answered_at`,
		account, a.Name, a.JobLevel, a.Role, a.CompanySize, a.Purposes, a.PurposeOther, now)
	return mapPGConstraint(err)
}

const billingTrialAnswerColumns = `account_id,name,job_level,role,company_size,purposes,purpose_other,answered_at`

func scanBillingTrialAnswers(row pgx.CollectableRow) (domain.BillingTrialAnswerRow, error) {
	var a domain.BillingTrialAnswerRow
	var other *string
	err := row.Scan(&a.AccountID, &a.Name, &a.JobLevel, &a.Role, &a.CompanySize, &a.Purposes, &other, &a.AnsweredAt)
	if other != nil {
		a.PurposeOther = *other
	}
	return a, err
}

func (s *PostgresStore) BillingTrialAnswers(ctx context.Context, account string) (domain.BillingTrialAnswers, error) {
	rows, _ := s.db(ctx).Query(ctx, `SELECT `+billingTrialAnswerColumns+` FROM billing_trial_answers WHERE account_id=$1`, account)
	row, err := pgx.CollectExactlyOneRow(rows, scanBillingTrialAnswers)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.BillingTrialAnswers{}, domain.ErrNotFound
	}
	return row.BillingTrialAnswers, err
}

// ListBillingTrialAnswers answers every account's answers, latest first, for
// the operator (cxt-admin billing-trials).
func (s *PostgresStore) ListBillingTrialAnswers(ctx context.Context) ([]domain.BillingTrialAnswerRow, error) {
	rows, _ := s.db(ctx).Query(ctx, `SELECT `+billingTrialAnswerColumns+` FROM billing_trial_answers ORDER BY answered_at DESC, account_id`)
	return pgx.CollectRows(rows, scanBillingTrialAnswers)
}

// DeleteBillingTrialAnswers deletes an account's answers for a person who asked
// for it (cxt-admin billing-trials --delete-answers), and answers whether there
// were any.
func (s *PostgresStore) DeleteBillingTrialAnswers(ctx context.Context, account string) (bool, error) {
	tag, err := s.db(ctx).Exec(ctx, `DELETE FROM billing_trial_answers WHERE account_id=$1`, account)
	return tag.RowsAffected() > 0, err
}

func (s *PostgresStore) PruneBillingTrialAnswers(ctx context.Context, before time.Time) error {
	_, err := s.db(ctx).Exec(ctx, `DELETE FROM billing_trial_answers WHERE answered_at<$1`, before)
	return err
}

// ListBillingTrials answers every trial, latest first, for the operator.
func (s *PostgresStore) ListBillingTrials(ctx context.Context, now time.Time) ([]domain.BillingTrialRow, error) {
	rows, _ := s.db(ctx).Query(ctx, `SELECT b.subscription_id, b.tier, b.subject_kind, b.subject_id,
		CASE b.subject_kind WHEN 'repository' THEN (SELECT n.slug||'/'||w.slug FROM repositories w JOIN namespaces n ON n.id=w.owner_namespace_id WHERE w.id=b.subject_id)
		  ELSE (SELECT n.slug FROM namespaces n WHERE n.id=b.subject_id) END,
		b.created_by, b.activated_at, least(b.current_period_end,b.ended_at), b.status='ACTIVE' AND b.current_period_end>$1,
		EXISTS(SELECT 1 FROM billing_subscriptions p WHERE p.subject_kind=b.subject_kind AND p.subject_id=b.subject_id AND p.activated_at>=b.activated_at AND p.provider='paypal')
		FROM billing_subscriptions b WHERE b.provider='operator' AND b.plan_id='`+domain.BillingPlanTrial+`' ORDER BY b.activated_at DESC, b.subscription_id`, now)
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.BillingTrialRow, error) {
		var t domain.BillingTrialRow
		var slug *string
		err := row.Scan(&t.SubscriptionID, &t.Tier, &t.Subject.Kind, &t.Subject.ID, &slug, &t.AccountID, &t.StartedAt, &t.EndsAt, &t.Running, &t.Bought)
		if slug != nil {
			t.Slug = *slug
		}
		return t, err
	})
}

// BillingTrialRightsMissing checks the rights the script of 0216 gives the
// API.
func (s *PostgresStore) BillingTrialRightsMissing(ctx context.Context) ([]string, error) {
	return s.tableRightsMissing(ctx, "public.", everyTableRight("billing_trial_answers", "marketing_consents"))
}
