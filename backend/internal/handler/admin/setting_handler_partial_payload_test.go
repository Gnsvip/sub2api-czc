//go:build unit

package admin

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Saving settings is a whole-document PUT. A client that sends only the field it
// cares about must not reset everything else: a payload as small as
// `{"risk_control_enabled":true}` used to clear site_name, after which
// getStringOrDefault rendered the empty value as the built-in default and the
// login page silently changed name.

func TestPricePageSelectionRoundTrip(t *testing.T) {
	const key = service.SettingKeyModelPlazaVisibleModels
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{service.SettingKeyModelPlazaEnabled: "false"})
	rules := service.PlazaVisibleModels{53: {"claude-fable-5-1", "claude-fable-5"}, 54: {}}
	rec := doUpdateSettings(t, h, map[string]any{key: rules}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var result struct {
		Data struct {
			Rules service.PlazaVisibleModels `json:"model_plaza_visible_models"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	require.Equal(t, rules, result.Data.Rules)
	rt := h.settingService.GetModelPlazaRuntime(t.Context())
	require.False(t, rt.Enabled)
	require.Equal(t, rules, rt.VisibleModels)
	rec = doUpdateSettings(t, h, map[string]any{"model_plaza_enabled": true}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.NotContains(t, repo.lastUpdates, key)
	require.Equal(t, rules, h.settingService.GetModelPlazaRuntime(t.Context()).VisibleModels)
	for _, invalid := range []any{nil, service.PlazaVisibleModels{0: {}}, service.PlazaVisibleModels{1: nil}, service.PlazaVisibleModels{2: {""}}} {
		rec = doUpdateSettings(t, h, map[string]any{key: invalid}, nil)
		require.Equal(t, http.StatusBadRequest, rec.Code)
	}
	require.Equal(t, rules, h.settingService.GetModelPlazaRuntime(t.Context()).VisibleModels)
	rec = doUpdateSettings(t, h, map[string]any{key: service.PlazaVisibleModels{}}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "{}", repo.values[key])
	repo.values[key] = "invalid"
	require.False(t, h.settingService.GetModelPlazaRuntime(t.Context()).Enabled)
}

func TestUpdateSettingsPartialPayloadKeepsUnsentKeys(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeySiteName:         "Example Gateway",
		service.SettingKeySiteSubtitle:     "Example Gateway Platform",
		service.SettingKeySMTPHost:         "smtp.example.com",
		service.SettingKeySMTPFrom:         "noreply@example.com",
		service.SettingKeyTurnstileEnabled: "true",
	})

	rec := doUpdateSettings(t, h, map[string]any{"risk_control_enabled": true}, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	require.Equal(t, "true", repo.values[service.SettingKeyRiskControlEnabled],
		"the field the caller actually sent must be written")

	require.Equal(t, "Example Gateway", repo.values[service.SettingKeySiteName])
	require.Equal(t, "Example Gateway Platform", repo.values[service.SettingKeySiteSubtitle])
	require.Equal(t, "smtp.example.com", repo.values[service.SettingKeySMTPHost])
	require.Equal(t, "noreply@example.com", repo.values[service.SettingKeySMTPFrom])
	require.Equal(t, "true", repo.values[service.SettingKeyTurnstileEnabled])
}

// Claude Code 版本三项曾在保存时被写成零值：自动同步变 false、手动版本变空，
// 导致任意一次后台保存都会关掉版本自动同步。
func TestUpdateSettingsPartialPayloadKeepsClaudeCodeVersionSettings(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeyClaudeCodeClientVersion:          "2.1.330",
		service.SettingKeyClaudeCodeClientVersionSynced:    "2.1.331",
		service.SettingKeyClaudeCodeVersionAutoSyncEnabled: "true",
	})

	rec := doUpdateSettings(t, h, map[string]any{"risk_control_enabled": true}, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	require.Equal(t, "2.1.330", repo.values[service.SettingKeyClaudeCodeClientVersion])
	require.Equal(t, "true", repo.values[service.SettingKeyClaudeCodeVersionAutoSyncEnabled])
	require.Equal(t, "2.1.331", repo.values[service.SettingKeyClaudeCodeClientVersionSynced])
}

func TestUpdateSettingsWritesClaudeCodeVersionSettingsWhenSent(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeyClaudeCodeVersionAutoSyncEnabled: "true",
	})

	rec := doUpdateSettings(t, h, map[string]any{
		"claude_code_client_version":            "2.1.329",
		"claude_code_version_auto_sync_enabled": false,
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	require.Equal(t, "2.1.329", repo.values[service.SettingKeyClaudeCodeClientVersion])
	require.Equal(t, "false", repo.values[service.SettingKeyClaudeCodeVersionAutoSyncEnabled])
}

// A full payload keeps whole-document semantics: fields explicitly set to their
// zero value are still cleared.
func TestUpdateSettingsFullPayloadStillClearsSentEmptyFields(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeySiteName: "Example Gateway",
	})

	rec := doUpdateSettings(t, h, map[string]any{"site_name": ""}, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	require.Equal(t, "", repo.values[service.SettingKeySiteName],
		"an explicitly sent empty value is a deliberate clear, not an omission")
}

// smtp_from_email is the one request field whose JSON name differs from its
// setting key; the alias keeps it from being treated as always-omitted.
func TestUpdateSettingsSMTPFromAliasIsWritable(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeySMTPFrom: "old@example.com",
	})

	rec := doUpdateSettings(t, h, map[string]any{"smtp_from_email": "new@example.com"}, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	require.Equal(t, "new@example.com", repo.values[service.SettingKeySMTPFrom])
}

func TestUpdateSettingsGrokDefaultBaseURLModeIsWritable(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeyGrokDefaultBaseURLMode: service.GrokDefaultBaseURLModeCLI,
	})

	rec := doUpdateSettings(t, h, map[string]any{
		"grok_default_base_url_mode": service.GrokDefaultBaseURLModeEUWest1,
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, service.GrokDefaultBaseURLModeEUWest1, repo.values[service.SettingKeyGrokDefaultBaseURLMode])
}

func TestUpdateSettingsWhiteLabelSurvivesLegacyWritesAndRestart(t *testing.T) {
	const key = service.SettingKeyWhiteLabelEnabled
	// A pre-white-label database has no mode row. A legacy admin client
	// that only knows about site_name must not change the mode on save.
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeyRegistrationEnabled: "true",
		service.SettingKeySiteName:            "Example",
		service.SettingKeyDocURL:              "https://www.aifxo.com/guide",
	})
	old := doUpdateSettings(t, h, map[string]any{"site_name": "Example"}, nil)
	require.Equal(t, http.StatusOK, old.Code)
	require.Contains(t, old.Body.String(), `"white_label_enabled":false`)
	require.NotContains(t, repo.values, key)

	invalidated := 0
	h.settingService.SetOnUpdateCallback(func() { invalidated++ })
	enabled := doUpdateSettings(t, h, map[string]any{key: true}, nil)
	require.Equal(t, http.StatusOK, enabled.Code)
	require.Contains(t, enabled.Body.String(), `"white_label_enabled":true`)
	require.Contains(t, enabled.Body.String(), `"doc_url":"https://www.aifxo.com/guide"`)
	require.Equal(t, "true", repo.values[key])
	require.Positive(t, invalidated)
	changed := diffSettings(&service.SystemSettings{}, &service.SystemSettings{WhiteLabelEnabled: true}, nil, nil, UpdateSettingsRequest{})
	require.Contains(t, changed, key)

	restarted, _ := newStepUpSwitchTestHandler(t, repo.values)
	require.NoError(t, restarted.settingService.InitializeDefaultSettings(t.Context()))
	public, err := restarted.settingService.GetPublicSettings(t.Context())
	require.NoError(t, err)
	require.True(t, public.WhiteLabelEnabled)
	require.Empty(t, public.DocURL)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
	restarted.GetSettings(c)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"white_label_enabled":true`)
	require.Contains(t, rec.Body.String(), `"doc_url":"https://www.aifxo.com/guide"`)

	legacy := doUpdateSettings(t, restarted, map[string]any{"site_name": "Updated Example"}, nil)
	require.Equal(t, http.StatusOK, legacy.Code)
	require.Contains(t, legacy.Body.String(), `"white_label_enabled":true`)
	require.Equal(t, "true", repo.values[key])
	invalid := doUpdateSettings(t, restarted, map[string]any{key: nil}, nil)
	require.Equal(t, http.StatusBadRequest, invalid.Code)
	require.Equal(t, "true", repo.values[key])

	disabled := doUpdateSettings(t, restarted, map[string]any{key: false}, nil)
	require.Equal(t, http.StatusOK, disabled.Code)
	require.Equal(t, "false", repo.values[key])
	public, err = restarted.settingService.GetPublicSettings(t.Context())
	require.NoError(t, err)
	require.False(t, public.WhiteLabelEnabled)
	require.Equal(t, "Updated Example", public.SiteName)
	require.Equal(t, "https://www.aifxo.com/guide", public.DocURL)
}

func TestUpdateSettingsCCSwitchDownload(t *testing.T) {
	const (
		enabled = service.SettingKeyCCSwitchDownloadEnabled
		address = service.SettingKeyCCSwitchDownloadURL
		link    = "https://downloads.example.com/cc-switch"
	)
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{service.SettingKeyHideCcsImportButton: "true"})
	legacy := doUpdateSettings(t, h, map[string]any{"site_name": "Example"}, nil)
	require.Equal(t, http.StatusOK, legacy.Code)
	require.NotContains(t, repo.values, enabled)
	require.NotContains(t, repo.values, address)
	require.Contains(t, legacy.Body.String(), `"cc_switch_download_enabled":false`)

	custom := doUpdateSettings(t, h, map[string]any{enabled: true, address: "  " + link + "  "}, nil)
	require.Equal(t, http.StatusOK, custom.Code)
	require.Contains(t, custom.Body.String(), `"cc_switch_download_enabled":true`)
	require.Contains(t, custom.Body.String(), `"cc_switch_download_url":"https://downloads.example.com/cc-switch"`)
	require.Equal(t, "true", repo.values[service.SettingKeyHideCcsImportButton])
	require.Equal(t, link, repo.values[address])

	disabled := doUpdateSettings(t, h, map[string]any{enabled: false}, nil)
	require.Equal(t, http.StatusOK, disabled.Code)
	require.Equal(t, "false", repo.values[enabled])
	require.Equal(t, link, repo.values[address])
	require.NotContains(t, repo.lastUpdates, address)

	invalid := doUpdateSettings(t, h, map[string]any{enabled: true, address: "javascript:alert(1)"}, nil)
	require.Equal(t, http.StatusBadRequest, invalid.Code)
	require.Equal(t, "false", repo.values[enabled])
	require.Equal(t, link, repo.values[address])

	cleared := doUpdateSettings(t, h, map[string]any{address: ""}, nil)
	require.Equal(t, http.StatusOK, cleared.Code)
	require.NotContains(t, repo.lastUpdates, enabled)
	require.Equal(t, "", repo.values[address])
	require.Contains(t, cleared.Body.String(), `"cc_switch_download_url":""`)

	changed := diffSettings(&service.SystemSettings{}, &service.SystemSettings{
		CCSwitchDownloadEnabled: true, CCSwitchDownloadURL: link,
	}, nil, nil, UpdateSettingsRequest{})
	require.Contains(t, changed, enabled)
	require.Contains(t, changed, address)
	require.NotContains(t, changed, link)
}

