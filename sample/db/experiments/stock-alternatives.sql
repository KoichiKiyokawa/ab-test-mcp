INSERT INTO ab_test_experiments (experiment_id, placement, salt, group_count, active, starts_at)
SELECT 'stock-alternatives-demo', 'stock-alternatives', lower(hex(randomblob(16))), 2, 1, 0
WHERE NOT EXISTS (
  SELECT 1 FROM ab_test_experiments WHERE placement = 'stock-alternatives'
)
ON CONFLICT DO NOTHING;
