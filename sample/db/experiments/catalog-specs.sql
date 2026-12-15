INSERT INTO ab_test_experiments (experiment_id, placement, salt, group_count, active, starts_at)
SELECT 'catalog-specs-demo', 'catalog-specs', lower(hex(randomblob(16))), 2, 1, 0
WHERE NOT EXISTS (
  SELECT 1 FROM ab_test_experiments WHERE placement = 'catalog-specs'
)
ON CONFLICT DO NOTHING;