func TestUpdateSettingsSignupAPIKeyGroups(t *testing.T) {
	const (
		enabled = service.SettingKeySignupAPIKeyEnabled
		groups  = service.SettingKeySignupAPIKeyGroupIDs
	)
	h, repo := newStepUpSwitchTestHandler(t, nil)
	h.settingService.SetDefaultSubscriptionGroupReader(astraSettingsGroupReader{})
	get := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
		h.GetSettings(c)
		return rec
	}
	check := func(rec *httptest.ResponseRecorder, wantEnabled bool, wantIDs []int64) {
		t.Helper()
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var result struct {
			Data struct {
				Enabled *bool   `json:"signup_api_key_enabled"`
				IDs     []int64 `json:"signup_api_key_group_ids"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
		require.NotNil(t, result.Data.Enabled)
		require.Equal(t, wantEnabled, *result.Data.Enabled)
		require.Equal(t, wantIDs, result.Data.IDs)
	}

	check(get(), false, []int64{})
	ids := []int64{11, 12}
	require.Equal(t, http.StatusBadRequest, doUpdateSettings(t, h, map[string]any{enabled: true, groups: []int64{11, 999}}, nil).Code)
	check(get(), false, []int64{})
	check(doUpdateSettings(t, h, map[string]any{enabled: true, groups: ids}, nil), true, ids)
	check(get(), true, ids)
	check(doUpdateSettings(t, h, map[string]any{"site_name": "Example"}, nil), true, ids)
	require.NotContains(t, repo.lastUpdates, enabled)
	require.NotContains(t, repo.lastUpdates, groups)
	check(doUpdateSettings(t, h, map[string]any{enabled: false}, nil), false, ids)
	require.NotContains(t, repo.lastUpdates, groups)
	check(doUpdateSettings(t, h, map[string]any{groups: []int64{}}, nil), false, []int64{})
	require.NotContains(t, repo.lastUpdates, enabled)
	check(get(), false, []int64{})

	changed := diffSettings(&service.SystemSettings{}, &service.SystemSettings{
		SignupAPIKeyEnabled: true, SignupAPIKeyGroupIDs: ids,
	}, nil, nil, UpdateSettingsRequest{})
	require.Contains(t, changed, enabled)
	require.Contains(t, changed, groups)
}

func TestUpdateSettingsRejectsTwoCaptchaProviders(t *testing.T) {
	h, _ := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeyTurnstileEnabled:   "true",
		service.SettingKeyTurnstileSiteKey:   "site-key",
		service.SettingKeyTurnstileSecretKey: "turnstile-secret",
	})

	rec := doUpdateSettings(t, h, map[string]any{
		"turnstile_enabled":                true,
		"turnstile_site_key":               "site-key",
		"turnstile_secret_key":             "turnstile-secret",
		"tencent_captcha_enabled":          true,
		"tencent_captcha_app_id":           "123456789",
		"tencent_captcha_app_secret_key":   "app-secret",
		"tencent_captcha_cloud_secret_id":  "cloud-secret-id",
		"tencent_captcha_cloud_secret_key": "cloud-secret-key",
	}, nil)

	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "cannot be enabled at the same time")
}

func TestUpdateSettingsRequiresFourTencentCaptchaCredentialsWhenEnabled(t *testing.T) {
	h, _ := newStepUpSwitchTestHandler(t, map[string]string{})

	rec := doUpdateSettings(t, h, map[string]any{
		"tencent_captcha_enabled": true,
		"tencent_captcha_app_id":  "123456789",
	}, nil)

	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "AppSecretKey")
}

func TestUpdateSettingsRetainsStoredTencentCaptchaCredentialsWhenInputsEmpty(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeyTencentCaptchaAppSecretKey:   "stored-app-secret",
		service.SettingKeyTencentCaptchaCloudSecretID:  "stored-cloud-secret-id",
		service.SettingKeyTencentCaptchaCloudSecretKey: "stored-cloud-secret-key",
	})

	rec := doUpdateSettings(t, h, map[string]any{
		"tencent_captcha_enabled":          true,
		"tencent_captcha_app_id":           "123456789",
		"tencent_captcha_app_secret_key":   "",
		"tencent_captcha_cloud_secret_id":  "",
		"tencent_captcha_cloud_secret_key": "",
	}, nil)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "stored-app-secret", repo.values[service.SettingKeyTencentCaptchaAppSecretKey])
	require.Equal(t, "stored-cloud-secret-id", repo.values[service.SettingKeyTencentCaptchaCloudSecretID])
	require.Equal(t, "stored-cloud-secret-key", repo.values[service.SettingKeyTencentCaptchaCloudSecretKey])
}

// 天御站点决定前端加载哪个 SDK 与服务端打哪个接入点，两端必须一致。
// 部分载荷把它重置回中国站，会让已配国际站的部署在下一次任意保存后整体失效。
func TestUpdateSettingsPartialPayloadKeepsTencentCaptchaRegion(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeyTencentCaptchaRegion: service.TencentCaptchaRegionINTL,
	})

	rec := doUpdateSettings(t, h, map[string]any{"risk_control_enabled": true}, nil)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, service.TencentCaptchaRegionINTL,
		repo.values[service.SettingKeyTencentCaptchaRegion])
}

func TestUpdateSettingsNormalizesUnknownTencentCaptchaRegion(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeyTencentCaptchaRegion: service.TencentCaptchaRegionINTL,
	})

	rec := doUpdateSettings(t, h, map[string]any{"tencent_captcha_region": "sgp"}, nil)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, service.TencentCaptchaRegionCN,
		repo.values[service.SettingKeyTencentCaptchaRegion],
		"未知站点必须落回中国站，不能写入无法识别的值")
}

func TestUpdateSettingsWritesTencentCaptchaRegionWhenSent(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})

	rec := doUpdateSettings(t, h, map[string]any{"tencent_captcha_region": "intl"}, nil)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, service.TencentCaptchaRegionINTL,
		repo.values[service.SettingKeyTencentCaptchaRegion])
}

func TestUpdateSettingsValidatesTencentCaptchaAppIDWhenEnabledFlagIsOmitted(t *testing.T) {
	h, _ := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeyTencentCaptchaEnabled:        "true",
		service.SettingKeyTencentCaptchaAppID:          "123456789",
		service.SettingKeyTencentCaptchaAppSecretKey:   "stored-app-secret",
		service.SettingKeyTencentCaptchaCloudSecretID:  "stored-cloud-secret-id",
		service.SettingKeyTencentCaptchaCloudSecretKey: "stored-cloud-secret-key",
	})

	rec := doUpdateSettings(t, h, map[string]any{
		"tencent_captcha_app_id": "not-a-number",
	}, nil)

	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "positive integer")
}

// subscription_enabled is an opt-out switch: an explicit false is written as-is,
// and a later payload that omits the field keeps the stored value.
func TestUpdateSettingsSubscriptionEnabledIsWritableAndKeptWhenOmitted(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeySubscriptionEnabled: "true",
	})

	rec := doUpdateSettings(t, h, map[string]any{"subscription_enabled": false}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "false", repo.values[service.SettingKeySubscriptionEnabled])

	rec = doUpdateSettings(t, h, map[string]any{"site_name": "Example Gateway"}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "false", repo.values[service.SettingKeySubscriptionEnabled],
		"a payload without subscription_enabled must not flip the stored value back to true")
}

func TestStreamTimeoutSettingsAdminRoundTrip(t *testing.T) {
	cfg := &config.Config{Gateway: config.GatewayConfig{StreamFirstTokenTimeout: 135}}
	h := &SettingHandler{settingService: service.NewSettingService(newTestSettingRepo(), cfg)}
	call := func(method, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(method, "/api/v1/admin/settings/stream-timeout", bytes.NewBufferString(body))
		if method == http.MethodGet {
			h.GetStreamTimeoutSettings(c)
		} else {
			h.UpdateStreamTimeoutSettings(c)
		}
		return rec
	}
	require.Contains(t, call("GET", "").Body.String(), `"default_seconds":135`)
	base := `{"enabled":false,"action":"none","temp_unsched_minutes":1,"threshold_count":1,"threshold_window_minutes":1`
	require.Equal(t, 400, call("PUT", base+`,"first_token":{"group_timeout_seconds":{"9":601}}}`).Code)
	require.Equal(t, 200, call("PUT", base+`,"first_token":{"timeout_seconds":150,"retry_enabled":true,"group_timeout_seconds":{"9":0}}}`).Code)
	require.Equal(t, 200, call("PUT", base+"}").Code)
	raw := call("GET", "").Body.String()
	require.Contains(t, raw, `"timeout_seconds":150`)
	require.Contains(t, raw, `"retry_enabled":true`)
	require.Contains(t, raw, `"group_timeout_seconds":{"9":0}`)
	for _, invalid := range []string{`"group_high_effort_timeout_seconds":{"0":45}`, `"budget_seconds":601`, `"group_high_effort_budget_seconds":{"9":-1}`, `"disconnect_policy":"bad"`, `"group_disconnect_policy":{"9":"invalid"}`, `"relay_enabled":"yes"`} {
		require.Equal(t, 400, call("PUT", base+`,"first_token":{`+invalid+`}}`).Code)
	}
	require.Contains(t, call("GET", "").Body.String(), `"timeout_seconds":150`)
	const tiers = `,"first_token":{"split_by_effort":true,"timeout_seconds":0,"high_effort_timeout_seconds":115,"budget_seconds":0,"group_high_effort_budget_seconds":{"9":185},"disconnect_policy":"before_first","group_disconnect_policy":{"9":"never"},"relay_enabled":true}}`
	require.Equal(t, 200, call("PUT", base+tiers).Code)
	require.Equal(t, 200, call("PUT", base+"}").Code)
	raw = call("GET", "").Body.String()
	for _, field := range []string{`"timeout_seconds":0`, `"high_effort_timeout_seconds":115`, `"group_high_effort_budget_seconds":{"9":185}`, `"group_disconnect_policy":{"9":"never"}`, `"relay_enabled":true`} {
		require.Contains(t, raw, field)
	}
}
