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
	require.Equal(t, CodexLongSessionPolicy{"smart", 10, 20, 50, 96}, cfg.ForGroup(17))
	fallback, err := (*SettingService)(nil).GetCodexLongSession(ctx)
	require.NoError(t, err)
	require.Equal(t, "off", fallback.Global.Mode)
	for _, p := range []CodexLongSessionPolicy{
		{"bad", 1, 2, 3, 4}, {"smart", 0, 1, 2, 3}, {"smart", 2, 1, 2, 3}, {"smart", 1, 3, 2, 3}, {"observe", 1, 2, 3, 2}, {"off", 1, 2, 3, 97},
	} {
		require.Error(t, pairSettings(p).Validate())
	}
	cfg = pairSettings(CodexLongSessionPolicy{"observe", 10, 20, 50, 96})
	cfg.Groups["21"] = CodexLongSessionPolicy{"smart", 1, 2, 3, 4}
	require.NoError(t, svc.SetCodexLongSession(ctx, cfg))
	got, err := svc.GetCodexLongSession(ctx)
	require.NoError(t, err)
	require.Equal(t, "observe", got.ForGroup(17).Mode)
	require.Equal(t, "smart", got.ForGroup(21).Mode)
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
