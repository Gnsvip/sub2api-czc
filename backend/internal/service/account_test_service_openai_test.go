//go:build unit

package service

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// --- shared test helpers ---

type queuedHTTPUpstream struct {
	firstError error
	responses  []*http.Response
	requests   []*http.Request
	tlsFlags   []bool
}

func (u *queuedHTTPUpstream) Do(_ *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	return nil, fmt.Errorf("unexpected Do call")
}

func (u *queuedHTTPUpstream) DoWithTLS(req *http.Request, _ string, _ int64, _ int, profile *tlsfingerprint.Profile) (*http.Response, error) {
	u.requests = append(u.requests, req)
	u.tlsFlags = append(u.tlsFlags, profile != nil)
	if len(u.requests) == 1 && u.firstError != nil {
		return nil, u.firstError
	}
	if len(u.responses) == 0 {
		return nil, fmt.Errorf("no mocked response")
	}
	resp := u.responses[0]
	u.responses = u.responses[1:]
	return resp, nil
}

func newJSONResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

// --- test functions ---

func newTestContext() (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/accounts/1/test", nil)
	return c, rec
}

type openAIAccountTestRepo struct {
	mockAccountRepoForTest
	updatedExtra       map[string]any
	bulkUpdatedIDs     []int64
	bulkUpdatedPayload AccountBulkUpdate
	rateLimitedID      int64
	rateLimitedAt      *time.Time
	clearedErrorID     int64
	setErrorID         int64
	setErrorMsg        string
}

func (r *openAIAccountTestRepo) UpdateExtra(_ context.Context, _ int64, updates map[string]any) error {
	r.updatedExtra = updates
	return nil
}

func (r *openAIAccountTestRepo) BulkUpdate(_ context.Context, ids []int64, updates AccountBulkUpdate) (int64, error) {
	r.bulkUpdatedIDs = append([]int64(nil), ids...)
	r.bulkUpdatedPayload = updates
	return int64(len(ids)), nil
}

func (r *openAIAccountTestRepo) SetRateLimited(_ context.Context, id int64, resetAt time.Time) error {
	r.rateLimitedID = id
	r.rateLimitedAt = &resetAt
	return nil
}

func (r *openAIAccountTestRepo) ClearError(_ context.Context, id int64) error {
	r.clearedErrorID = id
	return nil
}

func (r *openAIAccountTestRepo) SetError(_ context.Context, id int64, errorMsg string) error {
	r.setErrorID = id
	r.setErrorMsg = errorMsg
	return nil
}

func TestIdleProbeFailoverUsesEveryEligibleAccountOnce(t *testing.T) {
	const model = "claude-sonnet-4-6"
	const ok = "data: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"OK\"}}\n\ndata: {\"type\":\"message_stop\"}\n\n"
	target := ChannelMonitorV2ProbeTarget{GroupID: 53, Model: model}
	for _, tc := range []struct {
		name     string
		lastCode int
		lastBody string
		success  bool
	}{
		{"fourth succeeds", 200, ok, true},
		{"exhausted", 503, "No available accounts", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := &queuedHTTPUpstream{responses: []*http.Response{
				newJSONResponse(503, `{"error":{"message":"No available accounts for model","secret":"never-store"}}`),
				newJSONResponse(503, `{"message":"当前分组下模型无可用渠道"}`),
				newJSONResponse(503, `{"error":{"code":"no_available_channel"}}`),
				newJSONResponse(tc.lastCode, tc.lastBody),
			}}
			repo := &openAIAccountTestRepo{}
			repo.accountsByID = make(map[int64]*Account)
			for id := int64(1); id <= 5; id++ {
				repo.accountsByID[id] = &Account{ID: id, Platform: PlatformAnthropic, Type: AccountTypeAPIKey,
					Schedulable: true, Status: StatusActive, GroupIDs: []int64{53}, Concurrency: 1,
					Credentials: map[string]any{"api_key": "test-token", "base_url": "https://relay.example.com"}}
			}
			repo.accountsByID[2].GroupIDs = []int64{54} // stale selection, never sent
			svc := &AccountTestService{accountRepo: repo, httpUpstream: upstream, cfg: codexProbeConfig(nil)}
			released := 0
			outcome := svc.probeIdleGroup(context.Background(), target, PlatformAnthropic, model, nil,
				func(excluded map[int64]struct{}) (*AccountSelectionResult, error) {
					require.Equal(t, released, len(excluded))
					for id := int64(1); id <= 5; id++ {
						if _, seen := excluded[id]; !seen {
							return &AccountSelectionResult{Account: repo.accountsByID[id], Acquired: true, ReleaseFunc: func() { released++ }}, nil
						}
					}
					require.False(t, tc.success, "must stop on first success")
					return nil, ErrNoAvailableAccounts
				})
			require.False(t, outcome.Incomplete)
			require.Equal(t, tc.success, outcome.Success())
			require.Equal(t, 5, released)
			require.Len(t, upstream.requests, 4)
			require.Len(t, outcome.Attempts, 4)
			for i, id := range []int64{1, 3, 4, 5} {
				require.Equal(t, id, outcome.Attempts[i].AccountID)
				require.Equal(t, model, outcome.Attempts[i].Model)
				require.NotContains(t, string(decodeCodexProbeTestBody(t, upstream.requests[i])), "cache_control")
			}
			require.Equal(t, "no_account", outcome.Attempts[0].Reason)
			require.Equal(t, "no_channel", outcome.Attempts[1].Reason)
			require.Equal(t, 503, outcome.Attempts[2].StatusCode)
			require.Equal(t, tc.lastCode, outcome.Attempts[3].StatusCode)
			require.NotContains(t, fmt.Sprint(outcome), "never-store")
			require.Zero(t, repo.setErrorID)
			require.Zero(t, repo.rateLimitedID)
		})
	}
}

