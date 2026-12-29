//go:build integration

package repository

import (
	"context"
	"database/sql"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestContentModerationUserSecurityRecords(t *testing.T) {
	ctx := context.Background()
	reader := NewContentModerationRepository(integrationDB).(service.UserSecurityRecordReader)
	var owner, other int64
	for _, uid := range []*int64{&owner, &other} {
		require.NoError(t, integrationDB.QueryRowContext(ctx, `INSERT INTO users(email,password_hash) VALUES($1,'test') RETURNING id`, uuid.NewString()+"@records.test").Scan(uid))
		t.Cleanup(func() {
			_, _ = integrationDB.ExecContext(ctx, `DELETE FROM content_moderation_logs WHERE user_id=$1`, *uid)
			_, _ = integrationDB.ExecContext(ctx, `DELETE FROM users WHERE id=$1`, *uid)
		})
	}
	_, err := integrationDB.ExecContext(ctx, `
INSERT INTO content_moderation_logs(user_id,model,action,flagged,overturned) VALUES
($1,'first','block',true,false),($1,'last','restricted_block',false,false),
($1,'allow','allow',false,false),($1,'shadow','first_layer_shadow',true,false),
($1,'cleared','block',true,true),($2,'other','block',true,false)`, owner, other)
	require.NoError(t, err)
	for offset, model := range []string{"last", "first"} {
		rows, err := reader.ListUserSecurityRecords(ctx, owner, 1, offset)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		require.Equal(t, owner, *rows[0].UserID)
		require.Equal(t, model, rows[0].Model)
	}
	rows, err := reader.ListUserSecurityRecords(ctx, owner, 20, 2)
	require.NoError(t, err)
	require.Empty(t, rows)
}

func TestContentModerationPenaltyCurrentConfigAndAdminKeyScope(t *testing.T) {
	ctx := context.Background()
	repo := NewContentModerationRepository(integrationDB).(service.ContentModerationPenaltyRepository)
	var original string
	err := integrationDB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=$1`, service.SettingKeyContentModerationConfig).Scan(&original)
	require.True(t, err == nil || err == sql.ErrNoRows)
	existed := err == nil
	t.Cleanup(func() {
		if existed {
			_, _ = integrationDB.ExecContext(ctx, `UPDATE settings SET value=$2 WHERE key=$1`, service.SettingKeyContentModerationConfig, original)
		} else {
			_, _ = integrationDB.ExecContext(ctx, `DELETE FROM settings WHERE key=$1`, service.SettingKeyContentModerationConfig)
		}
	})
	setPolicy := func(raw string) {
		_, err := integrationDB.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES($1,$2) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, service.SettingKeyContentModerationConfig, raw)
		require.NoError(t, err)
	}
	var userID, keyID, otherID int64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `INSERT INTO users(email,password_hash,role) VALUES($1,'test','admin') RETURNING id`, uuid.NewString()+"@admin-penalty.test").Scan(&userID))
	t.Cleanup(func() { _, _ = integrationDB.ExecContext(ctx, `DELETE FROM users WHERE id=$1`, userID) })
	for _, id := range []*int64{&keyID, &otherID} {
		require.NoError(t, integrationDB.QueryRowContext(ctx, `INSERT INTO api_keys(user_id,key,name) VALUES($1,$2,'test') RETURNING id`, userID, uuid.NewString()).Scan(id))
	}
	cfg := &service.ContentModerationConfig{AutoBanEnabled: true, CyberPolicyBanMode: service.CyberPolicyBanImmediate, BanThreshold: 20, ViolationWindowHours: 720}
	makeEvent := func() *service.ContentModerationLog {
		return &service.ContentModerationLog{UserID: &userID, APIKeyID: &keyID, RequestID: uuid.NewString(), CreatedAt: time.Now(), Flagged: true, Action: service.ContentModerationActionCyberPolicy}
	}
	setPolicy(`{"auto_ban_enabled":false,"cyber_policy_ban_mode":"immediate"}`)
	out, err := repo.ApplyModerationPenalty(ctx, cfg, makeEvent())
	require.NoError(t, err)
	require.False(t, out.Transitioned)
	setPolicy(`{invalid`)
	_, err = repo.ApplyModerationPenalty(ctx, cfg, makeEvent())
	require.Error(t, err)
	setPolicy(`{"auto_ban_enabled":true,"cyber_policy_ban_mode":"immediate"}`)
	event := makeEvent()
	out, err = repo.ApplyModerationPenalty(ctx, cfg, event)
	require.NoError(t, err)
	require.True(t, out.Transitioned)
	require.Equal(t, "api_key", out.Target)
	var status string
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT status FROM users WHERE id=$1`, userID).Scan(&status))
	require.Equal(t, "active", status)
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT status FROM api_keys WHERE id=$1`, otherID).Scan(&status))
	require.Equal(t, "active", status)
	_, err = integrationDB.ExecContext(ctx, `UPDATE api_keys SET status='active' WHERE id=$1`, keyID)
	require.NoError(t, err)
	event.RetryPenaltyDecision = true
	out, err = repo.ApplyModerationPenalty(ctx, cfg, event)
	require.NoError(t, err)
	require.False(t, out.Transitioned, "manually re-enabled administrator key must not be disabled by an old retry")
}

func TestContentModerationPenaltyAtomicCounterAndUnban(t *testing.T) {
	ctx := context.Background()
	repo := NewContentModerationRepository(integrationDB).(service.ContentModerationPenaltyRepository)
	var userID, keyID int64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `INSERT INTO users (email,password_hash) VALUES ($1,'test') RETURNING id`, uuid.NewString()+"@penalty.test").Scan(&userID))
	require.NoError(t, integrationDB.QueryRowContext(ctx, `INSERT INTO api_keys (user_id,key,name) VALUES ($1,$2,'test') RETURNING id`, userID, uuid.NewString()).Scan(&keyID))
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM content_moderation_logs WHERE user_id=$1`, userID)
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM users WHERE id=$1`, userID)
	})
	cfg := &service.ContentModerationConfig{AutoBanEnabled: true, CyberPolicyBanMode: service.CyberPolicyBanCumulative, BanThreshold: 20, ViolationWindowHours: 720}
	event := func(request string) *service.ContentModerationLog {
		return &service.ContentModerationLog{RequestID: request, UserID: &userID, APIKeyID: &keyID, CreatedAt: time.Now(), Flagged: true, Action: service.ContentModerationActionCyberPolicy}
	}
	// Concurrent internal retries of one logical request only count once.
	var wg sync.WaitGroup
	failures := make(chan error, 32)
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := repo.ApplyModerationPenalty(ctx, cfg, event("same-request"))
			failures <- err
		}()
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		require.NoError(t, err)
	}
	count, err := repo.CurrentModerationPenaltyCount(ctx, userID, cfg)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	// The three provider refusal types share the cumulative counter, including
	// duplicate reports via different classification paths. Image events never do.
	for _, action := range []string{service.ContentModerationActionOpenAISafety, service.ContentModerationActionClaudeSafeguard} {
		duplicate := event("same-request")
		duplicate.Action = action
		out, err := repo.ApplyModerationPenalty(ctx, cfg, duplicate)
		require.NoError(t, err)
		require.Equal(t, "duplicate", out.Status)
		other := event(uuid.NewString())
		other.Action = action
		_, err = repo.ApplyModerationPenalty(ctx, cfg, other)
		require.NoError(t, err)
	}
	image := event("image-evidence")
	image.Action = service.ContentModerationActionImageSafety
	evidence, err := repo.ApplyModerationPenalty(ctx, cfg, image)
	require.NoError(t, err)
	require.Equal(t, "not_counted", evidence.Status)
	count, err = repo.CurrentModerationPenaltyCount(ctx, userID, cfg)
	require.NoError(t, err)
	require.Equal(t, 3, count)
	logOnly := *cfg
	logOnly.CyberPolicyBanMode = service.CyberPolicyBanLogOnly
	count, err = repo.CurrentModerationPenaltyCount(ctx, userID, &logOnly)
	require.NoError(t, err)
	require.Zero(t, count)
	// A different qualifying local event contributes to the same threshold.
	local := event("local-event")
	local.Action = service.ContentModerationActionBlock
	_, err = repo.ApplyModerationPenalty(ctx, cfg, local)
	require.NoError(t, err)
	for range 15 {
		out, err := repo.ApplyModerationPenalty(ctx, cfg, event(uuid.NewString()))
		require.NoError(t, err)
		require.False(t, out.Transitioned)
	}
	twentieth := event("twentieth")
	out, err := repo.ApplyModerationPenalty(ctx, cfg, twentieth)
	require.NoError(t, err)
	require.True(t, out.Transitioned)
	require.Equal(t, 20, out.Count)
	twentieth.RetryPenaltyDecision = true
	out, err = repo.ApplyModerationPenalty(ctx, cfg, twentieth)
	require.NoError(t, err)
	require.True(t, out.Transitioned, "recover a committed disposition after a lost response")
	cfg.AutoBanEnabled = false
	out, err = repo.ApplyModerationPenalty(ctx, cfg, twentieth)
	require.NoError(t, err)
	require.False(t, out.Transitioned, "current master also gates recovery side effects")
	cfg.AutoBanEnabled = true
	var status string
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT status FROM api_keys WHERE id=$1`, keyID).Scan(&status))
	require.Equal(t, "disabled", status)
	// Every unban path uses the status trigger. Old pending work cannot re-ban.
	_, err = integrationDB.ExecContext(ctx, `UPDATE users SET status='active' WHERE id=$1`, userID)
	require.NoError(t, err)
	out, err = repo.ApplyModerationPenalty(ctx, cfg, twentieth)
	require.NoError(t, err)
	require.Equal(t, "before_unban", out.Status)
	require.False(t, out.Transitioned)
	count, err = repo.CurrentModerationPenaltyCount(ctx, userID, cfg)
	require.NoError(t, err)
	require.Zero(t, count)
	// Disabled-master decisions never become retroactive penalties.
	cfg.AutoBanEnabled = false
	off := event("master-off")
	out, err = repo.ApplyModerationPenalty(ctx, cfg, off)
	require.NoError(t, err)
	require.Equal(t, "not_counted", out.Status)
	cfg.AutoBanEnabled = true
	cfg.CyberPolicyBanMode = service.CyberPolicyBanImmediate
	out, err = repo.ApplyModerationPenalty(ctx, cfg, off)
	require.NoError(t, err)
	require.False(t, out.Transitioned)
	out, err = repo.ApplyModerationPenalty(ctx, cfg, event("new-immediate"))
	require.NoError(t, err)
	require.True(t, out.Transitioned)
	_, err = integrationDB.ExecContext(ctx, `UPDATE users SET status='active' WHERE id=$1`, userID)
	require.NoError(t, err)
	cfg.CyberPolicyBanMode = service.CyberPolicyBanCumulative
	var winners, failed atomic.Int64
	for range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := repo.ApplyModerationPenalty(ctx, cfg, event(uuid.NewString()))
			if err != nil {
				failed.Add(1)
				return
			}
			if out.Transitioned {
				winners.Add(1)
			}
		}()
	}
	wg.Wait()
	require.Zero(t, failed.Load())
	require.Equal(t, int64(1), winners.Load())
	count, err = repo.CurrentModerationPenaltyCount(ctx, userID, cfg)
	require.NoError(t, err)
	require.Equal(t, 24, count, "concurrent distinct violations must not be lost")
}

