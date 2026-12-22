-- Display only. Orders without a row retain the original "模型服务" label.
CREATE TABLE IF NOT EXISTS payment_order_contents (
    order_id BIGINT PRIMARY KEY REFERENCES payment_orders(id) ON DELETE CASCADE,
    content VARCHAR(40) NOT NULL CHECK (btrim(content) <> '')
);
