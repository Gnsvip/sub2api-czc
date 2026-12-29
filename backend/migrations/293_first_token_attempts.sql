-- Correlation only. No command or balance is written by this subsystem.
-- Receipts may arrive before the local attempt finishes; omit incomplete rows
-- from the dashboard until the owning attempt has supplied its metadata.
CREATE TABLE IF NOT EXISTS first_token_attempts (
    attempt_id VARCHAR(160) PRIMARY KEY,
    account_id BIGINT NOT NULL,
    api_key_id BIGINT,
    request_id VARCHAR(256),
    upstream_request_id VARCHAR(256) NOT NULL DEFAULT '',
    model VARCHAR(256) NOT NULL DEFAULT '',
    requested_model VARCHAR(256) NOT NULL DEFAULT '',
    upstream_model VARCHAR(256) NOT NULL DEFAULT '',
    transport VARCHAR(4) NOT NULL DEFAULT 'http' CHECK (transport IN ('http','ws')),
    effort VARCHAR(64) NOT NULL DEFAULT '',
    first_token_ms BIGINT,
    timed_out BOOLEAN NOT NULL DEFAULT FALSE,
    cancel_requested BOOLEAN NOT NULL DEFAULT FALSE,
    cancel_confirmed BOOLEAN NOT NULL DEFAULT FALSE,
    retry BOOLEAN NOT NULL DEFAULT FALSE,
    not_sent BOOLEAN NOT NULL DEFAULT FALSE,
    billable BOOLEAN NOT NULL DEFAULT FALSE,
    completed BOOLEAN NOT NULL DEFAULT FALSE,
    -- Separate from the downstream outcome and any settlement evidence.
    upstream_completed_after_timeout BOOLEAN NOT NULL DEFAULT FALSE,
    consecutive INTEGER NOT NULL DEFAULT 0,
    canceled_reason VARCHAR(96) NOT NULL DEFAULT '',
    upstream_cost NUMERIC(20,8) CHECK (upstream_cost >= 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_first_token_created ON first_token_attempts(created_at);
CREATE UNIQUE INDEX IF NOT EXISTS idx_first_token_billable
    ON first_token_attempts(api_key_id, request_id) WHERE billable;
CREATE UNIQUE INDEX IF NOT EXISTS idx_first_token_paid_receipt
    ON first_token_attempts(account_id, upstream_request_id)
    WHERE upstream_cost > 0 AND upstream_request_id <> '';

-- This hop's authenticated inbound attempt is distinct from every outbound
-- attempt it may make. The same credential may never rebind a receipt.
CREATE TABLE IF NOT EXISTS first_token_relay_bindings (
    api_key_id BIGINT NOT NULL,
    attempt_id VARCHAR(160) NOT NULL,
    request_id VARCHAR(256) NOT NULL,
    ws_request_id VARCHAR(256),
    completed_after_timeout BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (api_key_id, attempt_id),
    UNIQUE (api_key_id, request_id)
);
CREATE INDEX IF NOT EXISTS idx_first_token_relay_created ON first_token_relay_bindings(created_at);
CREATE UNIQUE INDEX IF NOT EXISTS idx_first_token_relay_ws_request
    ON first_token_relay_bindings(api_key_id, ws_request_id) WHERE ws_request_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS first_token_request_claims (
    api_key_id BIGINT NOT NULL,
    key_hash CHAR(64) NOT NULL,
    payload_hash CHAR(64) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (api_key_id, key_hash)
);
CREATE INDEX IF NOT EXISTS idx_first_token_claims_created ON first_token_request_claims(created_at);
