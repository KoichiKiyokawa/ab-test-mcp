-- Local demo only. Preserve the original salt and assignments on repeated runs.
INSERT INTO ab_test_experiments (experiment_id, placement, salt, group_count, active, starts_at)
SELECT 'guest-path-demo', 'guest-path', lower(hex(randomblob(16))), 2, 1, 0
WHERE NOT EXISTS (
  SELECT 1 FROM ab_test_experiments WHERE placement = 'guest-path'
)
ON CONFLICT DO NOTHING;
