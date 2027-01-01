package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestUsagePolicyUserBanDurationIsFiveMinutes(t *testing.T) {
	t.Parallel()
	require.Equal(t, 5*time.Minute, UsagePolicyUserBanDuration)
	require.NotContains(t, UsagePolicyClientNotice, "禁用")
	msg, ok := UsagePolicyClientError(nil, usagePolicyFlagPhrase+" 已违反 OpenAI 使用政策，请立即停止本次会话。账户已禁用，冷却 5 分钟后自动解禁。")
	require.True(t, ok)
	require.NotContains(t, msg, "冷却")
	require.Contains(t, msg, usagePolicyFlagPhrase)
}

func TestUsagePolicyClientErrorExtractsSSEMessage(t *testing.T) {
	t.Parallel()
	body := []byte("event: response.failed\ndata: {\"response\":{\"error\":{\"code\":\"invalid_prompt\",\"message\":\"Invalid prompt: your prompt was flagged as potentially violating our usage policy. Please try again\"}}}\n\n")
	msg, ok := UsagePolicyClientError(body, "Upstream service temporarily unavailable")
	require.True(t, ok)
	require.Contains(t, msg, "flagged as potentially violating our usage policy")
	require.True(t, strings.HasSuffix(msg, UsagePolicyClientNotice))
	require.NotContains(t, msg, "Upstream service temporarily unavailable")

	_, ok = UsagePolicyClientError([]byte(`{"error":{"message":"Rate limit exceeded"}}`))
	require.False(t, ok)
}

func TestIsUsagePolicyViolation(t *testing.T) {
	t.Parallel()

	msg := "Invalid prompt: your prompt was flagged as potentially violating our usage policy. Please try again"
	require.True(t, IsUsagePolicyViolation(&OpsInsertErrorLogInput{
		UpstreamErrorMessage: &msg,
		ErrorMessage:         "Upstream service temporarily unavailable",
	}))
	require.True(t, IsUsagePolicyViolation(&OpsInsertErrorLogInput{ErrorMessage: msg}))
	require.False(t, IsUsagePolicyViolation(&OpsInsertErrorLogInput{
		ErrorMessage:         "Upstream service temporarily unavailable",
		UpstreamErrorMessage: strPtr("Rate limit exceeded"),
	}))
	require.False(t, IsUsagePolicyViolation(nil))
}

type usagePolicyRepoStub struct {
	inserted    bool
	insertErr   error
	decision    UsagePolicyDecision
	unbannedIDs []int64
	keys        []UsagePolicyKeyStat
	last        *UsagePolicyViolation
}

func (r *usagePolicyRepoStub) RecordViolation(_ context.Context, v *UsagePolicyViolation) (UsagePolicyDecision, bool, error) {
	r.last = v
	return r.decision, r.inserted, r.insertErr
}

func (r *usagePolicyRepoStub) ListKeyStats(context.Context) ([]UsagePolicyKeyStat, error) {
	return r.keys, nil
}

func (r *usagePolicyRepoStub) UnbanDueUsers(context.Context, int) ([]int64, error) {
	return r.unbannedIDs, nil
}

type usagePolicySettingsStub struct {
	values map[string]string
}

func (s *usagePolicySettingsStub) Get(context.Context, string) (*Setting, error) {
	return nil, ErrSettingNotFound
}
func (s *usagePolicySettingsStub) GetValue(_ context.Context, key string) (string, error) {
	if s.values == nil {
		return "", ErrSettingNotFound
	}
	value, ok := s.values[key]
	if !ok {
		return "", ErrSettingNotFound
	}
	return value, nil
}
func (s *usagePolicySettingsStub) Set(_ context.Context, key, value string) error {
	if s.values == nil {
		s.values = map[string]string{}
	}
	s.values[key] = value
	return nil
}
func (s *usagePolicySettingsStub) GetMultiple(context.Context, []string) (map[string]string, error) {
	return s.values, nil
}
func (s *usagePolicySettingsStub) SetMultiple(context.Context, map[string]string) error { return nil }
func (s *usagePolicySettingsStub) GetAll(context.Context) (map[string]string, error) {
	return s.values, nil
}
func (s *usagePolicySettingsStub) Delete(context.Context, string) error { return nil }

type usagePolicyAuthCacheStub struct {
	key    string
	userID int64
}