func TestIdleProbeConnectionFailover(t *testing.T) {
	dns := &url.Error{Op: "Post", URL: "https://private.invalid", Err: &net.OpError{Op: "dial", Net: "tcp",
		Err: &net.DNSError{Name: "private.invalid", Err: "no such host", IsNotFound: true}}}
	claude := "data: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"OK\"}}\n\ndata: {\"type\":\"message_stop\"}\n\n"
	for _, tc := range []struct {
		group                         int64
		platform, model, body, reason string
		err                           error
		cooling                       map[int64]struct{}
	}{
		{11, PlatformOpenAI, "gpt-5.4", paddedOpenAIDeltaSSE(t, "OK", 32), "dns_error", dns, nil},
		{12, PlatformAnthropic, "claude-sonnet-4-6", claude, "connection_refused", &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, nil},
		{13, PlatformAnthropic, "claude-sonnet-4-6", claude, "dial_timeout", &net.OpError{Op: "dial", Err: context.DeadlineExceeded}, map[int64]struct{}{2: {}}},
		{14, PlatformOpenAI, "gpt-image-2", `{"data":[{"b64_json":"YWJj"}]}`, "tls_handshake", fmt.Errorf("TLS handshake failed: %w", io.EOF), nil},
		{15, PlatformOpenAI, "gpt-image-2", `{"data":[{"b64_json":"YWJj"}]}`, "dns_error", dns, nil},
	} {
		t.Run(tc.model+"/"+tc.reason, func(t *testing.T) {
			target := ChannelMonitorV2ProbeTarget{GroupID: tc.group, Model: tc.model, AllowMedia: monitorMediaModel(tc.model)}
			upstream := &queuedHTTPUpstream{firstError: tc.err, responses: []*http.Response{newJSONResponse(200, tc.body)}}
			repo := &openAIAccountTestRepo{}
			repo.accountsByID = make(map[int64]*Account)
			for id := int64(1); id <= 2; id++ {
				repo.accountsByID[id] = &Account{ID: id, Platform: tc.platform, Type: AccountTypeAPIKey, GroupIDs: []int64{tc.group},
					Schedulable: true, Status: StatusActive, Concurrency: 1, Credentials: map[string]any{"api_key": "test-token", "base_url": "https://relay.example.com"}}
			}
			if tc.platform == PlatformOpenAI && !target.AllowMedia {
				repo.accountsByID[2].Type = AccountTypeOAuth
				repo.accountsByID[2].Credentials = map[string]any{"access_token": "test-token"}
			}
			svc := &AccountTestService{accountRepo: repo, httpUpstream: upstream, cfg: codexProbeConfig(nil)}
			released, exhausted := 0, 0
			out := svc.probeIdleGroup(context.Background(), target, tc.platform, tc.model, tc.cooling,
				func(excluded map[int64]struct{}) (*AccountSelectionResult, error) {
					for id := int64(1); id <= 2; id++ {
						if _, skip := excluded[id]; !skip {
							require.Equal(t, int64(released+1), id)
							return &AccountSelectionResult{Acquired: true, Account: repo.accountsByID[id], ReleaseFunc: func() { released++ }}, nil
						}
					}
					exhausted++
					return nil, ErrNoAvailableAccounts
				})
			require.True(t, out.Success(), "%+v", out)
			require.Len(t, out.Attempts, 2)
			require.Equal(t, tc.reason, out.Attempts[0].Reason)
			require.Zero(t, out.Attempts[0].StatusCode)
			require.Equal(t, int64(2), out.Attempts[1].AccountID)
			require.Equal(t, 200, out.Attempts[1].StatusCode)
			require.NotContains(t, fmt.Sprint(out), "private.invalid")
			require.Equal(t, len(tc.cooling), exhausted)
			require.Equal(t, 2, released)
			require.Len(t, upstream.requests, 2)
			require.True(t, repo.accountsByID[1].IsSchedulable())
			require.Zero(t, repo.setErrorID)
			require.Zero(t, repo.rateLimitedID)
		})
	}
}

func TestIdleProbeTransportEvidence(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		expected bool
	}{
		{"tls", io.EOF, true},
		{"dns preflight", fmt.Errorf("dns resolution failed: %w", &net.DNSError{Err: "no such host"}), true},
		{"already written", &net.DNSError{Err: "redirect lookup"}, false},
		{"video polling", &net.DNSError{Err: "no such host"}, false},
		{"response and error", &net.DNSError{Err: "no such host"}, false},
		{"canceled", context.Canceled, false},
		{"read timeout", &net.OpError{Op: "read", Err: context.DeadlineExceeded}, false},
		{"unknown timeout", context.DeadlineExceeded, false},
		{"message only", fmt.Errorf("dial tcp: lookup example.invalid: no such host"), false},
		{"stream", io.ErrUnexpectedEOF, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := &idleProbeNetwork{}
			req := httptest.NewRequest(http.MethodPost, "https://example.invalid", nil)
			req = req.WithContext(context.WithValue(req.Context(), idleProbeNetworkKey{}, n))
			if tc.name == "video polling" {
				_, _ = idleProbeHTTP(req, func(*http.Request) (*http.Response, error) { return &http.Response{StatusCode: 202}, nil })
			}
			_, err := idleProbeHTTP(req, func(r *http.Request) (*http.Response, error) {
				trace := httptrace.ContextClientTrace(r.Context())
				switch tc.name {
				case "already written":
					trace.WroteHeaders()
				case "tls":
					trace.TLSHandshakeDone(tls.ConnectionState{}, tc.err)
				case "response and error":
					return &http.Response{StatusCode: 503}, tc.err
				}
				return nil, tc.err
			})
			require.Error(t, err)
			require.Equal(t, tc.expected, n.failure(0, "no available channels").canFailOver())
		})
	}
}

func TestIdleProbeNeverRetriesAmbiguousOrRejectedCalls(t *testing.T) {
	for _, code := range []int{0, 200, 400, 401, 402, 403, 404, 429, 500, 502, 504} {
		require.False(t, idleProbeFailure(code, "no available channels").canFailOver())
	}
	for _, message := range []string{"service unavailable", "insufficient balance", "policy denied", "request timeout", "no available channels: content policy", "no available accounts: insufficient balance"} {
		require.False(t, idleProbeFailure(503, message).canFailOver())
	}
}

