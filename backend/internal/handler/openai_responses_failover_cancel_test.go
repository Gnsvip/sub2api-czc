//go:build unit

package handler

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// openAIResponsesFailoverCancelUpstream 固定返回 HTTP 520，可在首次上游调用时
// 触发回调（用于模拟“上游在途期间客户端断开”）。
type openAIResponsesFailoverCancelUpstream struct {
	service.HTTPUpstream
	mu         sync.Mutex
	accountIDs []int64
	onFirstDo  func()
}

func (u *openAIResponsesFailoverCancelUpstream) Do(_ *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	u.mu.Lock()
	u.accountIDs = append(u.accountIDs, accountID)
	first := len(u.accountIDs) == 1
	u.mu.Unlock()
	if first && u.onFirstDo != nil {
		u.onFirstDo()
	}
	return &http.Response{
		StatusCode: 520,
		Header:     http.Header{"Content-Type": []string{"text/html"}},
		Body:       io.NopCloser(bytes.NewBufferString("<html>520: unknown error</html>")),
	}, nil
}

func (u *openAIResponsesFailoverCancelUpstream) calls() []int64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]int64(nil), u.accountIDs...)
}

func newOpenAIResponsesFailoverTestHandler(t *testing.T, upstream service.HTTPUpstream) *OpenAIGatewayHandler {
	t.Helper()
	return newResponsesHandlerWithTimeoutSettings(t, upstream, nil)
}

func newResponsesHandlerWithTimeoutSettings(t *testing.T, upstream service.HTTPUpstream, settings *service.SettingService) *OpenAIGatewayHandler {
	t.Helper()
	return newFirstTokenSessionHandler(t, upstream, settings, nil)
}

func newFirstTokenSessionHandler(t *testing.T, upstream service.HTTPUpstream, settings *service.SettingService, cache service.GatewayCache) *OpenAIGatewayHandler {
	t.Helper()
	accounts := []service.Account{
		{
			ID:          1,
			Name:        "responses-account-1",
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeOAuth,
			Status:      service.StatusActive,
			Schedulable: true,
			Concurrency: 0,
			Priority:    0,
			Credentials: map[string]any{"access_token": "token-1"},
			Extra:       astraHandlerExtra("healthy"),
		},
		{
			ID:          2,
			Name:        "responses-account-2",
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeOAuth,
			Status:      service.StatusActive,
			Schedulable: true,
			Concurrency: 0,
			Priority:    1,
			Credentials: map[string]any{"access_token": "token-2"},
			Extra:       astraHandlerExtra("healthy"),
		},
	}
	accountRepo := openAIImagesFailoverAccountRepo{accounts: accounts}
	cfg := &config.Config{RunMode: config.RunModeSimple}
	gatewayService := service.NewOpenAIGatewayService(
		accountRepo,
		nil,
		nil,
		nil,
		nil,
		nil,
		cache,
		cfg,
		nil,
		nil,
		nil,
		nil,
		nil,
		upstream,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		settings,
		nil,
	)
	gatewayService.DisableOpenAITiboRouteForTest()
	billingService := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingService.Stop)
	concurrencyService := service.NewConcurrencyService(nil)
	handler := NewOpenAIGatewayHandler(
		gatewayService,
		concurrencyService,
		billingService,
		service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg),
		nil,
		nil,
		nil,
		nil,
		cfg,
	)
	handler.maxAccountSwitches = 10
	return handler
}

