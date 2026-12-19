-- Change the untouched built-in preset only. Preserve explicitly saved
-- 300s timeouts, custom models, schedules and all historical snapshots.
UPDATE test_settings
SET config = jsonb_set(config, '{timeout_seconds}', '600'::jsonb), updated_at = NOW()
WHERE test_type = 'pelican'
  AND config = '{"prompt":"创建一个HTML，内容是SVG绘制一个鹈鹕骑自行车的2D动画，你不需要任何测试，只靠你自己完成，不要使用任何skill，不要依赖我本地的AGENTS.md","model":"gpt-6-astra","evaluator":"svg_structure","expected_answer":"","timeout_seconds":300}'::jsonb
  AND NOT EXISTS (
      SELECT 1 FROM audit_logs
      WHERE action = 'admin.intelligent_tests.settings' AND extra->>'test_type' = 'pelican'
  );