func TestContentModerationPenaltyPreservesLegacyHistoryWithoutDuplicates(t *testing.T) {
	ctx := context.Background()
	base := NewContentModerationRepository(integrationDB)
	repo := base.(service.ContentModerationPenaltyRepository)
	var userID int64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `INSERT INTO users (email,password_hash) VALUES ($1,'test') RETURNING id`, uuid.NewString()+"@legacy-penalty.test").Scan(&userID))
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM content_moderation_logs WHERE user_id=$1`, userID)
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM users WHERE id=$1`, userID)
	})
	cfg := &service.ContentModerationConfig{AutoBanEnabled: true, CyberPolicyBanMode: service.CyberPolicyBanCumulative, BanThreshold: 20, ViolationWindowHours: 720}
	var started time.Time
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT value::timestamptz FROM settings WHERE key='content_moderation_penalty_started_at'`).Scan(&started))
	for range 2 {
		require.NoError(t, base.CreateLog(ctx, &service.ContentModerationLog{RequestID: "legacy-request", UserID: &userID, Flagged: true, Action: service.ContentModerationActionCyberPolicy, CreatedAt: started.Add(-time.Second)}))
	}
	count, err := repo.CurrentModerationPenaltyCount(ctx, userID, cfg)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	log := &service.ContentModerationLog{RequestID: "legacy-request", UserID: &userID, Flagged: true, Action: service.ContentModerationActionCyberPolicy, CreatedAt: time.Now()}
	out, err := repo.ApplyModerationPenalty(ctx, cfg, log)
	require.NoError(t, err)
	require.Equal(t, 1, out.Count)
	cfg.CyberPolicyBanMode = service.CyberPolicyBanLogOnly
	count, err = repo.CurrentModerationPenaltyCount(ctx, userID, cfg)
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestContentModerationEmailDeliveryClaimIsAtomicAcrossConnections(t *testing.T) {
	ctx := context.Background()
	repo := NewContentModerationRepository(integrationDB)
	log := &service.ContentModerationLog{
		RequestID: uuid.NewString(), Action: service.ContentModerationActionCyberPolicy,
		Flagged: true, DispositionStatus: "disabled", DispositionTarget: "user",
		DispositionTransitioned: true,
	}
	require.NoError(t, repo.CreateLog(ctx, log))
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(), `DELETE FROM content_moderation_logs WHERE id = $1`, log.ID)
	})

	deliveryRepo := repo.(service.ContentModerationEmailDeliveryRepository)
	const workers = 32
	var winners atomic.Int64
	var failures atomic.Int64
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			claim, err := deliveryRepo.ClaimLogEmailDelivery(ctx, log.ID)
			if err != nil {
				failures.Add(1)
				return
			}
			if claim.Claimed {
				winners.Add(1)
			}
		}()
	}
	wg.Wait()
	require.Zero(t, failures.Load())
	require.Equal(t, int64(1), winners.Load())

	require.NoError(t, deliveryRepo.CompleteLogEmailDelivery(ctx, log.ID, true))
	claim, err := deliveryRepo.ClaimLogEmailDelivery(ctx, log.ID)
	require.NoError(t, err)
	require.True(t, claim.Exists)
	require.False(t, claim.Claimed)
	require.Equal(t, "sent", claim.Status)

	var status string
	var sent bool
	require.NoError(t, integrationDB.QueryRowContext(ctx, `
