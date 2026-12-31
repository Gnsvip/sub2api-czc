//go:build unit

package service

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestCodexLongSessionPolicyAndMetrics(t *testing.T) {
	ctx := context.Background()
	repo := newMockSettingRepo()
	svc := NewSettingService(repo, &config.Config{})
	cfg, err := svc.GetCodexLongSession(ctx)
	require.NoError(t, err)
	require.Equal(t, CodexLongSessionPolicy{Mode: "smart", StatsMiB: 10, SoftMiB: 60, HardMiB: 96, RecoveryMiB: 128, HistoryImagesEnabled: true, HistoryImagesMiB: 80, ForwardBudgetMiB: 512, ForwardBudgetAuto: true}, cfg.ForGroup(17))
	fallback, err := (*SettingService)(nil).GetCodexLongSession(ctx)
	require.NoError(t, err)
	require.Equal(t, "off", fallback.Global.Mode)
	for _, p := range []CodexLongSessionPolicy{
		{Mode: "bad", StatsMiB: 1, SoftMiB: 2, HardMiB: 3, RecoveryMiB: 4}, {Mode: "smart", StatsMiB: 0, SoftMiB: 1, HardMiB: 2, RecoveryMiB: 3}, {Mode: "smart", StatsMiB: 2, SoftMiB: 1, HardMiB: 2, RecoveryMiB: 3}, {Mode: "smart", StatsMiB: 1, SoftMiB: 3, HardMiB: 2, RecoveryMiB: 3}, {Mode: "observe", StatsMiB: 1, SoftMiB: 2, HardMiB: 3, RecoveryMiB: 2}, {Mode: "off", StatsMiB: 1, SoftMiB: 2, HardMiB: 3, RecoveryMiB: 129},
		{Mode: "smart", StatsMiB: 10, SoftMiB: 60, HardMiB: 97, RecoveryMiB: 128},
	} {
		require.Error(t, pairSettings(p).Validate())
	}
	cfg = pairSettings(CodexLongSessionPolicy{Mode: "observe", StatsMiB: 10, SoftMiB: 20, HardMiB: 50, RecoveryMiB: 96})
	cfg.Groups["21"] = CodexLongSessionPolicy{Mode: "smart", StatsMiB: 1, SoftMiB: 2, HardMiB: 3, RecoveryMiB: 4}
	require.NoError(t, svc.SetCodexLongSession(ctx, cfg))
	got, err := svc.GetCodexLongSession(ctx)
	require.NoError(t, err)
	require.Equal(t, "observe", got.ForGroup(17).Mode)
	require.Equal(t, "smart", got.ForGroup(21).Mode)
	require.Equal(t, cfg, got, "missing fields in stored policies must not inherit lossy processing or a new quota")
	ws := svc.WithCodexWebSocketPolicy(ctx, 21, got.ForGroup(21))
	require.True(t, CodexLongSessionActive(ws))
	delete(cfg.Groups, "21")
	require.NoError(t, svc.SetCodexLongSession(ctx, cfg))
	require.True(t, CodexLongSessionActive(ws))
	require.Equal(t, "observe", RefreshCodexWebSocketPolicy(ws).Mode)
	require.False(t, CodexLongSessionActive(ws))
	body := []byte(`{"model":"gpt-5.4","input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,AAAA"}]},{"type":"function_call_output","output":[{"type":"input_image","image_url":"data:image/png;base64,YWJj"}]},{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,current-private-image"}]}]}`)
	require.Equal(t, int64(8), CodexHistoricalImageBytes(body))
	huge := make([]byte, (3<<20)+1)
	require.True(t, CodexWSBodyAllowed(got.Global, huge, "gpt-5.4"))
	require.False(t, CodexWSBodyAllowed(got.ForGroup(21), huge, "gpt-5.4"))
	require.True(t, CodexWSBodyAllowed(got.ForGroup(21), huge[:3<<20], "gpt-5.4"))
	metrics, err := json.Marshal(CodexLongSessionMetrics())
	require.NoError(t, err)
	require.NotContains(t, string(metrics), "private-image")
	require.NotContains(t, string(metrics), "YWJj")
}

func pairSettings(p CodexLongSessionPolicy) CodexLongSessionSettings {
	return CodexLongSessionSettings{Global: p, Groups: map[string]CodexLongSessionPolicy{}}
}

func TestCodexLongSessionV2RequiresOneItemAndTerminal(t *testing.T) {
	for _, n := range []int{0, 1, 2} {
		ctx := WithCodexHTTPState(WithCodexLongSession(context.Background(), CodexLongSessionPolicy{Mode: "smart"}), true, true)
		req, err := http.NewRequestWithContext(ctx, "POST", "/v1/responses", nil)
		require.NoError(t, err)
		c := &gin.Context{Request: req}
		MarkOpenAINativeCompactionV2(c)
		for i := 0; i < n; i++ {
			observeCodexCompactEvent(c, "response.output_item.done", []byte(`{"item":{"type":"compaction"}}`))
		}
		MarkCodexHTTPSuccess(c)
		require.False(t, CodexHTTPCompleted(ctx))
		observeCodexCompactEvent(c, "response.completed", nil)
		MarkCodexHTTPSuccess(c)
		require.Equal(t, n == 1, CodexHTTPCompleted(ctx))
	}
}

func TestCodexLongSessionSummaryMetadataIsOnlyAHint(t *testing.T) {
	for _, tc := range []struct {
		header, body string
		skip         bool
	}{
		{`{"request_kind":"compaction"}`, `{}`, true},
		{`{"request_kind":"turn"}`, `{}`, false},
		{"", `{"client_metadata":{"x-codex-turn-metadata":"{\"request_kind\":\"compaction\"}"}}`, true},
		{"", `{"client_metadata":{"request_kind":"compaction"}}`, true},
		{"", `{"client_metadata":{"x-codex-turn-state":"opaque"}}`, true},
		{"", `{"client_metadata":{"compaction":{"trigger":"auto"}}}`, true},
		{"", `{"client_metadata":{"x-codex-turn-metadata":"{\"request_kind\":\"turn\"}"}}`, false},
	} {
		h := http.Header{}
		if tc.header != "" {
			h.Set("X-Codex-Turn-Metadata", tc.header)
		}
		require.Equal(t, tc.skip, ProtectCodexTurnMetadata(h, []byte(tc.body)))
		require.False(t, IsCodexRecoveryEnvelope([]byte(tc.body), false))
	}
}
