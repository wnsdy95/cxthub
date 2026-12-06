-- 0189: custom contracts. An enterprise that pays by invoice, on an annual
-- contract of at least five bundles (50 people), has its Enterprise plan
-- recorded by the operator with cxt-admin billing-contract instead of a
-- PayPal checkout. The plan itself is an operator grant in
-- billing_subscriptions (provider 'operator', tier 'enterprise', interval
-- 'annual', current_period_end the end of the contract's term); these tables
-- add what a grant does not hold.
--
-- billing_contracts names the grant's contract: its reference (the contract
-- or purchase order number the invoices quote) and, optionally, the storage
-- agreed for the enterprise. Enterprise has no storage limit; the agreed
-- storage moves the operator's alert, which otherwise fires past 400 GiB for
-- each bundle, for an enterprise that holds more than 1 TiB by contract.
--
-- billing_contract_invoices records each invoice the operator sent by hand
-- outside CXTHub, and when it was paid. An invoice is due 30 days after it is
-- issued (net 30). One unpaid 30 days past its due date freezes the
-- enterprise's settings, as a lapsed plan does; sign-ins and data are
-- untouched. Neither table is ever deleted from: they are the record of what
-- was agreed and paid.
CREATE TABLE billing_contracts (
    subscription_id TEXT        PRIMARY KEY REFERENCES billing_subscriptions (subscription_id),
    reference       TEXT        NOT NULL CHECK (reference ~ '^[A-Za-z0-9][A-Za-z0-9._/-]{0,63}$'),
    storage_bytes   BIGINT      CHECK (storage_bytes IS NULL OR storage_bytes > 0),
    created_by      TEXT        NOT NULL CHECK (btrim(created_by) <> ''),
    created_at      TIMESTAMPTZ NOT NULL,
    updated_at      TIMESTAMPTZ NOT NULL
);

CREATE TABLE billing_contract_invoices (
    id              TEXT        PRIMARY KEY CHECK (id ~ '^inv_[0-9a-f]{32}$'),
    subscription_id TEXT        NOT NULL REFERENCES billing_contracts (subscription_id),
    reference       TEXT        NOT NULL CHECK (reference ~ '^[A-Za-z0-9][A-Za-z0-9._/-]{0,63}$'),
    amount_cents    BIGINT      NOT NULL CHECK (amount_cents > 0),
    issued_at       TIMESTAMPTZ NOT NULL,
    due_at          TIMESTAMPTZ NOT NULL CHECK (due_at > issued_at),
    paid_at         TIMESTAMPTZ CHECK (paid_at IS NULL OR paid_at >= issued_at),
    recorded_by     TEXT        NOT NULL CHECK (btrim(recorded_by) <> ''),
    paid_recorded_by TEXT       CHECK ((paid_at IS NULL) = (paid_recorded_by IS NULL) AND (paid_recorded_by IS NULL OR btrim(paid_recorded_by) <> '')),
    created_at      TIMESTAMPTZ NOT NULL,
    UNIQUE (subscription_id, reference)
);

-- The settings gate reads a contract's unpaid invoices.
CREATE INDEX billing_contract_invoices_unpaid ON billing_contract_invoices (subscription_id, due_at) WHERE paid_at IS NULL;