func newOpenAIResponsesFailoverTestContext(t *testing.T, ctx context.Context) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	groupID := int64(3131)
	body := []byte(`{"model":"gpt-5.1","stream":false,"input":"hello"}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
	if ctx != nil {
		req = req.WithContext(ctx)
	}
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{
		ID:      99,
		GroupID: &groupID,
		Group: &service.Group{
			ID:       groupID,
			Platform: service.PlatformOpenAI,
		},
		User: &service.User{ID: 100},
	})
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 100, Concurrency: 0})
	return c, rec
}

// TestOpenAIGatewayHandlerResponses_FailoverAbortsWhenClientDisconnected 复现
// #4257：客户端在上游请求在途期间断开，上游随后返回可 failover 的 520。
// 期望：不再用已取消的 context 重新选号（不触达账号 2）、不把取消误报成
// 502 账号耗尽、请求按 499 归类。
func TestOpenAIGatewayHandlerResponses_FailoverAbortsWhenClientDisconnected(t *testing.T) {
	gin.SetMode(gin.TestMode)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	upstream := &openAIResponsesFailoverCancelUpstream{onFirstDo: cancel}
	handler := newOpenAIResponsesFailoverTestHandler(t, upstream)
	c, rec := newOpenAIResponsesFailoverTestContext(t, ctx)

	handler.Responses(c)

	require.Equal(t, []int64{1}, upstream.calls(), "客户端断开后不应再切换到账号 2")
	require.Equal(t, statusClientClosedRequest, c.Writer.Status(), "应按 499 归类")
	require.Zero(t, rec.Body.Len(), "不应写入 502 错误响应体")

	_, hasFinalUpstreamErr := c.Get(service.OpsUpstreamStatusCodeKey)
	require.False(t, hasFinalUpstreamErr, "不应记录 failover 耗尽的上游错误终态")

	// 真实发生过的 520 应保留 failover 事件（service 层在返回 failover 错误前记录）
	rawEvents, ok := c.Get(service.OpsUpstreamErrorsKey)
	require.True(t, ok)
	events, ok := rawEvents.([]*service.OpsUpstreamErrorEvent)
	require.True(t, ok)
	require.Len(t, events, 1)
	require.Equal(t, "failover", events[0].Kind)
	require.Equal(t, 520, events[0].UpstreamStatusCode)
}

// TestOpenAIGatewayHandlerResponses_FailoverContinuesForConnectedClient 回归
// 守卫：客户端在线时 failover 行为不变——切换到账号 2，两个账号都 520 后按
// 耗尽返回 502。
func TestOpenAIGatewayHandlerResponses_FailoverContinuesForConnectedClient(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstream := &openAIResponsesFailoverCancelUpstream{}
	handler := newOpenAIResponsesFailoverTestHandler(t, upstream)
	c, rec := newOpenAIResponsesFailoverTestContext(t, nil)

	handler.Responses(c)

	require.Equal(t, []int64{1, 2}, upstream.calls(), "在线客户端应正常切换账号")
	require.Equal(t, http.StatusBadGateway, rec.Code)
	require.Equal(t, "upstream_error", gjson.GetBytes(rec.Body.Bytes(), "error.type").String())
}

func TestOpenAIResponsesRoute429SkipsSameAccountWait(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := &imageDialUpstream{}
	upstream.attempt = func(_ *http.Request, id int64) (*http.Response, error) {
		if id == 1 {
			return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"60"}}, Body: io.NopCloser(bytes.NewBufferString(`{"error":{"code":"route_rate_limit_exceeded","message":"Rate limit exceeded"}}`))}, nil
		}
		return &http.Response{StatusCode: 520, Header: http.Header{}, Body: io.NopCloser(bytes.NewBufferString("unknown error"))}, nil
	}
	h := newOpenAIResponsesFailoverTestHandler(t, upstream)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for range 2 {
		c, _ := newOpenAIResponsesFailoverTestContext(t, ctx)
		h.Responses(c)
	}
	require.NoError(t, ctx.Err())
	require.Equal(t, []int64{1, 2, 2, 1}, upstream.calls, "next request starts on healthy B and only falls back to A after B fails")
}

func TestOpenAI429RouteFallbackAfterPoolExhaustion(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := &imageDialUpstream{}
	upstream.attempt = func(_ *http.Request, _ int64) (*http.Response, error) {
		return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"60"}}, Body: io.NopCloser(bytes.NewBufferString(`{"error":{"code":"route_rate_limit_exceeded","message":"Rate limit exceeded"}}`))}, nil
	}
	h := newOpenAIResponsesFailoverTestHandler(t, upstream)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for range 2 {
		c, _ := newOpenAIResponsesFailoverTestContext(t, ctx)
		h.Responses(c)
	}
	require.NoError(t, ctx.Err())
	require.Equal(t, []int64{1, 2, 1, 2}, upstream.calls, "each request tries both accounts in priority order, once each")
}

func newCodexLongSessionResponsesContext(t *testing.T, body string, compact bool) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	c, rec := newAstraProFailoverContext(t, body)
	ctx := service.WithCodexLongSession(c.Request.Context(), service.CodexLongSessionPolicy{Mode: "smart"})
	c.Request = c.Request.WithContext(service.WithCodexHTTPState(ctx, compact, true))
	return c, rec
}

func TestCodexLongSessionResponsesUploadRejection(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name          string
		status        int
		code          string
		rule, started bool
	}{
		{"size", 413, "request_too_large", false, false},
		{"encoding", 415, "unsupported_media_type", false, false},
		{"size_with_rule", 413, "", true, false},
		{"encoding_with_rule", 415, "", true, false},
		{"size_after_heartbeat", 413, "request_too_large", false, true},
		{"encoding_after_heartbeat", 415, "unsupported_media_type", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := newAstraProCapturedUpstream(&http.Response{
				StatusCode: tc.status, Header: http.Header{"Content-Type": {"application/json"}},
				Body: io.NopCloser(strings.NewReader(`{"error":{"message":"proxy rejection must-not-leak"}}`)),
			}, astra200())
			h := newOpenAIResponsesFailoverTestHandler(t, upstream)
			if tc.rule {
				rule := newBodyLimitPassthroughRule(http.StatusUnprocessableEntity, "custom upload rejection")
				rule.ErrorCodes = []int{tc.status}
				rule.SkipMonitoring = true
				h.errorPassthroughService = newBodyLimitPassthroughHandler(t, rule).errorPassthroughService
			}
			body := astraProRequestBody
			if tc.started {
				body = strings.Replace(body, `"stream":false`, `"stream":true`, 1)
			}
			c, rec := newCodexLongSessionResponsesContext(t, body, false)
			if tc.started {
				_, err := c.Writer.WriteString(": keepalive\n\n")
				require.NoError(t, err)
				c.Writer.Flush()
			}
			h.Responses(c)

			_, accounts, _ := upstream.snapshot()
			require.Equal(t, []int64{1}, accounts, rec.Body.String())
			require.False(t, service.CodexHTTPCompleted(c.Request.Context()))
			require.NotContains(t, rec.Body.String(), "must-not-leak")
			require.NotContains(t, rec.Body.String(), service.OpenAIContextLengthExceededCode)
			switch {
			case tc.rule:
				require.Equal(t, http.StatusUnprocessableEntity, rec.Code, rec.Body.String())
				require.Equal(t, "custom upload rejection", gjson.GetBytes(rec.Body.Bytes(), "error.message").String())
				require.True(t, c.GetBool(service.OpsSkipPassthroughKey))
			case tc.started:
				require.Equal(t, http.StatusOK, rec.Code)
				require.Equal(t, 1, strings.Count(rec.Body.String(), "event: response.failed\n"), rec.Body.String())
				require.Contains(t, rec.Body.String(), `"code":"`+tc.code+`"`)
			default:
				require.Equal(t, tc.status, rec.Code, rec.Body.String())
				require.Equal(t, tc.code, gjson.GetBytes(rec.Body.Bytes(), "error.code").String())
			}
		})
	}
}

func TestCodexLongSessionResponsesNativeV2EmptyCompletionDoesNotReplay(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const body = `{"model":"gpt-6-astra","instructions":"compact-test","stream":true,"input":[{"role":"user","content":"hello"},{"type":"compaction_trigger"}]}`
	const sse = "event: response.created\n" +
		`data: {"type":"response.created","response":{"id":"resp_cmp","status":"in_progress","output":[]}}` + "\n\n" +
		"event: response.completed\n" +
		`data: {"type":"response.completed","response":{"id":"resp_cmp","status":"completed","output":[],"usage":{"input_tokens":120,"output_tokens":30,"total_tokens":150}}}` + "\n\n"
	upstream := newAstraProCapturedUpstream(&http.Response{
		StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader(sse)),
	}, astra200())
	h := newOpenAIResponsesFailoverTestHandler(t, upstream)
	c, rec := newCodexLongSessionResponsesContext(t, body, true)
	h.Responses(c)

	urls, accounts, bodies := upstream.snapshot()
	require.Equal(t, []int64{1}, accounts, rec.Body.String())
	require.Equal(t, []string{astraProCodexURL}, urls)
	require.True(t, service.HasCompactionTriggerInInput(bodies[0]))
	require.True(t, service.IsOpenAINativeCompactionV2(c))
	require.True(t, service.CodexUnsafeReplay(c.Request.Context()))
	require.False(t, service.CodexHTTPCompleted(c.Request.Context()))
	require.NotContains(t, rec.Body.String(), "response.completed")
	require.Contains(t, rec.Body.String(), "delivery_unknown")
}

func TestCodexLongSessionResponsesPreSendDNSStillSwitches(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := &imageDialUpstream{attempt: func(req *http.Request, id int64) (*http.Response, error) {
		if id == 1 {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Name: "test.invalid", Err: "no such host", IsNotFound: true}}
		}
		return astra200(), nil
	}}
	h := newOpenAIResponsesFailoverTestHandler(t, upstream)
	h.cfg.Gateway.DisableOpenAITransportErrorCooldown = true // No account persistence in this fixture.
	c, rec := newCodexLongSessionResponsesContext(t, astraProRequestBody, false)
	h.Responses(c)

	require.Equal(t, []int64{1, 2}, upstream.calls, rec.Body.String())
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "completed", gjson.GetBytes(rec.Body.Bytes(), "status").String())
	require.True(t, service.CodexHTTPCompleted(c.Request.Context()))
}

func TestCodexLongSessionResponsesDNSAfterWriteDoesNotReplay(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := &imageDialUpstream{attempt: func(req *http.Request, id int64) (*http.Response, error) {
		if id != 1 {
			return astra200(), nil
		}
		// A redirect or a retry internal to the HTTP client can fail DNS after
		// an earlier POST was sent. The final dial error alone is insufficient.
		trace := httptrace.ContextClientTrace(req.Context())
		require.NotNil(t, trace)
		require.NotNil(t, trace.WroteRequest)
		trace.WroteRequest(httptrace.WroteRequestInfo{})
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Name: "redirect.invalid", Err: "no such host", IsNotFound: true}}
	}}
	h := newOpenAIResponsesFailoverTestHandler(t, upstream)
	h.cfg.Gateway.DisableOpenAITransportErrorCooldown = true
	c, rec := newCodexLongSessionResponsesContext(t, astraProRequestBody, false)
	h.Responses(c)

	require.Equal(t, []int64{1}, upstream.calls, rec.Body.String())
	require.True(t, service.CodexUnsafeReplay(c.Request.Context()))
	require.True(t, service.CodexHTTPSubmitted(c.Request.Context()))
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	require.Equal(t, "delivery_unknown", gjson.GetBytes(rec.Body.Bytes(), "error.code").String())
	require.NotContains(t, rec.Body.String(), "redirect.invalid")
}

func TestCodexLongSessionFirstTokenDialAfterWrite(t *testing.T) {
	for _, guarded := range []bool{false, true} {
		t.Run(fmt.Sprintf("guarded_%t", guarded), func(t *testing.T) {
			upstream := &imageDialUpstream{attempt: func(req *http.Request, id int64) (*http.Response, error) {
				if id != 1 {
					return astra200(), nil
				}
				trace := httptrace.ContextClientTrace(req.Context())
				require.NotNil(t, trace)
				require.NotNil(t, trace.WroteRequest)
				trace.WroteRequest(httptrace.WroteRequestInfo{})
				return nil, &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Name: "redirect.invalid", Err: "no such host", IsNotFound: true}}
			}}
			h := newOpenAIResponsesFailoverTestHandler(t, upstream)
			h.cfg.Gateway.DisableOpenAITransportErrorCooldown = true
			c, rec, _ := newOpenAIPassthroughKeepaliveContext(t)
			if guarded {
				ctx := service.WithCodexLongSession(c.Request.Context(), service.CodexLongSessionPolicy{Mode: "smart"})
				c.Request = c.Request.WithContext(service.WithCodexHTTPState(ctx, false, true))
			}
			h.Responses(c)
			require.Equal(t, []int64{1}, upstream.calls, rec.Body.String())
			require.NotContains(t, rec.Body.String(), "redirect.invalid")
			if guarded {
				require.True(t, service.CodexUnsafeReplay(c.Request.Context()))
				require.Contains(t, rec.Body.String(), "delivery_unknown")
			}
		})
	}
}

// Exercise the real handler, scheduler and HTTP cancellation against a local
// upstream. A preamble and heartbeats do not constitute generated content.
func TestOpenAIResponsesFirstTokenTimeoutIntegration(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		retry, waitHeaders, guarded bool
	}{
		{"default_no_replay", false, false, false},
		{"cancel_header_wait", false, true, false},
		{"no_replay_when_execution_unknown", true, false, false},
		{"guarded_long_session_after_heartbeat", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			canceled := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !tc.waitHeaders {
					w.Header().Set("Content-Type", "text/event-stream")
					w.Header().Set("X-Request-Id", "timeout-attempt-A")
					_, _ = io.WriteString(w, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_private\"}}\n\n")
					w.(http.Flusher).Flush()
				}
				select {
				case <-r.Context().Done():
					close(canceled)
				case <-time.After(6 * time.Second):
				}
			}))
			defer server.Close()
			target := server.URL
			if os.Getenv("SUB2API_TEST_FIRST_TOKEN_NGINX") == "1" {
				target = firstTokenProxyChain(t, target)
			}
			upstream := &imageDialUpstream{}
			var first context.Context
			upstream.attempt = func(req *http.Request, id int64) (*http.Response, error) {
				if id == 1 {
					first = req.Context()
					local, err := http.NewRequestWithContext(first, http.MethodPost, target, nil)
					require.NoError(t, err)
					return server.Client().Do(local)
				}
				require.ErrorIs(t, first.Err(), context.Canceled, "cancel before dispatching a second account")
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}, "X-Request-Id": {"success-B"}}, Body: io.NopCloser(bytes.NewBufferString(openAIPassthroughKeepaliveSuccessSSE))}, nil
			}
			policy := `{"first_token":{"timeout_seconds":0,"group_timeout_seconds":{"3135":2},"retry_enabled":false}}`
			if tc.retry {
				policy = `{"first_token":{"timeout_seconds":0,"group_timeout_seconds":{"3135":2},"retry_enabled":true}}`
			}
			settings := service.NewSettingService(&staticHandlerSettingRepo{values: map[string]string{service.SettingKeyStreamTimeoutSettings: policy}}, &config.Config{})
			h := newResponsesHandlerWithTimeoutSettings(t, upstream, settings)
			h.cfg.Gateway.StreamKeepaliveInterval = 1
			h.cfg.Gateway.StreamDataIntervalTimeout = 1
			c, rec, _ := newOpenAIPassthroughKeepaliveContext(t)
			if tc.guarded {
				ctx := service.WithCodexLongSession(c.Request.Context(), service.CodexLongSessionPolicy{Mode: "smart"})
				c.Request = c.Request.WithContext(service.WithCodexHTTPState(ctx, false, true))
			}
			h.Responses(c)
			if tc.guarded {
				require.True(t, service.CodexHTTPSubmitted(c.Request.Context()))
				require.True(t, service.CodexUnsafeReplay(c.Request.Context()))
				require.False(t, service.CodexHTTPCompleted(c.Request.Context()))
				require.Equal(t, 1, strings.Count(rec.Body.String(), "event: response.failed\n"))
				require.Contains(t, rec.Body.String(), "delivery_unknown")
			}
			select {
			case <-canceled:
			case <-time.After(2 * time.Second):
				t.Fatal("upstream HTTP handler did not observe cancellation")
			}
			events := c.MustGet(service.OpsUpstreamErrorsKey).([]*service.OpsUpstreamErrorEvent)
			require.NotEmpty(t, events)
			require.Equal(t, "first_output_timeout", events[0].Kind)
			require.Regexp(t, "timeout_ms=(1[0-9]{3}|2000) ", events[0].Detail)
			require.Contains(t, events[0].Detail, "cancel_requested=true")
			if !tc.waitHeaders {
				require.Equal(t, "timeout-attempt-A", events[0].UpstreamRequestID)
			}
			body := rec.Body.String()
			require.True(t, bytes.HasPrefix(rec.Body.Bytes(), []byte(":")), body)
			require.NotContains(t, body, "resp_private")
			require.Equal(t, []int64{1}, upstream.calls, "a closed local connection does not prove non-execution")
			require.Contains(t, body, "response.failed")
			require.NotContains(t, body, "response.completed")
		})
	}
}

// Exercise two independent reverse-proxy hops using only unique loopback
// ports and a disposable prefix. No system nginx configuration is read.
func firstTokenProxyChain(t *testing.T, upstream string) string {
	t.Helper()
	root := t.TempDir()
	nginx, err := exec.LookPath("nginx")
	require.NoError(t, err)
	sockA, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer sockA.Close()
	sockB, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer sockB.Close()
	outer, inner := sockA.Addr().String(), sockB.Addr().String()
	settings := fmt.Sprintf(`
 daemon off;
 master_process off;
 error_log stderr;
 pid nginx.pid;
 events {}
 http {
 access_log off;
 proxy_http_version 1.1;
 proxy_ignore_client_abort off;
 proxy_buffering off;
 proxy_next_upstream off;
 proxy_read_timeout 5s;
 server { listen %s; location / { proxy_pass http://%s; } }
 server { listen %s; location / { proxy_pass %s; } }
 }
 `, outer, inner, inner, upstream)
	path := filepath.Join(root, "test.conf")
	require.NoError(t, os.WriteFile(path, []byte(settings), 0600))
	require.NoError(t, sockA.Close())
	require.NoError(t, sockB.Close())
	server := exec.CommandContext(t.Context(), nginx, "-p", root+"/", "-c", path)
	server.Stderr = os.Stderr
	require.NoError(t, server.Start())
	t.Cleanup(func() { _ = server.Process.Kill(); _ = server.Wait() })
	require.Eventually(t, func() bool {
		conn, err := net.DialTimeout("tcp", outer, 100*time.Millisecond)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}, 3*time.Second, 20*time.Millisecond)
	return "http://" + outer + "/v1/responses"
}

func TestOpenAIResponsesFirstTokenUnknownExecutionStopsReplay(t *testing.T) {
	for _, tc := range []struct {
		name string
		code int
		body string
	}{
		{"relay_timeout", 504, `{"error":{"message":"deadline exceeded"}}`},
		{"unknown_server_failure", 502, `{"error":{"message":"upstream failed"}}`},
		{"missing_terminal", 200, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_accepted\"}}\n\n"},
		{"metered_rejection", 200, "data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"code\":\"server_error\",\"message\":\"Overloaded\"},\"usage\":{\"input_tokens\":2,\"output_tokens\":0}}}\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := &imageDialUpstream{}
			upstream.attempt = func(req *http.Request, id int64) (*http.Response, error) {
				header := http.Header{}
				if tc.code == 200 {
					header.Set("Content-Type", "text/event-stream")
				}
				return &http.Response{StatusCode: tc.code, Header: header, Body: io.NopCloser(bytes.NewBufferString(tc.body))}, nil
			}
			settings := service.NewSettingService(&staticHandlerSettingRepo{values: map[string]string{service.SettingKeyStreamTimeoutSettings: `{"first_token":{"timeout_seconds":3,"budget_seconds":8,"retry_enabled":true}}`}}, &config.Config{})
			h := newResponsesHandlerWithTimeoutSettings(t, upstream, settings)
			c, _, _ := newOpenAIPassthroughKeepaliveContext(t)
			h.Responses(c)
			require.Equal(t, []int64{1}, upstream.calls)
		})
	}
}

func TestOpenAIResponsesFirstTokenRelayNeverAcceptsUserContent(t *testing.T) {
	for _, body := range []string{"", "{}"} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/sub2api/first-token", bytes.NewBufferString(body))
		h := &OpenAIGatewayHandler{}
		if body != "" {
			c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{ID: 1})
		}
		h.FirstTokenRelayControl(c)
		require.Equal(t, http.StatusNotFound, c.Writer.Status())
	}
}

// The handler, SSE deadline, scheduler, sticky cache and Lua lease all run
// together. Each logical turn has its own context and only one HTTP send.
func TestOpenAIResponsesFirstTokenHandoff(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache := repository.NewGatewayCache(client)
	policy := `{"first_token":{"timeout_seconds":2,"retry_enabled":true}}`
	settings := service.NewSettingService(&staticHandlerSettingRepo{values: map[string]string{service.SettingKeyStreamTimeoutSettings: policy}}, &config.Config{})
	timeout := false
	upstream := &imageDialUpstream{}
	upstream.attempt = func(req *http.Request, id int64) (*http.Response, error) {
		if timeout {
			select {
			case <-req.Context().Done():
				return nil, req.Context().Err()
			case <-time.After(5 * time.Second):
				return nil, fmt.Errorf("header deadline did not cancel transport")
			}
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(openAIPassthroughKeepaliveSuccessSSE))}, nil
	}
	h := newFirstTokenSessionHandler(t, upstream, settings, cache)
	session := uuid.NewString()
	turn := func(slow bool, expected int64) {
		t.Helper()
		timeout = slow
		c, rec, _ := newOpenAIPassthroughKeepaliveContext(t)
		v, _ := c.Get(string(middleware2.ContextKeyAPIKey))
		v.(*service.APIKey).UserID = 100
		c.Request.Header.Set("session_id", session)
		size := len(upstream.calls)
		h.Responses(c)
		t.Logf("turn=%d sent=%v timeout=%v", size+1, upstream.calls[size:], slow)
		require.Equal(t, []int64{expected}, upstream.calls[size:], rec.Body.String())
		if slow {
			require.NotContains(t, rec.Body.String(), "response.completed")
		} else {
			require.Contains(t, rec.Body.String(), "response.completed")
		}
	}
	turn(false, 1)
	turn(true, 1)
	turn(false, 1) // success resets the first isolated timeout
	turn(true, 1)
	turn(true, 1)
	turn(false, 2)
	turn(false, 2)
	turn(true, 2)
	turn(true, 2)
	turn(false, 2) // session-wide cooldown
}

func TestOpenAIResponsesFirstTokenHandoffAfterLargeTurns(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache := repository.NewGatewayCache(client)
	settings := service.NewSettingService(&staticHandlerSettingRepo{values: map[string]string{service.SettingKeyStreamTimeoutSettings: `{"first_token":{"timeout_seconds":60,"retry_enabled":true}}`}}, &config.Config{})
	h := newFirstTokenSessionHandler(t, &imageDialUpstream{}, settings, cache)
	const model = "gpt-5.1"
	session := uuid.NewString()
	const group = int64(3135)
	require.NoError(t, cache.SetSessionAccountID(t.Context(), group, "openai:"+session, 1, time.Hour))
	turn := func(body []byte, requested, turnState string, sample int, want int64) {
		t.Helper()
		c, _, _ := newOpenAIPassthroughKeepaliveContext(t)
		v, _ := c.Get(string(middleware2.ContextKeyAPIKey))
		key := v.(*service.APIKey)
		key.UserID = 100
		c.Request.Header.Set("session_id", session)
		c.Request.Header.Set("x-codex-turn-state", turnState)
		stop, finish, err := h.gatewayService.PrepareFirstTokenTurn(c, key, model, requested, body)
		require.NoError(t, err)
		defer finish()
		stop()
		ctx := h.gatewayService.FirstTokenSession(c.Request.Context(), c, key, session, body)
		pick, _, err := h.gatewayService.SelectAccountWithScheduler(ctx, key.GroupID, "", session, model, nil, service.OpenAIUpstreamTransportAny, false)
		require.NoError(t, err)
		require.NotNil(t, pick)
		if pick.ReleaseFunc != nil {
			defer pick.ReleaseFunc()
		}
		require.Equal(t, want, pick.Account.ID)
		if sample > 0 {
			require.Equal(t, sample, service.RecordFirstTokenAffinity(ctx, want, true))
		}
		// No completed reply here. Selection must not commit a new owner.
		got, err := cache.GetSessionAccountID(ctx, group, "openai:"+session)
		require.NoError(t, err)
		require.Equal(t, int64(1), got)
	}
	// Long multimodal turns still count. Only the NEXT payload must be portable.
	image := bytes.NewBuffer(make([]byte, 0, 27_000_000))
	image.WriteString(`{"input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,`)
	image.Write(bytes.Repeat([]byte("A"), 26_990_000))
	image.WriteString(`"}]}],"stream":true}`)
	turn(image.Bytes(), model, "", 1, 1)
	turn(image.Bytes(), model, "", 2, 1)
	turn(image.Bytes(), model, "", 0, 1)
	turn([]byte(`{"input":"continue","previous_response_id":"resp_prev"}`), model, "", 0, 1)
	plain := []byte(`{"input":"continue","stream":true}`)
	turn(plain, "codex-auto-review", "", 0, 1)
	turn(plain, model, "state", 0, 1)
	turn(plain, model, "", 0, 2)
	turn(plain, model, "", 0, 2) // incomplete handoff released the lease
}
