//go:build unit

package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const codexLongSessionPath = "/api/v1/admin/settings/codex-long-session"

type codexSettingsRepo struct {
	settingHandlerRepoStub
}

func (r *codexSettingsRepo) Set(ctx context.Context, key, value string) error {
	return r.SetMultiple(ctx, map[string]string{key: value})
}

func codexSettingsRouter(repo *codexSettingsRepo) *gin.Engine {
	h := NewSettingHandler(service.NewSettingService(repo, &config.Config{}), nil, nil, nil, nil, nil, nil)
	r := gin.New()
	r.GET(codexLongSessionPath, h.GetCodexLongSession)
	r.PUT(codexLongSessionPath, h.UpdateCodexLongSession)
	r.GET(codexLongSessionPath+"/metrics", h.GetCodexLongSessionMetrics)
	return r
}

func codexSettingsHTTP(t *testing.T, r http.Handler, method, path, body string, want int) json.RawMessage {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, want, rec.Code, rec.Body.String())
	var result struct {
		Code int             `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	if want == http.StatusOK {
		require.Zero(t, result.Code)
		require.NotEmpty(t, result.Data)
	} else {
		require.NotZero(t, result.Code)
	}
	return result.Data
}

func TestCodexLongSessionSettingsRoundTrip(t *testing.T) {
	repo := &codexSettingsRepo{}
	repo.values = map[string]string{service.SettingKeyRegistrationEnabled: "false"}
	r := codexSettingsRouter(repo)
	const initial = `{"global":{"mode":"smart","stats_mib":10,"soft_mib":60,"hard_mib":96,"recovery_mib":128,"history_images_enabled":true,"history_images_mib":80,"forward_budget_mib":512,"forward_budget_auto":true},"groups":{}}`
	const saved = `{"global":{"mode":"observe","stats_mib":8,"soft_mib":15,"hard_mib":40,"recovery_mib":80},"groups":{"17":{"mode":"smart","stats_mib":2,"soft_mib":5,"hard_mib":30,"recovery_mib":96}}}`
	get := func(router http.Handler) string {
		return string(codexSettingsHTTP(t, router, http.MethodGet, codexLongSessionPath, "", http.StatusOK))
	}
	require.JSONEq(t, initial, get(r))
	legacy := strings.Replace(initial, `,"forward_budget_auto":true`, "", 1)
	codexSettingsHTTP(t, r, http.MethodPut, codexLongSessionPath, legacy, http.StatusOK)
	require.JSONEq(t, legacy, get(codexSettingsRouter(repo)))
	disabled := strings.Replace(initial, `"smart"`, `"off"`, 1)
	require.JSONEq(t, disabled, string(codexSettingsHTTP(t, r, http.MethodPut, codexLongSessionPath, disabled, http.StatusOK)))
	require.JSONEq(t, disabled, get(codexSettingsRouter(repo)))
	require.JSONEq(t, saved, string(codexSettingsHTTP(t, r, http.MethodPut, codexLongSessionPath, saved, http.StatusOK)))
	require.JSONEq(t, saved, get(r))
	require.JSONEq(t, saved, get(codexSettingsRouter(repo)))
	require.Len(t, repo.values, 2)
	require.Equal(t, "false", repo.values[service.SettingKeyRegistrationEnabled])
	require.JSONEq(t, saved, repo.values["codex_long_session_v1"])

	for _, bad := range []string{
		`{`, `{}`,
		strings.Replace(initial, `"forward_budget_mib":512`, `"forward_budget_mib":31`, 1),
		strings.Replace(initial, `"forward_budget_mib":512`, `"forward_budget_mib":65537`, 1),
		strings.Replace(initial, `"history_images_mib":80`, `"history_images_mib":97`, 1),
		strings.Replace(initial, `"history_images_mib":80`, `"history_images_mib":9`, 1),
		strings.Replace(saved, `"observe"`, `"unknown"`, 1),
		strings.Replace(saved, `"stats_mib":8`, `"stats_mib":0`, 1),
		strings.Replace(saved, `"soft_mib":15`, `"soft_mib":7`, 1),
		strings.Replace(saved, `"hard_mib":40`, `"hard_mib":39.5`, 1),
		strings.Replace(saved, `"17"`, `"0"`, 1),
		strings.Replace(saved, `"hard_mib":30`, `"hard_mib":4`, 1),
		strings.Replace(initial, `"hard_mib":96`, `"hard_mib":97`, 1),
		strings.Replace(saved, `"recovery_mib":96`, `"recovery_mib":129`, 1),
		strings.Replace(saved, `"recovery_mib":96`, `"recovery_mib":29`, 1),
	} {
		repo.lastUpdates = nil
		codexSettingsHTTP(t, r, http.MethodPut, codexLongSessionPath, bad, http.StatusBadRequest)
		require.Nil(t, repo.lastUpdates)
	}
	require.JSONEq(t, saved, get(codexSettingsRouter(repo)))
	codexSettingsHTTP(t, r, http.MethodPut, codexLongSessionPath, initial, http.StatusOK)
	require.JSONEq(t, initial, get(r))
}

func TestCodexLongSessionMetricsAllowlist(t *testing.T) {
	r := codexSettingsRouter(&codexSettingsRepo{})
	service.CodexIngressSample{Compact: true, Rejected: true}.Record(nil)
	data := codexSettingsHTTP(t, r, http.MethodGet, codexLongSessionPath+"/metrics", "", http.StatusOK)
	var metrics map[string]any
	require.NoError(t, json.Unmarshal(data, &metrics))
	allowed := strings.Fields(`requests large_requests soft_candidates soft_hints rejected_413 upstream_413 duplicates busy recovery_admitted recovery_busy early_413
 raw_bytes decoded_bytes history_image_bytes forwarded_bytes transfer_before_bytes transfer_saved_bytes transfer_compressed transfer_415
 delta_hit delta_skip delta_fallback delta_failed delta_saved_bytes compact_attempts compact_success compact_failed
 compact_before_bytes compact_after_bytes compact_pairs ws_message_bytes ws_rejected history_images_reduced history_images_saved_bytes forward_busy forward_too_large forward_auto_mib forward_inflight_bytes forward_user_busy
 forward_available_bytes forward_global_busy forward_queue_depth forward_waited forward_admitted_after_wait forward_wait_timeout forward_queue_full forward_wait_canceled`)
	for _, stage := range []string{"read", "decode", "queue", "upload", "first", "compress"} {
		allowed = append(allowed, "avg_"+stage+"_ms", stage+"_samples")
	}
	require.Len(t, metrics, len(allowed)+1)
	for _, name := range allowed {
		require.IsType(t, float64(0), metrics[name], name)
	}
	failures, ok := metrics["failures"].(map[string]any)
	require.True(t, ok)
	require.Contains(t, failures, "too_large")
	reasons := strings.Fields("busy duplicate canceled too_large upstream_413 gateway rejected incomplete")
	for reason, count := range failures {
		require.Contains(t, reasons, reason)
		require.IsType(t, float64(0), count)
	}
}
