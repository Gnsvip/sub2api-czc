//go:build unit

package repository

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// 只使用显式指定的隔离测试数据库，每次创建并清理独立 schema。
func scopedAdminKeyTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("SCOPED_ADMIN_TEST_DSN")
	if dsn == "" {
		t.Skip("需要独立 SCOPED_ADMIN_TEST_DSN")
	}
	base, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	schema := fmt.Sprintf("scoped_admin_test_%d", time.Now().UnixNano())
	_, err = base.Exec(`CREATE SCHEMA ` + schema)
	require.NoError(t, err)
	db, err := sql.Open("postgres", dsn+" search_path="+schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = db.Close()
		_, _ = base.Exec(`DROP SCHEMA ` + schema + ` CASCADE`)
		_ = base.Close()
	})
	_, err = db.Exec(`CREATE TABLE users(id BIGINT PRIMARY KEY); INSERT INTO users(id) VALUES(9)`)
	require.NoError(t, err)
	migration, err := os.ReadFile(filepath.Join("..", "..", "migrations", "247_scoped_admin_api_keys.sql"))
	require.NoError(t, err)
	_, err = db.Exec(string(migration))
	require.NoError(t, err)
	return db
}

func TestScopedAdminKeyPostgresDeleteRecordPreservesHistory(t *testing.T) {
	db := scopedAdminKeyTestDB(t)
	repo := NewScopedAdminKeyRepository(db)
	settings := service.NewSettingService(nil, nil)
	settings.SetScopedAdminKeyRepository(repo)
	ctx := context.Background()
	key, item, err := settings.CreateScopedAdminKey(ctx, service.ScopedAdminKeyInput{Name: "待移除记录", Enabled: true}, 9)
	require.NoError(t, err)

	// 使用真实审计表，检查列表移除不会删除或改写历史日志。
	migration, err := os.ReadFile(filepath.Join("..", "..", "migrations", "180_audit_logs.sql"))
	require.NoError(t, err)
	_, err = db.Exec(string(migration))
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO audit_logs(actor_user_id, auth_method, action, extra) VALUES(9, 'admin_api_key', 'admin.accounts.update', jsonb_build_object('admin_key_id', $1::text))`, item.ID)
	require.NoError(t, err)
	var historyBefore, historyAfter string
	require.NoError(t, db.QueryRow(`SELECT row_to_json(audit_logs)::text FROM audit_logs`).Scan(&historyBefore))

	// 未撤销的 Key 即使直接调用接口也不能被隐藏，停用也不能替代撤销。
	require.ErrorIs(t, settings.DeleteScopedAdminKeyRecord(ctx, item.ID), service.ErrScopedAdminKeyNotFound)
	_, err = settings.AuthenticateScopedAdminKey(ctx, key, "192.0.2.1")
	require.NoError(t, err)
	input := item.ScopedAdminKeyInput
	input.Enabled = false
	_, err = settings.UpdateScopedAdminKey(ctx, item.ID, input)
	require.NoError(t, err)
	require.ErrorIs(t, settings.DeleteScopedAdminKeyRecord(ctx, item.ID), service.ErrScopedAdminKeyNotFound)
	require.NoError(t, settings.RevokeScopedAdminKey(ctx, item.ID))
	items, err := settings.ListScopedAdminKeys(ctx)
	require.NoError(t, err)
	require.Len(t, items, 1, "撤销仍保留在列表")

	require.NoError(t, settings.DeleteScopedAdminKeyRecord(ctx, item.ID))
	items, err = settings.ListScopedAdminKeys(ctx)
	require.NoError(t, err)
	require.Empty(t, items, "重新读取列表仍应隐藏")
	stored, err := repo.GetScopedAdminKey(ctx, item.ID)
	require.NoError(t, err, "底层记录保留以供追溯")
	require.NotNil(t, stored.RevokedAt)
	require.Equal(t, item.Name, stored.Name)
	require.NoError(t, db.QueryRow(`SELECT row_to_json(audit_logs)::text FROM audit_logs`).Scan(&historyAfter))
	require.Equal(t, historyBefore, historyAfter)
	_, err = settings.AuthenticateScopedAdminKey(ctx, key, "192.0.2.1")
	require.ErrorIs(t, err, service.ErrScopedAdminKeyInvalid)
	_, err = settings.UpdateScopedAdminKey(ctx, item.ID, input)
	require.ErrorIs(t, err, service.ErrScopedAdminKeyNotFound)
	_, _, err = settings.RotateScopedAdminKey(ctx, item.ID)
	require.ErrorIs(t, err, service.ErrScopedAdminKeyNotFound)
	require.ErrorIs(t, settings.DeleteScopedAdminKeyRecord(ctx, item.ID), service.ErrScopedAdminKeyNotFound)
	require.ErrorIs(t, settings.DeleteScopedAdminKeyRecord(ctx, "不存在的Key"), service.ErrScopedAdminKeyNotFound)
}

func TestScopedAdminKeyPostgresMigrationAndLifecycle(t *testing.T) {
	db := scopedAdminKeyTestDB(t)
	repo := NewScopedAdminKeyRepository(db)
	settings := service.NewSettingService(nil, nil)
	settings.SetScopedAdminKeyRepository(repo)
	ctx := context.Background()
	input := service.ScopedAdminKeyInput{Name: "隔离数据库验收", Enabled: true, AllowedIPs: []string{"192.0.2.0/24"}, Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"accounts.read"}, GroupIDs: []int64{1}, AccountTypes: []string{"oauth"}}}}}
	key, item, err := settings.CreateScopedAdminKey(ctx, input, 9)
	require.NoError(t, err)
	stored, err := repo.GetScopedAdminKey(ctx, item.ID)
	require.NoError(t, err)
	require.NotEqual(t, key, stored.Hash)
	require.Len(t, stored.Hash, 64)
	_, err = settings.AuthenticateScopedAdminKey(ctx, key, "192.0.2.9")
	require.NoError(t, err, "真实 PostgreSQL 时间精度下 CAS 应能成功")
	_, err = settings.AuthenticateScopedAdminKey(ctx, key, "198.51.100.9")
	require.Error(t, err)

	// 读出策略之后发生收权，旧读取不得通过准入 CAS。
	observed, err := repo.GetScopedAdminKey(ctx, item.ID)
	require.NoError(t, err)
	input.Policy = adminaccess.Policy{}
	_, err = settings.UpdateScopedAdminKey(ctx, item.ID, input)
	require.NoError(t, err)
	require.Error(t, repo.TouchScopedAdminKey(ctx, observed.ID, observed.Hash, observed.UpdatedAt, "192.0.2.9", time.Now().UTC()))
	authenticated, err := settings.AuthenticateScopedAdminKey(ctx, key, "192.0.2.9")
	require.NoError(t, err)
	require.False(t, adminaccess.RouteAllowed(authenticated.Policy, "GET", "/api/v1/admin/accounts"))

	rotated, _, err := settings.RotateScopedAdminKey(ctx, item.ID)
	require.NoError(t, err)
	_, err = settings.AuthenticateScopedAdminKey(ctx, key, "192.0.2.9")
	require.Error(t, err)
	_, err = settings.AuthenticateScopedAdminKey(ctx, rotated, "192.0.2.9")
	require.NoError(t, err)
	input.Enabled = false
	_, err = settings.UpdateScopedAdminKey(ctx, item.ID, input)
	require.NoError(t, err)
	_, err = settings.AuthenticateScopedAdminKey(ctx, rotated, "192.0.2.9")
	require.Error(t, err)
	require.NoError(t, settings.RevokeScopedAdminKey(ctx, item.ID))
	input.Enabled = true
	_, err = settings.UpdateScopedAdminKey(ctx, item.ID, input)
	require.ErrorIs(t, err, service.ErrScopedAdminKeyNotFound)
	_, _, err = settings.RotateScopedAdminKey(ctx, item.ID)
	require.ErrorIs(t, err, service.ErrScopedAdminKeyNotFound)
}

func TestAdminFullAccessPostgresStaleEditCannotRestorePrivileges(t *testing.T) {
	db := scopedAdminKeyTestDB(t)
	repo := NewScopedAdminKeyRepository(db)
	settings := service.NewSettingService(nil, nil)
	settings.SetScopedAdminKeyRepository(repo)
	ctx := context.Background()
	key, item, err := settings.CreateScopedAdminKey(ctx, service.ScopedAdminKeyInput{Name: "兼容", Enabled: true, ConfirmFullAccess: true, Policy: adminaccess.Policy{FullAccess: true}}, 9)
	require.NoError(t, err)
	stale, err := repo.GetScopedAdminKey(ctx, item.ID)
	require.NoError(t, err)
	stale.ExpectedUpdatedAt = stale.UpdatedAt
	_, err = settings.UpdateScopedAdminKey(ctx, item.ID, service.ScopedAdminKeyInput{Name: "收权", Enabled: true})
	require.NoError(t, err)
	stale.UpdatedAt = time.Now().UTC()
	require.ErrorIs(t, repo.UpdateScopedAdminKey(ctx, stale), service.ErrScopedAdminKeyConflict)
	current, err := settings.AuthenticateScopedAdminKey(ctx, key, "192.0.2.1")
	require.NoError(t, err)
	require.False(t, current.Policy.FullAccess)
}

func TestScopedAdminPelicanAPIKeySchedulePostgres(t *testing.T) {
	db := scopedAdminKeyTestDB(t)
	ctx := context.Background()
	_, err := db.Exec(`ALTER TABLE users ADD COLUMN email text DEFAULT '', ADD COLUMN role text DEFAULT 'admin',
 ADD COLUMN status text DEFAULT 'active', ADD COLUMN deleted_at timestamptz;
CREATE TABLE groups(id bigint PRIMARY KEY, name text, status text DEFAULT 'active', deleted_at timestamptz);
CREATE TABLE account_groups(account_id bigint, group_id bigint);
CREATE TABLE accounts(id bigint PRIMARY KEY, type text DEFAULT 'apikey', platform text DEFAULT 'openai',
 status text DEFAULT 'active', deleted_at timestamptz, parent_account_id bigint, schedulable boolean DEFAULT true,
 temp_unschedulable_until timestamptz, overload_until timestamptz, rate_limit_reset_at timestamptz,
 expires_at timestamptz, auto_pause_on_expired boolean DEFAULT true, extra jsonb DEFAULT '{}', credentials jsonb DEFAULT '{}');
INSERT INTO groups(id,name) VALUES (42,'Only keys'),(43,'OAuth');
INSERT INTO accounts(id) SELECT generate_series(1,12);
INSERT INTO account_groups SELECT id,CASE WHEN id<=9 THEN 42 ELSE 43 END FROM accounts;
UPDATE accounts SET credentials='{"model_mapping":{"draw":"upstream-text"}}',extra='{"codex_5h_used_percent":100,"codex_5h_reset_at":"2099-01-01T00:00:00Z","codex_turn_ticket:gpt-6-astra":{"length":"ignored"}}' WHERE id=1;
UPDATE accounts SET schedulable=false WHERE id=2;
UPDATE accounts SET status='disabled' WHERE id=3;
UPDATE accounts SET rate_limit_reset_at=now()+interval '1 hour' WHERE id=4;
UPDATE accounts SET overload_until=now()+interval '1 hour' WHERE id=5;
UPDATE accounts SET temp_unschedulable_until=now()+interval '1 hour' WHERE id=6;
UPDATE accounts SET expires_at=now()-interval '1 hour' WHERE id=7;
UPDATE accounts SET parent_account_id=1 WHERE id=8;
UPDATE accounts SET credentials='{"model_mapping":{"other":"text"}}' WHERE id=9;
UPDATE accounts SET type='oauth' WHERE id IN (10,12);
UPDATE accounts SET type='setup-token' WHERE id=11;
UPDATE accounts SET extra='{"codex_7d_used_percent":100,"codex_7d_reset_at":"2099-01-01T00:00:00Z"}' WHERE id=12`)
	require.NoError(t, err)
	for _, name := range []string{"180_audit_logs", "255_intelligent_tests", "256_intelligent_assessment_v2"} {
		migration, err := os.ReadFile(filepath.Join("..", "..", "migrations", name+".sql"))
		require.NoError(t, err)
		_, err = db.Exec(string(migration))
		require.NoError(t, err)
	}
	repo := &intelligentTestRepository{db: db}
	svc := service.NewIntelligentTestService(repo, nil)
	cfg := service.IntelligentTestConfig{Evaluator: "svg_structure", Prompt: "draw", TimeoutSeconds: 600,
		GroupID: 42, ScheduleEnabled: true, AccountScope: "apikey", Model: "draw", Animals: "鹈鹕，鹈鹕"}
	require.NoError(t, svc.UpdateSetting(ctx, 9, &service.IntelligentTestSetting{
		TestType: "pelican", Enabled: true, UserVisible: true, Config: cfg,
	}))
	settings, err := svc.Settings(ctx, 9)
	require.NoError(t, err)
	for _, s := range settings {
		if s.TestType == "pelican" {
			require.Equal(t, "鹈鹕", s.Config.Animals)
			require.Contains(t, s.DefaultAnimals, "鹈鹕")
			require.Contains(t, s.DefaultAnimals, "松鼠")
			require.Equal(t, "apikey", s.Config.AccountScope)
		}
	}
	keys, err := repo.ListPelicanCandidates(ctx, 42, cfg.Model)
	require.NoError(t, err)
	require.Equal(t, []service.PelicanCandidate{{ID: 1, IsAPIKey: true}}, keys)
	oauth, err := repo.ListPelicanCandidates(ctx, 43, cfg.Model)
	require.NoError(t, err)
	require.Equal(t, []service.PelicanCandidate{{ID: 10}, {ID: 11}}, oauth)
	req := service.IntelligentTestEnqueue{
		AccountIDs: []int64{keys[0].ID}, TestTypes: []string{"pelican"}, ScheduledGroupID: 42,
		Source: service.IntelligentTestSourcePelicanSchedule, IdempotencyKey: "pelican-slot-fixture",
		PromptFor: func(_, animals string) string { return animals + "骑自行车" },
	}
	out, err := repo.Enqueue(ctx, 9, req)
	require.NoError(t, err)
	require.Len(t, out.Records, 1)
	record, err := repo.ClaimID(ctx, out.Records[0].ID)
	require.NoError(t, err)
	require.NotNil(t, record)
	require.Equal(t, "鹈鹕骑自行车", record.Input)
	require.Equal(t, cfg.Model, record.Model)
	record.Status, record.Result, record.Model = "completed", "<svg><circle/></svg>", "upstream-text"
	require.NoError(t, repo.Finish(ctx, record))
	page, err := svc.UserPelicanTests(ctx, 9, service.IntelligentTestFilter{PelicanSummary: true})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	require.True(t, page.Items[0].HasHTML)
	require.Empty(t, page.Items[0].HTML)
	detail, err := svc.UserPelicanTest(ctx, 9, record.ID)
	require.NoError(t, err)
	require.Contains(t, detail.HTML, "<svg>")
	require.Equal(t, record.Model, detail.Model)
	// Transport succeeded, but the visual review rejected the animation.
	// Neither the summary nor a direct detail URL should expose it.
	_, err = db.Exec(`UPDATE account_tests SET score=35,
 evaluation='{"evaluator_version":3,"visual_judgement":{"state":"anomalous","score":35,"threshold":70}}' WHERE id=$1`, record.ID)
	require.NoError(t, err)
	page, err = svc.UserPelicanTests(ctx, 9, service.IntelligentTestFilter{PelicanSummary: true})
	require.NoError(t, err)
	require.Zero(t, page.Total)
	require.Empty(t, page.Items)
	_, err = svc.UserPelicanTest(ctx, 9, record.ID)
	require.ErrorIs(t, err, service.ErrIntelligentTestNotFound)
	saved, err := repo.Get(ctx, record.ID)
	require.NoError(t, err)
	require.Equal(t, record.Result, saved.Result)
	require.NotNil(t, saved.Score)
	require.Equal(t, 35.0, *saved.Score)
	require.Equal(t, "anomalous", saved.Evaluation["visual_judgement"].(map[string]any)["state"])

	// Only a definitive anomaly is hidden. Keep the original judgement for
	// administrators without letting it suppress a subsequent passing score.
	for _, state := range []string{"unavailable", "passed"} {
		_, err = db.Exec(`UPDATE account_tests SET evaluation=evaluation ||
 jsonb_build_object('original_visual_judgement', '{"state":"anomalous"}'::jsonb,
 'visual_judgement', jsonb_build_object('state',$2::text)) WHERE id=$1`, record.ID, state)
		require.NoError(t, err)
		detail, err = svc.UserPelicanTest(ctx, 9, record.ID)
		require.NoError(t, err)
		require.NotNil(t, detail.VisualJudgement)
		require.Equal(t, state, detail.VisualJudgement.State)
	}
	_, err = db.Exec("UPDATE account_tests SET finished_at=now()-interval '25 hours' WHERE id=$1", record.ID)
	require.NoError(t, err)
	_, err = svc.UserPelicanTest(ctx, 9, record.ID)
	require.ErrorIs(t, err, service.ErrIntelligentTestNotFound)
	deleted, err := repo.DeleteStalePelicanTests(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, deleted)
}

func TestScopedAdminPelicanVisualRetryPostgres(t *testing.T) {
	db := scopedAdminKeyTestDB(t)
	ctx := context.Background()
	_, err := db.Exec(`ALTER TABLE users ADD COLUMN email text DEFAULT '', ADD COLUMN role text DEFAULT 'admin';
CREATE TABLE accounts (id bigint PRIMARY KEY);
INSERT INTO accounts VALUES (1)`)
	require.NoError(t, err)
	for _, name := range []string{"180_audit_logs", "255_intelligent_tests", "256_intelligent_assessment_v2", "259_pelican_html_animation_prompt", "289_pelican_default_timeout"} {
		migration, err := os.ReadFile(filepath.Join("..", "..", "migrations", name+".sql"))
		require.NoError(t, err)
		_, err = db.Exec(string(migration))
		require.NoError(t, err)
	}
	var timeout int
	require.NoError(t, db.QueryRow(`SELECT config->>'timeout_seconds' FROM test_settings WHERE test_type='pelican'`).Scan(&timeout))
	require.Equal(t, 600, timeout)
	_, err = db.Exec(`UPDATE test_settings SET config=config || '{"visual_judge_enabled":true}' WHERE test_type='pelican';
INSERT INTO account_tests (account_id,test_type,status,result,input,anti_degradation,config_snapshot,evaluation,requested_by,finished_at)
VALUES (1,'pelican','completed','<svg></svg>','test',false,'{"visual_judge_enabled":true,"source":"pelican-schedule","timeout_seconds":1200}',
        '{"visual_judgement":{"state":"unavailable"},"evaluator_version":3}',9,NOW())`)
	require.NoError(t, err)
	repo := &intelligentTestRepository{db: db}
	filter := service.IntelligentTestFilter{Page: 1, PageSize: 10}
	page, err := repo.Records(ctx, filter)
	require.NoError(t, err)
	require.Empty(t, page.Items)
	filter.PelicanSchedule = true
	page, err = repo.Records(ctx, filter)
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	id := page.Items[0].ID
	token, err := repo.ClaimVisualRetry(ctx, 9, id)
	require.NoError(t, err)
	_, err = repo.ClaimVisualRetry(ctx, 9, id)
	require.Error(t, err)
	record, err := repo.Get(ctx, id)
	require.NoError(t, err)
	require.True(t, record.VisualRetrying)
	score := 88.0
	record.Score = &score
	record.Evaluation["visual_judgement"] = &service.PelicanVisualAssessment{State: "passed", Score: &score}
	record.LeaseToken = "stale"
	require.Error(t, repo.FinishVisualRetry(ctx, record))
	record.LeaseToken = token
	require.NoError(t, repo.FinishVisualRetry(ctx, record))
	saved, err := repo.Get(ctx, id)
	require.NoError(t, err)
	require.False(t, saved.VisualRetrying)
	require.Equal(t, record.Result, saved.Result)
	require.Equal(t, record.FinishedAt, saved.FinishedAt)
	require.Equal(t, record.Status, saved.Status)
	require.Equal(t, score, *saved.Score)
	_, err = repo.ClaimVisualRetry(ctx, 9, id)
	require.Error(t, err)
	_, err = db.Exec(`UPDATE account_tests SET score=49, evaluation='{"evaluator_version":3,"visual_judgement":{"state":"anomalous","score":49}}' WHERE id=$1`, id)
	require.NoError(t, err)
	record.LeaseToken, err = repo.ClaimVisualRetry(ctx, 9, id)
	require.NoError(t, err)
	record.Score = nil
	record.Evaluation["visual_judgement"] = &service.PelicanVisualAssessment{State: "unavailable", Reason: "offline", SamplerVersion: 2}
	require.NoError(t, repo.FinishVisualRetry(ctx, record))
	saved, err = repo.Get(ctx, id)
	require.NoError(t, err)
	require.Equal(t, 49.0, *saved.Score)
	require.Equal(t, "offline", saved.Evaluation["visual_retry_error"])
	require.Equal(t, "anomalous", saved.Evaluation["visual_judgement"].(map[string]any)["state"])
	record.LeaseToken, err = repo.ClaimVisualRetry(ctx, 9, id)
	require.NoError(t, err)
	corrected := 48.0
	record.Score = &corrected
	record.Evaluation["visual_judgement"] = &service.PelicanVisualAssessment{State: "anomalous", Score: &corrected, SamplerVersion: 2}
	require.NoError(t, repo.FinishVisualRetry(ctx, record))
	saved, err = repo.Get(ctx, id)
	require.NoError(t, err)
	require.Equal(t, 48.0, *saved.Score)
	require.NotContains(t, saved.Evaluation, "visual_retry_error")
	require.Equal(t, 49.0, saved.Evaluation["original_visual_judgement"].(map[string]any)["score"])
	public := service.PublicIntelligentAssessment(saved.Evaluation)
	require.Contains(t, public, "visual_judgement")
	require.NotContains(t, public, "original_visual_judgement")
	_, err = repo.ClaimVisualRetry(ctx, 9, id)
	require.Error(t, err)
	var lease int
	require.NoError(t, db.QueryRow(`UPDATE account_tests t SET `+intelligentStartSetSQL+` WHERE t.id=$2 RETURNING EXTRACT(EPOCH FROM (lease_until-started_at))::int`, "new", id).Scan(&lease))
	require.Equal(t, 1350, lease)
}
