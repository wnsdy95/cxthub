-- 0173: billing. The paid plans an account buys from a payment provider
-- (PayPal), the provider events the server has processed, and the storage
-- plans billing puts on the spaces an account owns.
--
-- A subscription row is what the server last read from the provider about
-- one provider subscription; the provider is its only source. A checkout
-- stores the subscription it created (APPROVAL_PENDING); a confirmation after
-- the subscriber's approval, a webhook and the periodic refresh each read the
-- subscription again from the provider and replace the row. account_id is the
-- account the server created the subscription for, which the server also put
-- into the provider's custom_id; it never changes. tier, billing_interval,
-- quantity and promo follow from the provider plan the subscription is on,
-- never from a client: the server maps each of its twelve configured plan IDs
-- to them. current_period_end is the end of the period paid for (or of the
-- trial), kept when a cancelled subscription no longer has a next billing
-- time, so that a cancelled subscription keeps its tier until then.
-- activated_at is when the server first saw the subscription active; an
-- account that has had one never gets the launch promotion again.
-- promo_ends_at is the first renewal of a subscription activated on a
-- promotion plan: until then people added cost nothing more and the
-- promotion's cap on people applies. It stays when the subscription moves to
-- a regular plan.
CREATE TABLE billing_subscriptions (
    provider           TEXT        NOT NULL CHECK (provider IN ('paypal')),
    subscription_id    TEXT        NOT NULL UNIQUE CHECK (subscription_id ~ '^[A-Za-z0-9-]{1,64}$'),
    account_id         TEXT        NOT NULL REFERENCES users(id),
    plan_id            TEXT        NOT NULL CHECK (plan_id ~ '^[A-Za-z0-9-]{1,64}$'),
    tier               TEXT        NOT NULL CHECK (tier IN ('basic', 'pro', 'unlimited')),
    billing_interval   TEXT        NOT NULL CHECK (billing_interval IN ('monthly', 'annual')),
    quantity           INTEGER     NOT NULL CHECK (quantity BETWEEN 1 AND 1000),
    status             TEXT        NOT NULL CHECK (status IN ('APPROVAL_PENDING', 'APPROVED', 'ACTIVE', 'SUSPENDED', 'CANCELLED', 'EXPIRED')),
    current_period_end TIMESTAMPTZ,
    promo              BOOLEAN     NOT NULL,
    activated_at       TIMESTAMPTZ,
    promo_ends_at      TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL,
    updated_at         TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (provider, subscription_id)
);

-- An account's subscriptions are read on every billing page and seat check.
CREATE INDEX billing_subscriptions_account ON billing_subscriptions (account_id, status);

-- An account has one active subscription. A second subscription that
-- activates (two checkouts approved, an old approval link used) is refused
-- by this index however the two arrive, and the server cancels it at the
-- provider.
CREATE UNIQUE INDEX billing_subscriptions_one_active ON billing_subscriptions (account_id) WHERE status = 'ACTIVE';

-- The provider events the server has processed, by the provider's event ID.
-- The provider delivers an event again until it is answered, and may deliver
-- it twice; a stored ID is answered without being processed again. Events
-- older than the provider's retry window are deleted by the server.
CREATE TABLE billing_events (
    provider    TEXT        NOT NULL CHECK (provider IN ('paypal')),
    event_id    TEXT        NOT NULL CHECK (event_id ~ '^[A-Za-z0-9-]{1,128}$'),
    event_type  TEXT        NOT NULL CHECK (event_type ~ '^[A-Z0-9_.-]{1,128}$'),
    resource_id TEXT        NOT NULL DEFAULT '' CHECK (resource_id ~ '^[A-Za-z0-9-]{0,64}$'),
    received_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (provider, event_id)
);

CREATE INDEX billing_events_received ON billing_events (received_at);

-- The storage plans billing puts on a space: free, basic, pro, unlimited.
-- team and enterprise stay what the operator provisions. The quota trigger
-- (cxt_storage_check) caps a plan without pay-as-you-go at its included bytes,
-- which is what every billing plan is.
ALTER TABLE storage_accounts DROP CONSTRAINT storage_accounts_plan_check;
ALTER TABLE storage_accounts ADD CONSTRAINT storage_accounts_plan_check
    CHECK (plan IN ('free', 'team', 'enterprise', 'basic', 'pro', 'unlimited'));
ALTER TABLE storage_accounts ADD CONSTRAINT storage_accounts_billing_plan
    CHECK (plan IS NULL OR plan NOT IN ('basic', 'pro', 'unlimited') OR (NOT payg AND included_bytes > 0));
