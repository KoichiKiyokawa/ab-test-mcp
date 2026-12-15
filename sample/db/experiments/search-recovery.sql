-- Local demo only. Never replace an experiment's registered plan or salt.
INSERT INTO ab_test_experiments (experiment_id, placement, salt, group_count, active, starts_at)
SELECT 'search-recovery-demo', 'search-recovery', lower(hex(randomblob(16))), 2, 1, 0
WHERE NOT EXISTS (
  SELECT 1 FROM ab_test_experiments WHERE placement = 'search-recovery'
)
ON CONFLICT DO NOTHING;
