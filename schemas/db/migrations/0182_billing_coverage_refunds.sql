-- 0182: an organization's own plan ends when its enterprise's plan covers it,
-- and what is left of it is refunded.
--
-- An organization that joins an enterprise on Enterprise is on Enterprise at
-- once. Its own subscription (Pro) ends there and then: ended_at is when it
-- stopped entitling, whatever its provider says afterwards (a webhook or a
-- read of the subscription never brings it back). The organization is then
-- on Free when it leaves the enterprise.
--
-- What was paid for the rest of the period is refunded, by the day, from the
-- last payment: billing_coverage_refunds keeps one row for each subscription
-- ended so, which billing's periodic pass settles at the provider (pending),
-- and then records as refunded, as none (nothing paid for the rest of the
-- period, or a grant), or as manual (the provider no longer refunds the
-- payment, 180 days after it, or refused; the operator refunds by hand).
--
-- billing_state also keeps when the operator was last told about each
-- subject ('alerted:' and the subject), so that billing tells about one at
-- most once a day, across restarts and processes.
--
-- It changes no row: no subscription has ended_at, and the table is empty.
ALTER TABLE billing_subscriptions ADD COLUMN ended_at TIMESTAMPTZ;

-- The PayPal environment a subscription was made in (sandbox or live), so
-- that one made in the other environment, which the configured PayPal no
-- longer knows (a sandbox subscription after the switch to live), is ended
-- with nothing to refund rather than kept entitling and asked about. Rows
-- made before it have none; billing gives them its environment while it
-- runs in sandbox.
ALTER TABLE billing_subscriptions ADD COLUMN paypal_env TEXT CHECK (paypal_env IN ('sandbox', 'live'));

CREATE TABLE billing_coverage_refunds (
    provider        TEXT        NOT NULL,
    subscription_id TEXT        NOT NULL,
    subject_kind    TEXT        NOT NULL CHECK (subject_kind = 'namespace'),
    subject_id      TEXT        NOT NULL,
    enterprise_id   TEXT        NOT NULL CHECK (btrim(enterprise_id) <> ''),
    ended_at        TIMESTAMPTZ NOT NULL,
    state           TEXT        NOT NULL CHECK (state IN ('pending', 'refunded', 'none', 'manual')),
    capture_id      TEXT,
    currency        TEXT CHECK (currency ~ '^[A-Z]{3}$'),
    paid_cents      BIGINT CHECK (paid_cents >= 0),
    refund_cents    BIGINT CHECK (refund_cents >= 0),
    refund_id       TEXT,
    period_start    TIMESTAMPTZ,
    period_end      TIMESTAMPTZ,
    attempts        INTEGER     NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    -- A pass that settles a refund claims it until then, so that two
    -- processes never settle one refund at once.
    claimed_until   TIMESTAMPTZ,
    last_error      TEXT,
    created_at      TIMESTAMPTZ NOT NULL,
    updated_at      TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (provider, subscription_id),
    FOREIGN KEY (provider, subscription_id) REFERENCES billing_subscriptions (provider, subscription_id),
    CHECK (state <> 'refunded' OR (refund_id IS NOT NULL AND refund_cents > 0))
);

-- The periodic pass settles the pending ones, oldest first.
CREATE INDEX billing_coverage_refunds_pending ON billing_coverage_refunds (updated_at) WHERE state = 'pending';
-- The billing page shows a space its latest one.
CREATE INDEX billing_coverage_refunds_subject ON billing_coverage_refunds (subject_kind, subject_id, created_at DESC);

-- The operator's alerts, once a day a subject (see above). The table holds
-- one row when this runs; its check is replaced in place.
ALTER TABLE billing_state DROP CONSTRAINT billing_state_key_check,
  ADD CONSTRAINT billing_state_key_check CHECK (key = 'started_at' OR key ~ '^alerted:[a-z]+:[A-Za-z0-9_.:-]+$');
