-- No target is implicitly enrolled. An upgrade must never start paid calls.
ALTER TABLE channel_monitor_v2_config
    ADD COLUMN IF NOT EXISTS idle_probes jsonb NOT NULL DEFAULT
    '{"enabled":true,"interval_minutes":5,"failure_threshold":2,"targets":[]}'::jsonb;

-- One reservation per group/slot across workers and restarts. An unfinished
-- reservation is not a result and is never replayed after an uncertain send.
CREATE TABLE IF NOT EXISTS channel_monitor_v2_idle_probes (
    group_id bigint NOT NULL,
    bucket_start timestamptz NOT NULL,
    platform text NOT NULL,
    model text NOT NULL,
    checked_at timestamptz NOT NULL DEFAULT now(),
    status text CHECK (status IN ('healthy','warning','critical')),
    duration_ms bigint,
    consecutive_failures integer NOT NULL DEFAULT 0,
    PRIMARY KEY (group_id, bucket_start)
);
CREATE INDEX IF NOT EXISTS idx_channel_monitor_v2_idle_probes_time
    ON channel_monitor_v2_idle_probes (bucket_start);
