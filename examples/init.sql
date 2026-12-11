-- Synthetic example only. Use historical_end = 2026-12-01T00:00:00Z.
-- Actual production data must be aggregated independently at the user level.
CREATE TABLE historical AS
SELECT days::INTEGER AS duration_days,
       TIMESTAMPTZ '2026-12-01T00:00:00Z' AS cutoff_at,
       'u' || lpad(i::VARCHAR, 6, '0') AS user_id,
       (i % 19)::DOUBLE AS metric
FROM (VALUES (7), (14), (21)) AS d(days)
CROSS JOIN range(21000) AS u(i)
WHERE i < days * 1000;

CREATE TABLE observed (
    duration_days INTEGER NOT NULL,
    cutoff_at TIMESTAMPTZ NOT NULL,
    user_id VARCHAR NOT NULL,
    metric DOUBLE NOT NULL,
    actual_group INTEGER NOT NULL,
    PRIMARY KEY (duration_days, cutoff_at, user_id)
);