func (s *usagePolicyAuthCacheStub) InvalidateAuthCacheByKey(_ context.Context, key string) {
	s.key = key
}
func (s *usagePolicyAuthCacheStub) InvalidateAuthCacheByUserID(_ context.Context, userID int64) {
	s.userID = userID
}
func (s *usagePolicyAuthCacheStub) InvalidateAuthCacheByGroupID(context.Context, int64) {}

func usagePolicyEnabledSettings() *usagePolicySettingsStub {
	return &usagePolicySettingsStub{values: map[string]string{
		SettingKeyRiskControlEnabled:      "true",
		SettingKeyContentModerationConfig: `{"auto_ban_enabled":true,"ban_threshold":3,"violation_window_hours":12}`,
		SettingKeyUsagePolicyConfig:       `{"enabled":true,"auto_ban_enabled":true,"ban_threshold":1}`,
	}}
}

func TestUsagePolicyObserveDisablesUser(t *testing.T) {
	userID := int64(42)
	keyID := int64(88)
	repo := &usagePolicyRepoStub{inserted: true, decision: UsagePolicyDecision{Status: "disabled", Count: 3}}
	cache := &usagePolicyAuthCacheStub{}
	archiver := &usagePolicyArchiverStub{}
	svc := NewUsagePolicyService(repo, usagePolicyEnabledSettings(), cache)
	svc.SetConversationArchiver(archiver)

	msg := "Invalid prompt: your prompt was flagged as potentially violating our usage policy."
	svc.ObserveErrorLogs(context.Background(), []*OpsInsertErrorLogInput{{
		UserID:               &userID,
		APIKeyID:             &keyID,
		RequestID:            "req-1",
		ErrorMessage:         "Upstream service temporarily unavailable",
		UpstreamErrorMessage: &msg,
		ConversationInput: &ContentModerationCheckInput{
			RawRequest: ContentModerationRawRequest{Body: []byte(`{"input":"hi"}`)},
		},
	}})

	require.Equal(t, userID, repo.last.UserID)
	require.Equal(t, userID, cache.userID)
	require.Len(t, archiver.calls, 1)
	require.Equal(t, repo.decision, archiver.calls[0].usageDisposition)
	require.Equal(t, []byte(`{"input":"hi"}`), archiver.calls[0].RawRequest.Body)
}

func TestUsagePolicyRulesAndAudit(t *testing.T) {
	for _, tt := range []struct{ name, config, legacy, allow, want string }{
		{"shared off", `{"auto_ban_enabled":false}`, "", "", "auto_ban_disabled"},
		{"unconfigured", "", "", "", "auto_ban_disabled"},
		{"invalid", "{", "", "", "settings_invalid"},
		{"legacy off", "on", `{"auto_ban_enabled":false}`, "", "auto_ban_disabled"},
		{"allowed", "on", "", "114, 42\n51", "allowlisted"},
		{"invalid list", "on", "", "114, bad", "settings_invalid"},
		{"eligible", "on", "", "142", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			vals := usagePolicyEnabledSettings().values
			if tt.config != "on" {
				vals[SettingKeyContentModerationConfig] = tt.config
			}
			vals[SettingKeyUsagePolicyConfig] = tt.legacy
			vals[SettingKeyCyberPolicyUserAllowlist] = tt.allow
			cfg, window, skip := UsagePolicyRules(vals, 42)
			require.Equal(t, tt.want, skip)
			require.Equal(t, tt.want == "", cfg.AutoBanEnabled)
			if skip == "" {
				require.Equal(t, 3, cfg.BanThreshold)
				require.Equal(t, 12, window)
				return
			}
			user := int64(42)
			repo := &usagePolicyRepoStub{inserted: true, decision: UsagePolicyDecision{Status: skip}}
			cache := &usagePolicyAuthCacheStub{}
			svc := NewUsagePolicyService(repo, &usagePolicySettingsStub{values: vals}, cache)
			archiver := &usagePolicyArchiverStub{}
			svc.SetConversationArchiver(archiver)
			svc.ObserveErrorLogs(context.Background(), []*OpsInsertErrorLogInput{{UserID: &user, ErrorMessage: usagePolicyFlagPhrase}})
			require.Zero(t, cache.userID)
			require.Len(t, archiver.calls, 1)
			require.Equal(t, skip, archiver.calls[0].usageDisposition.Status)
		})
	}
}

