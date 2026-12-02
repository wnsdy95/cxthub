-- 0174: billing units (user decision, 2026-12-02). Basic is bought for one
-- repository, Pro for one organization, Enterprise for one enterprise
-- account; a personal space buys no plan of its own. A subscription row can
-- now name a repository (subject_kind 'repository', subject_id the
-- repositories.id, which a repository keeps when it moves).
--
-- A live subscription (pending, approved, active or suspended) follows the
-- units: Basic on a repository, Pro on a namespace, Enterprise on an
-- enterprise account. Whether a namespace is an organization is checked by
-- the server, as it needs another table. An ended subscription keeps what it
-- was, so that the rows written before this release stay as they are.
--
-- It changes no row and destroys nothing.
ALTER TABLE billing_subscriptions DROP CONSTRAINT billing_subscriptions_subject_kind_check;
ALTER TABLE billing_subscriptions ADD CONSTRAINT billing_subscriptions_subject_kind_check
    CHECK (subject_kind IN ('namespace', 'enterprise', 'repository'));

ALTER TABLE billing_subscriptions DROP CONSTRAINT billing_subscriptions_check;
ALTER TABLE billing_subscriptions ADD CONSTRAINT billing_subscriptions_unit CHECK (
    status IN ('CANCELLED', 'EXPIRED')
    OR (subject_kind = 'repository' AND tier = 'basic')
    OR (subject_kind = 'namespace' AND tier = 'pro')
    OR (subject_kind = 'enterprise' AND tier = 'enterprise'));