func TestIdleTextProbeRequiresCompleteResponseAndDoesNotPersist(t *testing.T) {
	for _, tc := range []struct {
		name, platform, model, body string
		success                     bool
	}{
		{"openai", PlatformOpenAI, "gpt-5.4", paddedOpenAIDeltaSSE(t, "OK", 32), true},
		{"wrong answer", PlatformOpenAI, "gpt-5.4", paddedOpenAIDeltaSSE(t, "wrong", 32), false},
		{"incomplete", PlatformOpenAI, "gpt-5.4", "data: {\"type\":\"response.output_text.delta\",\"delta\":\"OK\"}\n\n", false},
		{"claude", PlatformAnthropic, "claude-sonnet-4", "data: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"OK\"}}\n\ndata: {\"type\":\"message_stop\"}\n\n", true},
		{"truncated claude", PlatformAnthropic, "claude-sonnet-4", "data: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"OK\"}}\n\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := newJSONResponse(http.StatusOK, tc.body)
			resp.Header.Set("Content-Type", "text/event-stream")
			resp.Header.Set("x-codex-primary-used-percent", "88")
			upstream := &queuedHTTPUpstream{responses: []*http.Response{resp}}
			repo := &openAIAccountTestRepo{}
			// queuedHTTPUpstream records DoWithTLS, the default diagnostic transport.
			svc := &AccountTestService{accountRepo: repo, httpUpstream: upstream, cfg: codexProbeConfig(nil)}
			account := &Account{ID: 89, Platform: tc.platform, Type: AccountTypeOAuth, Concurrency: 1, Credentials: map[string]any{"access_token": "test-token"}}
			attempt := svc.runIdleTextProbe(context.Background(), account, 7, tc.model)
			require.Len(t, upstream.requests, 1)
			require.Equal(t, tc.success, attempt.Reason == "")
			require.Equal(t, http.StatusOK, attempt.StatusCode)
			require.False(t, attempt.canFailOver())
			payload := decodeCodexProbeTestBody(t, upstream.requests[0])
			require.Contains(t, string(payload), "Reply with OK only.")
			if tc.platform == PlatformAnthropic {
				require.NotContains(t, string(payload), "cache_control")
				require.NotContains(t, string(payload), "prompt_cache_key")
				require.Equal(t, int64(32), gjson.GetBytes(payload, "max_tokens").Int())
			} else {
				require.False(t, gjson.GetBytes(payload, "store").Bool())
				// The Codex transport creates an isolated session on every probe.
				session := upstream.requests[0].Header.Get("session-id")
				require.NotEmpty(t, session)
				require.Equal(t, session, gjson.GetBytes(payload, "prompt_cache_key").String())
			}
			require.Empty(t, repo.updatedExtra)
			require.Zero(t, repo.setErrorID)
			require.Zero(t, repo.rateLimitedID)
		})
	}
}

const successfulResponsesProbeSSE = `data: {"type":"response.completed","response":{"output_text":"hello"}}` + "\n\n"

func TestAccountTestService_OpenAISuccessPersistsSnapshotFromHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, recorder := newTestContext()

	resp := newJSONResponse(http.StatusOK, "")
	resp.Body = io.NopCloser(strings.NewReader(successfulResponsesProbeSSE))
	resp.Header.Set("x-codex-primary-used-percent", "88")
	resp.Header.Set("x-codex-primary-reset-after-seconds", "604800")
	resp.Header.Set("x-codex-primary-window-minutes", "10080")
	resp.Header.Set("x-codex-secondary-used-percent", "42")
	resp.Header.Set("x-codex-secondary-reset-after-seconds", "18000")
	resp.Header.Set("x-codex-secondary-window-minutes", "300")

	repo := &openAIAccountTestRepo{}
	upstream := &queuedHTTPUpstream{responses: []*http.Response{resp}}
	svc := &AccountTestService{accountRepo: repo, httpUpstream: upstream}
	account := &Account{
		ID:          89,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeOAuth,
		Concurrency: 1,
		Credentials: map[string]any{"access_token": "test-token"},
	}

	err := svc.testOpenAIAccountConnection(ctx, account, "gpt-5.4", "", "")
	require.NoError(t, err)
	require.Len(t, upstream.requests, 1)
	require.Equal(t, HTTPUpstreamProfileOpenAI, HTTPUpstreamProfileFromContext(upstream.requests[0].Context()))
	require.NotEmpty(t, repo.updatedExtra)
	require.Equal(t, 42.0, repo.updatedExtra["codex_5h_used_percent"])
	require.Equal(t, 88.0, repo.updatedExtra["codex_7d_used_percent"])
	require.Contains(t, recorder.Body.String(), "test_complete")
}

func TestAccountTestService_OpenAIOAuthTestNormalizesGPT56Alias(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := newTestContext()

	resp := newJSONResponse(http.StatusOK, "")
	resp.Body = io.NopCloser(strings.NewReader(successfulResponsesProbeSSE))

	upstream := &queuedHTTPUpstream{responses: []*http.Response{resp}}
	svc := &AccountTestService{httpUpstream: upstream}
	account := &Account{
		ID:          90,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeOAuth,
		Concurrency: 1,
		Credentials: map[string]any{"access_token": "test-token"},
	}

	err := svc.testOpenAIAccountConnection(ctx, account, "gpt-5.6", "", "")
	require.NoError(t, err)
	require.Len(t, upstream.requests, 1)

	body := decodeCodexProbeTestBody(t, upstream.requests[0])
	require.Equal(t, "gpt-5.6-sol", gjson.GetBytes(body, "model").String())
}