SELECT email_delivery_status, email_sent FROM content_moderation_logs WHERE id = $1`, log.ID).Scan(&status, &sent))
	require.Equal(t, "sent", status)
	require.True(t, sent)
}

func TestContentModerationUsagePolicyCooldown(t *testing.T) {
	ctx := context.Background()
	db := integrationDB
	repo := NewUsagePolicyRepository(db)
	for _, key := range []string{service.SettingKeyRiskControlEnabled, service.SettingKeyCyberPolicyUserAllowlist, service.SettingKeyContentModerationConfig, service.SettingKeyUsagePolicyConfig} {
		var old string
		err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=$1`, key).Scan(&old)
		require.True(t, err == nil || err == sql.ErrNoRows)
		t.Cleanup(func() {
			if err == nil {
				_, _ = db.ExecContext(ctx, `UPDATE settings SET value=$2 WHERE key=$1`, key, old)
			} else {
				_, _ = db.ExecContext(ctx, `DELETE FROM settings WHERE key=$1`, key)
			}
		})
	}
	set := func(key, value string) {
		_, err := db.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES($1,$2) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
		require.NoError(t, err)
	}
	var id int64
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO users(email,password_hash) VALUES($1,'test') RETURNING id`, uuid.NewString()+"@usage-policy.test").Scan(&id))
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM content_moderation_logs WHERE user_id=$1`, id)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id=$1`, id)
	})
	set(service.SettingKeyRiskControlEnabled, "true")
	set(service.SettingKeyUsagePolicyConfig, `{"enabled":true,"auto_ban_enabled":true,"ban_threshold":1}`)
	set(service.SettingKeyCyberPolicyUserAllowlist, "")
	set(service.SettingKeyContentModerationConfig, `{"auto_ban_enabled":false}`)
	record := func(at time.Time, want string, count int) *service.UsagePolicyViolation {
		t.Helper()
		v := &service.UsagePolicyViolation{UserID: id, RequestID: uuid.NewString(), CreatedAt: at, ErrorMessage: "flagged as potentially violating our usage policy"}
		decision, inserted, err := repo.RecordViolation(ctx, v)
		require.NoError(t, err)
		require.True(t, inserted)
		require.Equal(t, want, decision.Status)
		require.Equal(t, count, decision.Count)
		var banned bool
		var reason string
		require.NoError(t, db.QueryRowContext(ctx, `SELECT auto_banned,skip_reason FROM usage_policy_violations WHERE request_id=$1`, v.RequestID).Scan(&banned, &reason))
		require.Equal(t, decision.Banned(), banned)
		if !banned {
			require.Equal(t, want, reason)
		}
		return v
	}
	record(time.Now(), "auto_ban_disabled", 0)
	set(service.SettingKeyContentModerationConfig, `{"auto_ban_enabled":true,"ban_threshold":2,"violation_window_hours":1}`)
	set(service.SettingKeyCyberPolicyUserAllowlist, strconv.FormatInt(id, 10))
	record(time.Now(), "allowlisted", 0)
	set(service.SettingKeyCyberPolicyUserAllowlist, "")
	record(time.Now().Add(-2*time.Hour), "expired", 0)
	first := record(time.Now(), "below_threshold", 1)
	_, inserted, err := repo.RecordViolation(ctx, first)
	require.NoError(t, err)
	require.False(t, inserted)
	var active bool
	require.NoError(t, db.QueryRowContext(ctx, `SELECT status='active' AND usage_policy_unban_at IS NULL FROM users WHERE id=$1`, id).Scan(&active))
	require.True(t, active)
	hit := record(time.Now(), "disabled", 2)
	var until time.Time
	require.NoError(t, db.QueryRowContext(ctx, `SELECT usage_policy_unban_at FROM users WHERE id=$1 AND status='disabled'`, id).Scan(&until))
	require.WithinDuration(t, time.Now().Add(5*time.Minute), until, 10*time.Second)
	set(service.SettingKeyCyberPolicyUserAllowlist, strconv.FormatInt(id, 10))
	record(time.Now(), "allowlisted", 0)
	var unchanged bool
	require.NoError(t, db.QueryRowContext(ctx, `SELECT usage_policy_unban_at=$2 FROM users WHERE id=$1`, id, until).Scan(&unchanged))
	require.True(t, unchanged)
	set(service.SettingKeyCyberPolicyUserAllowlist, "")
	var logID int64
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO content_moderation_logs(request_id,user_id,action,flagged) VALUES($1,$2,'usage_policy',true) RETURNING id`, hit.RequestID, id).Scan(&logID))
	logs, _, err := NewContentModerationRepository(db).ListLogs(ctx, service.ContentModerationLogFilter{LogID: &logID})
	require.NoError(t, err)
	require.Len(t, logs, 1)
	require.True(t, logs[0].AutoBanned)
	require.Equal(t, "disabled", logs[0].DispositionStatus)
	_, err = db.ExecContext(ctx, `UPDATE users SET status='active',usage_policy_unban_at=NULL WHERE id=$1`, id)
	require.NoError(t, err)
	record(first.CreatedAt, "before_unban", 0)
	record(time.Now(), "below_threshold", 1)
}
