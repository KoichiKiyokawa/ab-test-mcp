INSERT INTO ab_test_experiments (experiment_id, placement, salt, group_count, active, starts_at)
SELECT 'order-again-demo', 'order-again', lower(hex(randomblob(16))), 2, 1, 0
WHERE NOT EXISTS (
  SELECT 1 FROM ab_test_experiments WHERE placement = 'order-again'
)
ON CONFLICT DO NOTHING;