func TestAccountTestService_RetiredSparkShadowCannotSendParentCredentials(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, recorder := newTestContext()

	resp := newJSONResponse(http.StatusOK, "")
	resp.Body = io.NopCloser(strings.NewReader(successfulResponsesProbeSSE))

	parentID := int64(100)
	parent := &Account{
		ID:       parentID,
		Platform: PlatformOpenAI,
		Type:     AccountTypeOAuth,
		Status:   StatusActive,
		Credentials: map[string]any{
			"access_token":       "parent-token",
			"chatgpt_account_id": "org-parent",
		},
	}
	shadow := &Account{
		ID:              200,
		Platform:        PlatformOpenAI,
		Type:            AccountTypeOAuth,
		Status:          StatusActive,
		ParentAccountID: &parentID,
		Concurrency:     2,
		Credentials: map[string]any{
			"model_mapping": map[string]any{
				"gpt-5.3-codex-spark": "gpt-5.3-codex-spark",
			},
		},
	}

	repo := &openAIAccountTestRepo{
		mockAccountRepoForTest: mockAccountRepoForTest{
			accountsByID: map[int64]*Account{
				parentID: parent,
				200:      shadow,
			},
		},
	}
	upstream := &queuedHTTPUpstream{responses: []*http.Response{resp}}
	svc := &AccountTestService{accountRepo: repo, httpUpstream: upstream}

	err := svc.TestAccountConnection(ctx, shadow.ID, "gpt-5.3-codex-spark", "", "")
	require.Error(t, err)
	require.Empty(t, upstream.requests)
	require.NotContains(t, recorder.Body.String(), "parent-token")
}

func TestScheduledPelicanAPIKeyUsesManualOpenAITransport(t *testing.T) {
	const svg = "<svg><circle/></svg>"
	for _, tc := range []struct {
		name       string
		responses  bool
		configured string
		want       string
	}{
		{"saved responses model", true, " chosen ", "upstream-text"},
		{"saved chat model", false, "chosen", "upstream-text"},
		{"empty uses mapped text", false, "", "first-text"},
		{"never substitute unsupported choice", true, "missing", ""},
		{"never send image alias", false, "a-image", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := &Account{ID: 12, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1,
				Credentials: map[string]any{"api_key": "relay-test-value", "base_url": "https://relay.example.com/v1",
					"model_mapping": map[string]any{"chosen": "upstream-text", "b-text": "first-text", "a-image": "gpt-image-2"}},
				Extra: map[string]any{openai_compat.ExtraKeyResponsesSupported: tc.responses},
			}
			repo := &mockAccountRepoForTest{accountsByID: map[int64]*Account{12: account}}
			path := "/v1/chat/completions"
			stream := `data: {"choices":[{"delta":{"content":"<svg><circle/></svg>"},"finish_reason":"stop"}]}` + "\n\ndata: [DONE]\n\n"
			if tc.responses {
				path = "/v1/responses"
				stream = `data: {"type":"response.output_text.delta","delta":"<svg><circle/></svg>"}` + "\n\n" +
					`data: {"type":"response.completed","response":{"status":"completed"}}` + "\n\n"
			}
			upstream := &queuedHTTPUpstream{responses: []*http.Response{newJSONResponse(http.StatusOK, stream)}}
			runner := NewAccountTestService(repo, nil, nil, upstream, &config.Config{}, nil)
			svc := NewIntelligentTestService(nil, runner)
			record := &IntelligentTestRecord{TestType: "pelican", AccountID: 12, Status: "running", Input: intelligentAnimalHTMLPrompt("鹈鹕"),
				ConfigSnapshot: &IntelligentTestConfig{Source: IntelligentTestSourcePelicanSchedule, Model: tc.configured,
					AccountScope: "apikey", Evaluator: "svg_structure", GroupID: 42}}
			svc.run(context.Background(), record)
			if tc.want == "" {
				require.Empty(t, upstream.requests)
				require.Equal(t, "request_error", record.Status)
				return
			}
			require.Equal(t, "completed", record.Status, record.ErrorMessage)
			require.Equal(t, svg, record.Result)
			require.Equal(t, tc.want, record.Model)
			require.Len(t, upstream.requests, 1)
			req := upstream.requests[0]
			require.Equal(t, "https://relay.example.com"+path, req.URL.String())
			require.Equal(t, "Bearer relay-test-value", req.Header.Get("Authorization"))
			require.Empty(t, req.Header.Get("Cookie"))
			require.Empty(t, req.Header.Get("ChatGPT-Account-ID"))
			body, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.Equal(t, tc.want, gjson.GetBytes(body, "model").String())
			require.Contains(t, string(body), "鹈鹕骑自行车")
			require.NotContains(t, record.RawResponse, "relay-test-value")
		})
	}
}