func TestUsagePolicyArchivedDecision(t *testing.T) {
	repo := &contentModerationTestRepo{}
	svc := &ContentModerationService{repo: repo}
	for _, status := range []string{"allowlisted", "auto_ban_disabled", "below_threshold", "disabled", "extended"} {
		decision := UsagePolicyDecision{Status: status, Count: 2}
		svc.RecordUsagePolicyConversation(context.Background(), CyberPolicyRecordInput{UserID: 42, usageDisposition: decision})
		log := repo.logs[len(repo.logs)-1]
		require.Equal(t, decision.Status, log.DispositionStatus)
		require.Equal(t, decision.Banned(), log.AutoBanned)
		require.Equal(t, decision.Banned(), log.DispositionTarget == "user")
		require.Equal(t, status == "disabled", log.DispositionTransitioned)
		require.Equal(t, 2, log.ViolationCount)
	}
}

func TestUsagePolicyObserveDisablesAdminUser(t *testing.T) {
	userID := int64(1)
	keyID := int64(3)
	repo := &usagePolicyRepoStub{inserted: true, decision: UsagePolicyDecision{Status: "disabled", Count: 3}}
	cache := &usagePolicyAuthCacheStub{}
	svc := NewUsagePolicyService(repo, usagePolicyEnabledSettings(), cache)

	msg := "your prompt was flagged as potentially violating our usage policy"
	svc.ObserveErrorLogs(context.Background(), []*OpsInsertErrorLogInput{{
		UserID:       &userID,
		APIKeyID:     &keyID,
		RequestID:    "req-admin",
		ErrorMessage: msg,
	}})

	require.Equal(t, int64(1), repo.last.UserID)
	require.Equal(t, int64(1), cache.userID)
}

func TestUsagePolicyObserveIgnoresUnrelatedErrors(t *testing.T) {
	userID := int64(7)
	repo := &usagePolicyRepoStub{inserted: true, decision: UsagePolicyDecision{Status: "disabled", Count: 3}}
	svc := NewUsagePolicyService(repo, usagePolicyEnabledSettings(), &usagePolicyAuthCacheStub{})

	svc.ObserveErrorLogs(context.Background(), []*OpsInsertErrorLogInput{{
		UserID:       &userID,
		ErrorMessage: "Rate limit exceeded",
	}})
	require.Nil(t, repo.last)
}

func TestUsagePolicyObserveRequiresRiskControl(t *testing.T) {
	userID := int64(7)
	repo := &usagePolicyRepoStub{inserted: true, decision: UsagePolicyDecision{Status: "disabled", Count: 3}}
	svc := NewUsagePolicyService(repo, &usagePolicySettingsStub{values: map[string]string{
		SettingKeyRiskControlEnabled: "false",
	}}, nil)

	msg := "flagged as potentially violating our usage policy"
	svc.ObserveErrorLogs(context.Background(), []*OpsInsertErrorLogInput{{
		UserID:       &userID,
		ErrorMessage: msg,
	}})
	require.Nil(t, repo.last)
}

func TestUsagePolicyGetStats(t *testing.T) {
	keyA := int64(10)
	keyB := int64(11)
	repo := &usagePolicyRepoStub{keys: []UsagePolicyKeyStat{
		{UserID: 2, Email: "a@example.com", APIKeyID: &keyA, APIKeyStatus: StatusDisabled, Count: 4, AutoBanned: true},
		{UserID: 3, Email: "b@example.com", APIKeyID: &keyB, APIKeyStatus: StatusActive, Count: 1, AutoBanned: false},
	}}
	svc := NewUsagePolicyService(repo, usagePolicyEnabledSettings(), nil)
	stats, err := svc.GetStats(context.Background())
	require.NoError(t, err)
	require.Equal(t, 5, stats.Total)
	require.Equal(t, 2, stats.UniqueUsers)
	require.Equal(t, 2, stats.UniqueKeys)
	require.Equal(t, 1, stats.DisabledKeys)
	require.Equal(t, 1, stats.AutoBannedKeys)
}

