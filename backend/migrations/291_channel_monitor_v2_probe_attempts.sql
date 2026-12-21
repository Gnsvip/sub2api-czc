-- Keep diagnostics on the reservation so they share the existing retention
-- and are committed atomically with the single outcome for the whole round.
ALTER TABLE channel_monitor_v2_idle_probes
    ADD COLUMN IF NOT EXISTS attempts jsonb NOT NULL DEFAULT '[]'::jsonb;
