-- Monetary values are CNY fen. A rejected application releases its reservation.
CREATE TABLE IF NOT EXISTS payment_invoices (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    request_id UUID NOT NULL,
    amount_fen BIGINT NOT NULL CHECK (amount_fen >= 50000),
    -- Collected separately by support, never deducted from the user's balance.
    fee_fen BIGINT GENERATED ALWAYS AS (ROUND(amount_fen * 0.04)::bigint) STORED,
    email VARCHAR(254) NOT NULL,
    buyer_type VARCHAR(10) NOT NULL CHECK (buyer_type IN ('company','personal')),
    invoice_type VARCHAR(10) NOT NULL CHECK (invoice_type IN ('ordinary','special')),
    title VARCHAR(150) NOT NULL,
    tax_id VARCHAR(32) NOT NULL DEFAULT '',
    remark VARCHAR(300) NOT NULL DEFAULT '',
    status VARCHAR(10) NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','issued','rejected')),
    reply VARCHAR(300) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    reviewed_at TIMESTAMPTZ,
    UNIQUE (user_id, request_id),
    CHECK ((buyer_type = 'personal' AND invoice_type = 'ordinary' AND tax_id = '')
        OR (buyer_type = 'company' AND tax_id <> ''))
);
CREATE INDEX IF NOT EXISTS idx_payment_invoices_user ON payment_invoices (user_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_payment_invoices_status ON payment_invoices (status, id DESC);