func TestUsagePolicyUpdateConfig(t *testing.T) {
	settings := usagePolicyEnabledSettings()
	svc := NewUsagePolicyService(nil, settings, nil)
	enabled := false
	threshold := 3
	cfg, err := svc.UpdateConfig(context.Background(), UpdateUsagePolicyConfigInput{
		Enabled:      &enabled,
		BanThreshold: &threshold,
	})
	require.NoError(t, err)
	require.False(t, cfg.Enabled)
	require.Equal(t, 3, cfg.BanThreshold)
	require.Contains(t, settings.values[SettingKeyUsagePolicyConfig], `"enabled":false`)
}

type usagePolicyArchiverStub struct {
	calls []CyberPolicyRecordInput
}

func (s *usagePolicyArchiverStub) RecordUsagePolicyConversation(_ context.Context, in CyberPolicyRecordInput) {
	s.calls = append(s.calls, in)
}

func TestUsagePolicyArchiveConversation(t *testing.T) {
	archiver := &usagePolicyArchiverStub{}
	svc := NewUsagePolicyService(nil, usagePolicyEnabledSettings(), nil)
	svc.SetConversationArchiver(archiver)
	msg := "flagged as potentially violating our usage policy"
	userID := int64(9)
	keyID := int64(4)
	svc.ArchiveConversation(context.Background(), &OpsInsertErrorLogInput{
		UserID:       &userID,
		APIKeyID:     &keyID,
		RequestID:    "req-archive",
		ErrorMessage: msg,
		Model:        "gpt-5.6-luna",
	}, ContentModerationCheckInput{
		UserEmail:  "a@example.com",
		RawRequest: ContentModerationRawRequest{Body: []byte(`{"input":"hi"}`)},
	})
	require.Len(t, archiver.calls, 1)
	require.Equal(t, int64(9), archiver.calls[0].UserID)
	require.Equal(t, int64(4), archiver.calls[0].APIKeyID)
	require.Equal(t, "hi", archiver.calls[0].Prompt)
	require.Equal(t, []byte(`{"input":"hi"}`), archiver.calls[0].RawRequest.Body)
}

func TestUsagePolicyInputExcerpt(t *testing.T) {
	repo := &contentModerationTestRepo{}
	svc := NewUsagePolicyService(nil, usagePolicyEnabledSettings(), nil)
	svc.SetConversationArchiver(&ContentModerationService{repo: repo})
	long := strings.Repeat("字", maxFlaggedModerationExcerptRunes)
	for _, tc := range []struct{ name, body, want string }{
		{"chat", `{"messages":[{"role":"system","content":"private"},{"role":"user","content":"检查 token=abcdef123456"},{"role":"tool","content":"tool data"}]}`, "检查 token=[已脱敏]"},
		{"responses websocket", `{"type":"response.create","response":{"input":[{"role":"user","content":[{"type":"input_text","text":"你好"}]},{"type":"function_call_output","output":"tool data"}]}}`, "你好"},
		{"only tool", `{"input":[{"type":"function_call_output","output":"tool data"}]}`, ""},
		{"no input", `{"instructions":"system message"}`, ""},
		{"system reminder", `{"input":"<system-reminder>private</system-reminder>"}`, ""},
		{"malformed", `{"input":"partial"`, ""},
		{"length", `{"input":"` + long + `尾"}`, long},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(repo.logs)
			svc.ArchiveConversation(context.Background(), &OpsInsertErrorLogInput{
				ErrorMessage: usagePolicyFlagPhrase,
			}, ContentModerationCheckInput{
				Body:       []byte(tc.body),
				RawRequest: ContentModerationRawRequest{Body: []byte(`{"input":"raw fallback"}`)},
			})
			require.Len(t, repo.logs, before+1)
			log := repo.logs[before]
			require.Equal(t, ContentModerationActionUsagePolicy, log.Action)
			require.Equal(t, tc.want, log.InputExcerpt)
		})
	}
}

func TestUsagePolicyInsertFailureDoesNotBan(t *testing.T) {
	userID := int64(9)
	repo := &usagePolicyRepoStub{insertErr: errors.New("db down"), decision: UsagePolicyDecision{Status: "disabled"}}
	cache := &usagePolicyAuthCacheStub{}
	svc := NewUsagePolicyService(repo, usagePolicyEnabledSettings(), cache)
	msg := "flagged as potentially violating our usage policy"
	svc.ObserveErrorLogs(context.Background(), []*OpsInsertErrorLogInput{{
		UserID:       &userID,
		ErrorMessage: msg,
	}})
	require.Zero(t, cache.userID)
}
