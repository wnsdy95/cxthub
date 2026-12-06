-- 0192: custom contracts. An enterprise that pays by invoice, under a
-- contract for at least 5 bundles (50 seats) and an annual term, has its
-- Enterprise plan recorded by the operator with cxt-admin billing-contract
-- instead of a PayPal checkout. The plan itself is an operator grant in
-- billing_subscriptions (provider 'operator', plan 'contract', tier
-- 'enterprise', interval 'annual', current_period_end the end of the term);
-- these tables add what a grant does not hold. The operator writes them,
-- with the migration principal's credential; the API only reads the first
-- two.
--
-- billing_contracts names the grant's contract: its reference (the contract
-- or purchase order number the invoices quote), when its term began, and
-- optionally the storage agreed. Enterprise has no storage limit; the agreed
-- storage moves the operator's alert, which otherwise fires past 400 GiB for
-- each bundle, for an enterprise that holds more than 1 TiB by contract.
--
-- billing_contract_invoices records each invoice the operator sent by hand
-- outside CXTHub, and when it was paid or voided. An invoice is due 30 days
-- after it is issued (net 30). One unpaid and not voided 30 days past its due
-- date freezes the enterprise's settings, as a lapsed plan does; sign-ins and
-- data are untouched.
--
-- billing_contract_events is the contract's history, append-only: every
-- record, renewal, end, invoice, payment and void, who made it, and what it
-- changed. None of the three tables is ever deleted from.
CREATE TABLE billing_contracts (
    subscription_id TEXT        PRIMARY KEY REFERENCES billing_subscriptions (subscription_id),
    reference       TEXT        NOT NULL CHECK (reference ~ '^[A-Za-z0-9][A-Za-z0-9._/-]{0,63}$'),
    storage_bytes   BIGINT      CHECK (storage_bytes IS NULL OR storage_bytes > 0),
    term_start      TIMESTAMPTZ NOT NULL,
    created_by      TEXT        NOT NULL CHECK (btrim(created_by) <> ''),
    created_at      TIMESTAMPTZ NOT NULL,
    updated_at      TIMESTAMPTZ NOT NULL
);

CREATE TABLE billing_contract_invoices (
    id               TEXT        PRIMARY KEY CHECK (id ~ '^inv_[0-9a-f]{32}$'),
    subscription_id  TEXT        NOT NULL REFERENCES billing_contracts (subscription_id),
    reference        TEXT        NOT NULL CHECK (reference ~ '^[A-Za-z0-9][A-Za-z0-9._/-]{0,63}$'),
    amount_cents     BIGINT      NOT NULL CHECK (amount_cents > 0),
    issued_at        TIMESTAMPTZ NOT NULL,
    due_at           TIMESTAMPTZ NOT NULL CHECK (due_at > issued_at),
    paid_at          TIMESTAMPTZ CHECK (paid_at IS NULL OR paid_at >= issued_at),
    paid_recorded_by TEXT        CHECK ((paid_at IS NULL) = (paid_recorded_by IS NULL) AND (paid_recorded_by IS NULL OR btrim(paid_recorded_by) <> '')),
    voided_at        TIMESTAMPTZ,
    voided_by        TEXT        CHECK ((voided_at IS NULL) = (voided_by IS NULL) AND (voided_by IS NULL OR btrim(voided_by) <> '')),
    recorded_by      TEXT        NOT NULL CHECK (btrim(recorded_by) <> ''),
    created_at       TIMESTAMPTZ NOT NULL,
    UNIQUE (subscription_id, reference),
    CHECK (paid_at IS NULL OR voided_at IS NULL)
);

-- The settings gate and the billing pass read an enterprise's open invoices.
CREATE INDEX billing_contract_invoices_open ON billing_contract_invoices (subscription_id, due_at) WHERE paid_at IS NULL AND voided_at IS NULL;

CREATE TABLE billing_contract_events (
    id              TEXT        PRIMARY KEY CHECK (id ~ '^cev_[0-9a-f]{32}$'),
    seq             BIGINT      GENERATED ALWAYS AS IDENTITY UNIQUE,
    subscription_id TEXT        NOT NULL REFERENCES billing_contracts (subscription_id),
    invoice_id      TEXT        REFERENCES billing_contract_invoices (id),
    action          TEXT        NOT NULL CHECK (action IN ('recorded', 'renewed', 'ended', 'invoice_recorded', 'invoice_paid', 'invoice_voided')),
    actor           TEXT        NOT NULL CHECK (btrim(actor) <> ''),
    before          JSONB,
    after           JSONB       NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL
);

CREATE INDEX billing_contract_events_contract ON billing_contract_events (subscription_id, seq);