func TestAccountTestService_OpenAITextProbeRequiresVisibleOutput(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const completed = `data: {"type":"response.completed","response":{"output":[{"type":"message","content":[{"type":"output_text","text":"pong"}]}]}}`
	const delta = `data: {"type":"response.output_text.delta","delta":"pong"}` + "\n\n"
	const finalText = `data: {"type":"response.output_text.done","text":"pong"}` + "\n\n"
	const empty = `data: {"type":"response.completed","response":{"output":[]}}` + "\n\n"
	for _, tc := range []struct {
		name      string
		responses bool
		body      string
		success   bool
	}{
		{"empty completion", true, empty, false},
		{"empty done", true, `data: {"type":"response.done"}` + "\n\n", false},
		{"only whitespace", true, `data: {"type":"response.output_text.delta","delta":" "}` + "\n\n" + empty, false},
		{"terminal output", true, completed + "\n\n", true},
		{"terminal without newline", true, completed, true},
		{"output text done", true, finalText + empty, true},
		{"output item done", true, `data: {"type":"response.output_item.done","item":{"type":"message","content":[{"type":"output_text","text":"pong"}]}}` + "\n\n" + empty, true},
		{"failed done after content", true, delta + `data: {"type":"response.done","response":{"status":"failed"}}` + "\n\n", false},
		{"stream and terminal", true, delta + finalText + completed + "\n\n", true},
		{"failure after content", true, delta + `data: {"type":"response.failed","response":{"error":{"message":"failed"}}}` + "\n\n", false},
		{"chat bare done", false, "data: [DONE]\n\n", false},
		{"chat role only", false, `data: {"choices":[{"delta":{"role":"assistant"},"finish_reason":"stop"}]}` + "\n\n", false},
		{"chat terminal message", false, `data: {"choices":[{"message":{"content":"pong"},"finish_reason":"stop"}]}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, rec := newTestContext()
			upstream := &queuedHTTPUpstream{responses: []*http.Response{newJSONResponse(http.StatusOK, tc.body)}}
			svc := &AccountTestService{httpUpstream: upstream, cfg: &config.Config{}}
			account := &Account{ID: 95, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1,
				Credentials: map[string]any{"api_key": "test-key", "base_url": "https://compat-upstream.example/v1"},
				Extra:       map[string]any{openai_compat.ExtraKeyResponsesSupported: tc.responses},
			}
			err := svc.testOpenAIAccountConnection(ctx, account, "gpt-5.4", "", AccountTestModeDefault)
			require.Len(t, upstream.requests, 1)
			if tc.success {
				require.NoError(t, err)
				require.Equal(t, 1, strings.Count(rec.Body.String(), `"text":"pong"`), rec.Body.String())
				require.Contains(t, rec.Body.String(), `"success":true`)
			} else {
				require.Error(t, err)
				require.Contains(t, rec.Body.String(), `"type":"error"`)
				require.NotContains(t, rec.Body.String(), `"success":true`)
			}
		})
	}
}

func TestAccountTestService_OpenAIStreamEOFBeforeCompletedFails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, recorder := newTestContext()

	resp := newJSONResponse(http.StatusOK, "")
	resp.Body = io.NopCloser(strings.NewReader(`data: {"type":"response.output_text.delta","delta":"hi"}

`))

	upstream := &queuedHTTPUpstream{responses: []*http.Response{resp}}
	svc := &AccountTestService{httpUpstream: upstream}
	account := &Account{
		ID:          90,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeOAuth,
		Concurrency: 1,
		Credentials: map[string]any{"access_token": "test-token"},
	}

	err := svc.testOpenAIAccountConnection(ctx, account, "gpt-5.4", "", "")
	require.Error(t, err)
	require.Contains(t, recorder.Body.String(), "response.completed")
	require.NotContains(t, recorder.Body.String(), `"success":true`)
}

func TestAccountTestService_DeepSeekCustomBaseURLUsesV1ResponsesPath(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := newTestContext()

	resp := newJSONResponse(http.StatusOK, "")
	resp.Body = io.NopCloser(strings.NewReader(successfulResponsesProbeSSE))
	upstream := &queuedHTTPUpstream{responses: []*http.Response{resp}}
	svc := &AccountTestService{
		httpUpstream: upstream,
		cfg:          &config.Config{Security: config.SecurityConfig{URLAllowlist: config.URLAllowlistConfig{Enabled: false}}},
	}
	account := &Account{
		ID:          91,
		Platform:    PlatformDeepseek,
		Type:        AccountTypeAPIKey,
		Concurrency: 1,
		Credentials: map[string]any{
			"api_key":      "sk-test",
			"base_url":     "https://relay.example.com/v1",
			"api_protocol": APIProtocolResponses,
		},
		Extra: map[string]any{
			openai_compat.ExtraKeyResponsesSupported: true,
		},
	}

	err := svc.testOpenAIAccountConnection(ctx, account, "gpt-5.4", "", "")
	require.NoError(t, err)
	require.Len(t, upstream.requests, 1)
	require.Equal(t, "https://relay.example.com/v1/responses", upstream.requests[0].URL.String())
}

func TestAccountTestService_DeepSeekResponsesRoutesToOpenAIProbe(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := newTestContext()

	resp := newJSONResponse(http.StatusOK, "")
	resp.Body = io.NopCloser(strings.NewReader(successfulResponsesProbeSSE))
	upstream := &queuedHTTPUpstream{responses: []*http.Response{resp}}
	svc := &AccountTestService{
		httpUpstream: upstream,
		cfg:          &config.Config{Security: config.SecurityConfig{URLAllowlist: config.URLAllowlistConfig{Enabled: false}}},
	}
	account := &Account{
		ID:          93,
		Platform:    PlatformDeepseek,
		Type:        AccountTypeAPIKey,
		Concurrency: 1,
		Credentials: map[string]any{
			"api_key":      "sk-test",
			"base_url":     "https://relay.example.com/v1",
			"api_protocol": APIProtocolResponses,
		},
		Extra: map[string]any{
			openai_compat.ExtraKeyResponsesSupported: true,
		},
	}
	repo := &openAIAccountTestRepo{
		mockAccountRepoForTest: mockAccountRepoForTest{
			accountsByID: map[int64]*Account{93: account},
		},
	}
	svc.accountRepo = repo

	err := svc.TestAccountConnection(ctx, account.ID, "gpt-5.4", "", "")
	require.NoError(t, err)
	require.Len(t, upstream.requests, 1)
	require.Equal(t, "https://relay.example.com/v1/responses", upstream.requests[0].URL.String())
}

func TestAccountTestService_DeepSeekDefaultBaseURLUsesNativeResponsesPath(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := newTestContext()

	resp := newJSONResponse(http.StatusOK, "")
	resp.Body = io.NopCloser(strings.NewReader(successfulResponsesProbeSSE))
	upstream := &queuedHTTPUpstream{responses: []*http.Response{resp}}
	svc := &AccountTestService{
		httpUpstream: upstream,
		cfg:          &config.Config{Security: config.SecurityConfig{URLAllowlist: config.URLAllowlistConfig{Enabled: false}}},
	}
	account := &Account{
		ID:          92,
		Platform:    PlatformDeepseek,
		Type:        AccountTypeAPIKey,
		Concurrency: 1,
		Credentials: map[string]any{
			"api_key":      "sk-test",
			"api_protocol": APIProtocolResponses,
		},
		Extra: map[string]any{
			openai_compat.ExtraKeyResponsesSupported: true,
		},
	}

	err := svc.testOpenAIAccountConnection(ctx, account, "gpt-5.4", "", "")
	require.NoError(t, err)
	require.Len(t, upstream.requests, 1)
	require.Equal(t, "https://api.deepseek.com/responses", upstream.requests[0].URL.String())
}

func TestAccountTestService_OpenAI429PersistsSnapshotAndRateLimitState(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := newTestContext()

	resp := newJSONResponse(http.StatusTooManyRequests, `{"error":{"type":"usage_limit_reached","message":"limit reached","resets_at":1777283883}}`)
	resp.Header.Set("x-codex-primary-used-percent", "100")
	resp.Header.Set("x-codex-primary-reset-after-seconds", "604800")
	resp.Header.Set("x-codex-primary-window-minutes", "10080")
	resp.Header.Set("x-codex-secondary-used-percent", "100")
	resp.Header.Set("x-codex-secondary-reset-after-seconds", "18000")
	resp.Header.Set("x-codex-secondary-window-minutes", "300")

	repo := &openAIAccountTestRepo{}
	upstream := &queuedHTTPUpstream{responses: []*http.Response{resp}}
	svc := &AccountTestService{accountRepo: repo, httpUpstream: upstream}
	account := &Account{
		ID:          88,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeOAuth,
		Status:      StatusError,
		Concurrency: 1,
		Credentials: map[string]any{"access_token": "test-token"},
	}

	err := svc.testOpenAIAccountConnection(ctx, account, "gpt-5.4", "", "")
	require.Error(t, err)
	require.NotEmpty(t, repo.updatedExtra)
	require.Equal(t, 100.0, repo.updatedExtra["codex_5h_used_percent"])
	require.Equal(t, account.ID, repo.rateLimitedID)
	require.NotNil(t, repo.rateLimitedAt)
	require.Equal(t, account.ID, repo.clearedErrorID)
	require.Equal(t, StatusActive, account.Status)
	require.Empty(t, account.ErrorMessage)
	require.NotNil(t, account.RateLimitResetAt)
}

func TestAccountTestService_OpenAI429BodyOnlyPersistsRateLimitAndClearsStaleError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := newTestContext()

	resp := newJSONResponse(http.StatusTooManyRequests, `{"error":{"type":"usage_limit_reached","message":"limit reached","resets_at":"1777283883"}}`)

	repo := &openAIAccountTestRepo{}
	upstream := &queuedHTTPUpstream{responses: []*http.Response{resp}}
	svc := &AccountTestService{accountRepo: repo, httpUpstream: upstream}
	account := &Account{
		ID:           77,
		Platform:     PlatformOpenAI,
		Type:         AccountTypeOAuth,
		Status:       StatusError,
		ErrorMessage: "Access forbidden (403): account may be suspended or lack permissions",
		Concurrency:  1,
		Credentials:  map[string]any{"access_token": "test-token"},
	}

	err := svc.testOpenAIAccountConnection(ctx, account, "gpt-5.4", "", "")
	require.Error(t, err)
	require.Equal(t, account.ID, repo.rateLimitedID)
	require.NotNil(t, repo.rateLimitedAt)
	require.Equal(t, account.ID, repo.clearedErrorID)
	require.Equal(t, StatusActive, account.Status)
	require.Empty(t, account.ErrorMessage)
	require.NotNil(t, account.RateLimitResetAt)
	require.Empty(t, repo.updatedExtra)
}

func TestAccountTestService_OpenAI429SyncsObservedPlanType(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := newTestContext()

	resp := newJSONResponse(http.StatusTooManyRequests, `{"error":{"type":"usage_limit_reached","message":"limit reached","plan_type":"free","resets_at":1777283883}}`)

	repo := &openAIAccountTestRepo{}
	upstream := &queuedHTTPUpstream{responses: []*http.Response{resp}}
	svc := &AccountTestService{accountRepo: repo, httpUpstream: upstream}
	account := &Account{
		ID:          81,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeOAuth,
		Status:      StatusActive,
		Concurrency: 1,
		Credentials: map[string]any{"access_token": "test-token", "plan_type": "plus"},
	}

	err := svc.testOpenAIAccountConnection(ctx, account, "gpt-5.4", "", "")
	require.Error(t, err)
	require.Equal(t, []int64{account.ID}, repo.bulkUpdatedIDs)
	require.Equal(t, "free", repo.bulkUpdatedPayload.Credentials["plan_type"])
	require.Equal(t, "free", account.Credentials["plan_type"])
	require.Equal(t, account.ID, repo.rateLimitedID)
	require.NotNil(t, account.RateLimitResetAt)
}

func TestAccountTestService_OpenAI429ActiveAccountDoesNotClearError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := newTestContext()

	resp := newJSONResponse(http.StatusTooManyRequests, `{"error":{"type":"usage_limit_reached","message":"limit reached","resets_in_seconds":3600}}`)

	repo := &openAIAccountTestRepo{}
	upstream := &queuedHTTPUpstream{responses: []*http.Response{resp}}
	svc := &AccountTestService{accountRepo: repo, httpUpstream: upstream}
	account := &Account{
		ID:          78,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeOAuth,
		Status:      StatusActive,
		Concurrency: 1,
		Credentials: map[string]any{"access_token": "test-token"},
	}

	err := svc.testOpenAIAccountConnection(ctx, account, "gpt-5.4", "", "")
	require.Error(t, err)
	require.Equal(t, account.ID, repo.rateLimitedID)
	require.NotNil(t, repo.rateLimitedAt)
	require.Zero(t, repo.clearedErrorID)
	require.Equal(t, StatusActive, account.Status)
	require.NotNil(t, account.RateLimitResetAt)
}

func TestAccountTestService_OpenAI429WithoutResetSignalDoesNotMutateRuntimeState(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := newTestContext()

	resp := newJSONResponse(http.StatusTooManyRequests, `{"error":{"type":"usage_limit_reached","message":"limit reached"}}`)

	repo := &openAIAccountTestRepo{}
	upstream := &queuedHTTPUpstream{responses: []*http.Response{resp}}
	svc := &AccountTestService{accountRepo: repo, httpUpstream: upstream}
	account := &Account{
		ID:           79,
		Platform:     PlatformOpenAI,
		Type:         AccountTypeOAuth,
		Status:       StatusError,
		ErrorMessage: "stale 403",
		Concurrency:  1,
		Credentials:  map[string]any{"access_token": "test-token"},
	}

	err := svc.testOpenAIAccountConnection(ctx, account, "gpt-5.4", "", "")
	require.Error(t, err)
	require.Zero(t, repo.rateLimitedID)
	require.Nil(t, repo.rateLimitedAt)
	require.Zero(t, repo.clearedErrorID)
	require.Equal(t, StatusError, account.Status)
	require.Equal(t, "stale 403", account.ErrorMessage)
	require.Nil(t, account.RateLimitResetAt)
}

func TestAccountTestService_OpenAI401SetsPermanentErrorOnly(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := newTestContext()

	resp := newJSONResponse(http.StatusUnauthorized, `{"error":"bad token"}`)

	repo := &openAIAccountTestRepo{}
	upstream := &queuedHTTPUpstream{responses: []*http.Response{resp}}
	svc := &AccountTestService{accountRepo: repo, httpUpstream: upstream}
	account := &Account{
		ID:          80,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeOAuth,
		Status:      StatusActive,
		Concurrency: 1,
		Credentials: map[string]any{"access_token": "test-token"},
	}

	err := svc.testOpenAIAccountConnection(ctx, account, "gpt-5.4", "", "")
	require.Error(t, err)
	require.Equal(t, account.ID, repo.setErrorID)
	require.Contains(t, repo.setErrorMsg, "Authentication failed (401)")
	require.Zero(t, repo.rateLimitedID)
	require.Zero(t, repo.clearedErrorID)
	require.Nil(t, account.RateLimitResetAt)
}

func TestAccountTestService_OfficialOpenAIAPIKeyResponsesUsesStandardRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, baseURL := range []string{"", "https://api.openai.com/v1"} {
		t.Run(baseURL, func(t *testing.T) {
			ctx, _ := newTestContext()
			resp := newJSONResponse(http.StatusOK, successfulResponsesProbeSSE)
			upstream := &queuedHTTPUpstream{responses: []*http.Response{resp}}
			svc := &AccountTestService{httpUpstream: upstream, cfg: &config.Config{}}
			account := &Account{
				Platform:    PlatformOpenAI,
				Type:        AccountTypeAPIKey,
				Credentials: map[string]any{"api_key": "sk-test", "base_url": baseURL},
				Extra:       map[string]any{openai_compat.ExtraKeyResponsesSupported: true},
			}

			require.NoError(t, svc.testOpenAIAccountConnection(ctx, account, "gpt-5.4", "", ""))
			require.Len(t, upstream.requests, 1)
			req := upstream.requests[0]
			require.Equal(t, openaiPlatformAPIURL, req.URL.String())
			require.Equal(t, "Bearer sk-test", req.Header.Get("Authorization"))
			require.NotEqual(t, codexCLIUserAgent, req.UserAgent())
			for _, key := range []string{"Originator", "Version", "OpenAI-Beta", "X-Codex-Window-ID"} {
				require.Empty(t, req.Header.Get(key), key)
			}
			body, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.Equal(t, "gpt-5.4", gjson.GetBytes(body, "model").String())
			require.True(t, gjson.GetBytes(body, "stream").Bool())
			require.False(t, gjson.GetBytes(body, "instructions").Exists())
		})
	}
}

func TestAccountTestService_CustomOpenAIAPIKeyResponsesUsesCodexProbeHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := newTestContext()

	resp := newJSONResponse(http.StatusOK, "")
	resp.Body = io.NopCloser(strings.NewReader(successfulResponsesProbeSSE))
	upstream := &queuedHTTPUpstream{responses: []*http.Response{resp}}
	svc := &AccountTestService{
		httpUpstream: upstream,
		cfg:          &config.Config{Security: config.SecurityConfig{URLAllowlist: config.URLAllowlistConfig{Enabled: false}}},
	}
	account := &Account{
		ID:          95,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Concurrency: 1,
		Credentials: map[string]any{
			"api_key":  "sk-test",
			"base_url": "https://compat-upstream.example/v1",
		},
		Extra: map[string]any{openai_compat.ExtraKeyResponsesSupported: true},
	}

	err := svc.testOpenAIAccountConnection(ctx, account, "gpt-5.4", "", "")
	require.NoError(t, err)
	require.Len(t, upstream.requests, 1)
	req := upstream.requests[0]
	require.Equal(t, "https://compat-upstream.example/v1/responses", req.URL.String())
	requireOpenAICodexProbeHeaders(t, req.Header)
}

func TestGeminiGroupCompatibleKeyManualTestUsesChat(t *testing.T) {
	ctx, recorder := newTestContext()
	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n")),
	}}
	svc := &AccountTestService{
		httpUpstream: upstream,
		cfg:          &config.Config{Security: config.SecurityConfig{URLAllowlist: config.URLAllowlistConfig{Enabled: false}}},
	}
	account := &Account{
		ID: 91, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1,
		GroupIDs:    []int64{99},
		Groups:      []*Group{{ID: 99, Platform: PlatformGemini}},
		Credentials: map[string]any{"api_key": "test-key", "base_url": "https://relay.example/v1"},
		Extra:       map[string]any{"openai_display_provider": "gemini"},
	}
	require.NoError(t, svc.testOpenAIAccountConnection(ctx, account, "gemini-3-flash", "hello", ""))
	require.Equal(t, "https://relay.example/v1/chat/completions", upstream.lastReq.URL.String())
	require.Contains(t, recorder.Body.String(), `"success":true`)
	require.NotContains(t, account.Extra, openai_compat.ExtraKeyResponsesMode)
}

func TestAccountTestService_OpenAIAPIKeyResponsesUnsupportedUsesChatCompletionsPath(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, recorder := newTestContext()

	upstreamBody := strings.Join([]string{
		`data: {"id":"chatcmpl_test","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"pong"},"finish_reason":null}]}`,
		"",
		`data: {"id":"chatcmpl_test","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		"",
		"data: [DONE]",
		"",
	}, "\n")
	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(upstreamBody)),
	}}
	svc := &AccountTestService{
		httpUpstream: upstream,
		cfg:          &config.Config{Security: config.SecurityConfig{URLAllowlist: config.URLAllowlistConfig{Enabled: false}}},
	}
	account := &Account{
		ID:          91,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Concurrency: 1,
		Credentials: map[string]any{
			"api_key":  "sk-test",
			"base_url": "https://compat-upstream.example/v1",
		},
		Extra: map[string]any{openai_compat.ExtraKeyResponsesSupported: false},
	}

	err := svc.testOpenAIAccountConnection(ctx, account, "gpt-5.4", "hello", "")
	require.NoError(t, err)
	require.NotNil(t, upstream.lastReq)
	require.Equal(t, HTTPUpstreamProfileOpenAI, HTTPUpstreamProfileFromContext(upstream.lastReq.Context()))
	require.Equal(t, "https://compat-upstream.example/v1/chat/completions", upstream.lastReq.URL.String())
	require.Equal(t, "Bearer sk-test", upstream.lastReq.Header.Get("Authorization"))
	require.Equal(t, "text/event-stream", upstream.lastReq.Header.Get("Accept"))
	require.Equal(t, "gpt-5.4", gjson.GetBytes(upstream.lastBody, "model").String())
	require.True(t, gjson.GetBytes(upstream.lastBody, "stream").Bool())
	require.Equal(t, "hello", gjson.GetBytes(upstream.lastBody, "messages.0.content").String())
	require.False(t, gjson.GetBytes(upstream.lastBody, "input").Exists())
	body := recorder.Body.String()
	require.Contains(t, body, "pong")
	require.Contains(t, body, "已通过 /v1/chat/completions 验证")
	require.Contains(t, body, `"success":true`)
	require.NotContains(t, body, "当前测试接口仅支持 Responses API 路径")
}

func TestAccountTestService_OpenAIChatCompletionsPathReturns4xx(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, recorder := newTestContext()

	upstream := &httpUpstreamRecorder{resp: newJSONResponse(http.StatusBadRequest, `{"error":{"message":"bad request"}}`)}
	svc := &AccountTestService{
		httpUpstream: upstream,
		cfg:          &config.Config{Security: config.SecurityConfig{URLAllowlist: config.URLAllowlistConfig{Enabled: false}}},
	}
	account := &Account{
		ID:          92,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Concurrency: 1,
		Credentials: map[string]any{
			"api_key":  "sk-test",
			"base_url": "https://compat-upstream.example",
		},
		Extra: map[string]any{openai_compat.ExtraKeyResponsesSupported: false},
	}

	err := svc.testOpenAIAccountConnection(ctx, account, "gpt-5.4", "", "")
	require.Error(t, err)
	require.Equal(t, "https://compat-upstream.example/v1/chat/completions", upstream.lastReq.URL.String())
	require.Contains(t, err.Error(), "Chat Completions API (/v1/chat/completions) returned 400")
	require.Contains(t, recorder.Body.String(), "/v1/chat/completions")
	require.NotContains(t, recorder.Body.String(), `"success":true`)
}

func TestAccountTestService_OpenAIChatCompletionsPathTimeout(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, recorder := newTestContext()

	upstream := &httpUpstreamRecorder{err: context.DeadlineExceeded}
	svc := &AccountTestService{
		httpUpstream: upstream,
		cfg:          &config.Config{Security: config.SecurityConfig{URLAllowlist: config.URLAllowlistConfig{Enabled: false}}},
	}
	account := &Account{
		ID:          93,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Concurrency: 1,
		Credentials: map[string]any{
			"api_key":  "sk-test",
			"base_url": "https://compat-upstream.example",
		},
		Extra: map[string]any{openai_compat.ExtraKeyResponsesSupported: false},
	}

	err := svc.testOpenAIAccountConnection(ctx, account, "gpt-5.4", "", "")
	require.Error(t, err)
	require.Equal(t, "https://compat-upstream.example/v1/chat/completions", upstream.lastReq.URL.String())
	require.Contains(t, err.Error(), "Chat Completions API (/v1/chat/completions) request failed")
	require.Contains(t, err.Error(), context.DeadlineExceeded.Error())
	require.Contains(t, recorder.Body.String(), "/v1/chat/completions")
	require.NotContains(t, recorder.Body.String(), `"success":true`)
}

func TestAccountTestService_OpenAIChatCompletionsPathRejectsNonJSONStream(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, recorder := newTestContext()

	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader("data: not-json\n\n")),
	}}
	svc := &AccountTestService{
		httpUpstream: upstream,
		cfg:          &config.Config{Security: config.SecurityConfig{URLAllowlist: config.URLAllowlistConfig{Enabled: false}}},
	}
	account := &Account{
		ID:          94,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Concurrency: 1,
		Credentials: map[string]any{
			"api_key":  "sk-test",
			"base_url": "https://compat-upstream.example",
		},
		Extra: map[string]any{openai_compat.ExtraKeyResponsesSupported: false},
	}

	err := svc.testOpenAIAccountConnection(ctx, account, "gpt-5.4", "", "")
	require.Error(t, err)
	require.Equal(t, "https://compat-upstream.example/v1/chat/completions", upstream.lastReq.URL.String())
	require.Contains(t, err.Error(), "Invalid Chat Completions response from /v1/chat/completions")
	require.Contains(t, recorder.Body.String(), "/v1/chat/completions")
	require.NotContains(t, recorder.Body.String(), `"success":true`)
}
