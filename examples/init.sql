-- Synthetic example only. Use historical_end = 2026-12-01T00:00:00Z.
-- Actual production data must be aggregated independently at the user level.
-- pre_metric is used when CUPED is enabled and must be measured strictly before experiment start.
CREATE TABLE historical AS
SELECT days::INTEGER AS duration_days,
       TIMESTAMPTZ '2026-12-01T00:00:00Z' AS cutoff_at,
       'u' || lpad(i::VARCHAR, 6, '0') AS user_id,
       ((i % 19) * 1.5 + ((i * 7) % 5))::DOUBLE AS metric,
       (i % 19)::DOUBLE AS pre_metric
FROM (VALUES (7), (14), (21)) AS d(days)
CROSS JOIN range(21000) AS u(i)
WHERE i < days * 1000;

CREATE TABLE observed (
    duration_days INTEGER NOT NULL,
    cutoff_at TIMESTAMPTZ NOT NULL,
    user_id VARCHAR NOT NULL,
    metric DOUBLE NOT NULL,
    pre_metric DOUBLE,
    actual_group INTEGER NOT NULL,
    -- One element per 24 hours since start. NULL before assignment, 0 on days without sales.
    daily_values DOUBLE[],
    PRIMARY KEY (duration_days, cutoff_at, user_id)
);
