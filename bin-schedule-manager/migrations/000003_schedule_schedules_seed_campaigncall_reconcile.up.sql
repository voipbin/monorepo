-- DESTRUCTIVE: INSERT SELECT seed of one platform schedule, guarded by a name check
-- Adds the schedule that lets bin-campaign-manager finish campaign calls whose end was lost. It inserts
-- only when no platform row (nil customer) has the name, so a renamed, disabled or soft deleted row is
-- left untouched and a second run adds nothing.
INSERT INTO schedule_schedules (
  id, customer_id, name, detail, type, cron,
  target_queue, target_uri, target_method, target_data_type, target_data,
  timeout_ms, retry_max, enabled, tm_next_run, tm_create, tm_update
)
SELECT
  UNHEX(REPLACE(UUID(), '-', '')), UNHEX('00000000000000000000000000000000'), 'campaigncall-reconcile',
  'Finish campaign calls whose end was lost and stop the campaigns left stopping', 'rpc', '*/5 * * * *',
  'bin-manager.campaign-manager.request', '/v1/campaigncalls/reconcile', 'POST', 'application/json', JSON_OBJECT(),
  120000, 0, 1, NULL, UTC_TIMESTAMP(6), UTC_TIMESTAMP(6)
FROM DUAL
WHERE NOT EXISTS (
  SELECT 1 FROM schedule_schedules
  WHERE name = 'campaigncall-reconcile' AND customer_id = UNHEX('00000000000000000000000000000000')
);
