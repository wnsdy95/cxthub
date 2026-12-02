-- 0173: billing. The plans a space buys from a payment provider (PayPal) or
-- is granted by the operator, the provider events the server has processed,
-- when billing started, and the storage plans billing puts on spaces.
--
-- A subscription belongs to one subject, never to the person who paid: a
-- namespace (a personal space or an organization: Basic or Pro) or an
-- enterprise account (Enterprise, whose organizations share its storage).
-- subject_kind and subject_id name it; the server put the same subject into
-- the provider's custom_id at checkout, and it never changes. created_by is
-- the account that bought it, kept when that account stops managing the
-- subject, so that the others are told to replace its payment.
--
-- A row is what the server last read from the provider; the provider is its
-- only source. A checkout stores the subscription it created
-- (APPROVAL_PENDING); a confirmation, a webhook and the periodic refresh each
-- read it again and replace the row. tier, billing_interval, quantity and
-- promo follow from the provider plan the subscription is on, never from a
-- client. quantity is 1 on Basic and Pro (no quantity) and the number of
-- ten-person bundles on Enterprise. current_period_end is the end of the
-- period paid for (or of the trial), kept when a cancelled subscription no
-- longer has a next billing time, so that it keeps its tier until then.
-- activated_at is when the server first saw it active: a subject that has
-- had one never gets the launch promotion again. shortfall_due_at is set on
-- an Enterprise subscription whose bundles no longer cover its people: the
-- payment by which they should.
--
-- provider 'operator' is a plan the operator granted with cxt-admin, without
-- payment: subscription_id is the grant's own ID, current_period_end when it
-- ends (NULL: no end), and the server never asks a provider about it.
CREATE TABLE billing_subscriptions (
    provider           TEXT        NOT NULL CHECK (provider IN ('paypal', 'operator')),
    subscription_id    TEXT        NOT NULL UNIQUE CHECK (subscription_id ~ '^[A-Za-z0-9-]{1,64}$'),
    subject_kind       TEXT        NOT NULL CHECK (subject_kind IN ('namespace', 'enterprise')),
    subject_id         TEXT        NOT NULL CHECK (subject_id ~ '^[^:[:space:]]{1,100}$'),
    created_by         TEXT        NOT NULL CHECK (btrim(created_by) <> ''),
    plan_id            TEXT        NOT NULL,
    tier               TEXT        NOT NULL CHECK (tier IN ('basic', 'pro', 'enterprise')),
    billing_interval   TEXT        NOT NULL CHECK (billing_interval IN ('monthly', 'annual')),
    quantity           INTEGER     NOT NULL CHECK (quantity BETWEEN 1 AND 1000),
    status             TEXT        NOT NULL CHECK (status IN ('APPROVAL_PENDING', 'APPROVED', 'ACTIVE', 'SUSPENDED', 'CANCELLED', 'EXPIRED')),
    current_period_end TIMESTAMPTZ,
    promo              BOOLEAN     NOT NULL,
    activated_at       TIMESTAMPTZ,
    shortfall_due_at   TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL,
    updated_at         TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (provider, subscription_id),
    CHECK ((subject_kind = 'enterprise') = (tier = 'enterprise') OR provider = 'operator')
);

-- A subject's subscriptions are read on every billing page and policy pass.
CREATE INDEX billing_subscriptions_subject ON billing_subscriptions (subject_kind, subject_id, status);

-- A subject has one active subscription. A second one that activates (two
-- checkouts approved, an old approval link used) is refused by this index
-- however the two arrive, and the server cancels it at the provider.
CREATE UNIQUE INDEX billing_subscriptions_one_active ON billing_subscriptions (subject_kind, subject_id) WHERE status = 'ACTIVE';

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

-- When billing first ran on this database: enterprises created before it
-- keep their settings open for a grace period without a subscription.
CREATE TABLE billing_state (
    key   TEXT        PRIMARY KEY CHECK (key IN ('started_at')),
    value TIMESTAMPTZ NOT NULL
);

-- The storage plans billing puts on a space: free, basic, pro, and
-- enterprise_pool (an organization of an enterprise on Enterprise, holding
-- the enterprise's bundles together with its other organizations). team and
-- enterprise stay what the operator provisions. The quota trigger
-- (cxt_storage_check) caps a plan without pay-as-you-go at its included
-- bytes, which is what every billing plan is.
ALTER TABLE storage_accounts DROP CONSTRAINT storage_accounts_plan_check;
ALTER TABLE storage_accounts ADD CONSTRAINT storage_accounts_plan_check
    CHECK (plan IN ('free', 'team', 'enterprise', 'basic', 'pro', 'enterprise_pool'));
ALTER TABLE storage_accounts ADD CONSTRAINT storage_accounts_billing_plan
    CHECK (plan IS NULL OR plan NOT IN ('basic', 'pro', 'enterprise_pool') OR (NOT payg AND included_bytes > 0));
