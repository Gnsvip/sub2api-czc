//go:build unit

package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

func newCodexCompressionAccount(accountType string, extra map[string]any) *Account {
	return &Account{ID: 41, Platform: PlatformOpenAI, Type: accountType, Extra: extra}
}

func codexCompressionEnabledAccount() *Account {
	return newCodexCompressionAccount(AccountTypeOAuth, map[string]any{"codex_request_compression": true})
}

func newCodexUpstreamTestRequest(t *testing.T, target string, body []byte) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, target, bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("content-type", "application/json")
	return req
}

func decodeZstd(t *testing.T, compressed []byte) []byte {
	t.Helper()
	decoder, err := zstd.NewReader(nil)
	require.NoError(t, err)
	defer decoder.Close()
	decoded, err := decoder.DecodeAll(compressed, nil)
	require.NoError(t, err)
	return decoded
}

func readRequestBody(t *testing.T, body io.Reader) []byte {
	t.Helper()
	data, err := io.ReadAll(body)
	require.NoError(t, err)
	return data
}

func codexCompressionTestBody() []byte {
	return []byte(`{"model":"gpt-5.4","input":[` +
		strings.Repeat(`{"type":"message","role":"user","content":[{"type":"input_text","text":"hello world"}]},`, 200) +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"done"}]}],"stream":true}`)
}

func TestApplyCodexRequestCompressionCompressesCodexResponses(t *testing.T) {
	body := codexCompressionTestBody()
	req := newCodexUpstreamTestRequest(t, chatgptCodexURL, body)

	require.NoError(t, applyCodexRequestCompression(req, codexCompressionEnabledAccount()))

	require.Equal(t, "zstd", req.Header.Get("Content-Encoding"))
	require.Equal(t, "application/json", req.Header.Get("content-type"))
	wire := readRequestBody(t, req.Body)
	require.Less(t, len(wire), len(body)/4)
	require.Equal(t, int64(len(wire)), req.ContentLength)
	require.Equal(t, body, decodeZstd(t, wire))

	// Retries replay the compressed body, consistent with the header.
	replay, err := req.GetBody()
	require.NoError(t, err)
	require.Equal(t, wire, readRequestBody(t, replay))
}

func TestApplyCodexRequestCompressionSkipsWhenNotApplicable(t *testing.T) {
	body := codexCompressionTestBody()
	tests := []struct {
		name    string
		account *Account
		target  string
		prepare func(req *http.Request)
	}{
		{name: "nil account", account: nil, target: chatgptCodexURL},
		{name: "switch missing", account: newCodexCompressionAccount(AccountTypeOAuth, nil), target: chatgptCodexURL},
		{
			name:    "switch off",
			account: newCodexCompressionAccount(AccountTypeOAuth, map[string]any{"codex_request_compression": false}),
			target:  chatgptCodexURL,
		},
		{
			name:    "non-boolean switch",
			account: newCodexCompressionAccount(AccountTypeOAuth, map[string]any{"codex_request_compression": "true"}),
			target:  chatgptCodexURL,
		},
		{
			name:    "API key account",
			account: newCodexCompressionAccount(AccountTypeAPIKey, map[string]any{"codex_request_compression": true}),
			target:  chatgptCodexURL,
		},
		{name: "compact sub-path", account: codexCompressionEnabledAccount(), target: chatgptCodexURL + "/compact"},
		{name: "platform API", account: codexCompressionEnabledAccount(), target: openaiPlatformAPIURL},
		{name: "custom base URL", account: codexCompressionEnabledAccount(), target: "https://relay.example.com/backend-api/codex/responses"},
		{
			name:    "already encoded",
			account: codexCompressionEnabledAccount(),
			target:  chatgptCodexURL,
			prepare: func(req *http.Request) { req.Header.Set("Content-Encoding", "gzip") },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := newCodexUpstreamTestRequest(t, tt.target, body)
			wantEncoding := ""
			if tt.prepare != nil {
				tt.prepare(req)
				wantEncoding = req.Header.Get("Content-Encoding")
			}

			require.NoError(t, applyCodexRequestCompression(req, tt.account))

			require.Equal(t, wantEncoding, req.Header.Get("Content-Encoding"))
			require.Equal(t, int64(len(body)), req.ContentLength)
			require.Equal(t, body, readRequestBody(t, req.Body))
		})
	}
}

func TestApplyCodexRequestCompressionSkipsEmptyBody(t *testing.T) {
	req := newCodexUpstreamTestRequest(t, chatgptCodexURL, nil)
	require.NoError(t, applyCodexRequestCompression(req, codexCompressionEnabledAccount()))
	require.Empty(t, req.Header.Get("Content-Encoding"))
}

func TestApplyCodexRequestCompressionSupportsSetupTokenAccounts(t *testing.T) {
	account := newCodexCompressionAccount(AccountTypeSetupToken, map[string]any{"codex_request_compression": true})
	require.True(t, account.IsCodexRequestCompressionEnabled())

	req := newCodexUpstreamTestRequest(t, chatgptCodexURL, codexCompressionTestBody())
	require.NoError(t, applyCodexRequestCompression(req, account))
	require.Equal(t, "zstd", req.Header.Get("Content-Encoding"))
}

func TestCodexLongSessionHTTPPolicy(t *testing.T) {
	const relay = "https://relay.invalid/v1/responses"
	for _, tc := range []struct {
		name, policy, mode, kind, target, want string
	}{
		{"disabled", "off", "gzip", AccountTypeAPIKey, relay, "skip"},
		{"observe", "observe", "off", AccountTypeOAuth, chatgptCodexURL, ""},
		{"default", "smart", "", AccountTypeOAuth, chatgptCodexURL, ""},
		{"inherit", "smart", "inherit", AccountTypeAPIKey, relay, ""},
		{"off", "smart", "off", AccountTypeOAuth, chatgptCodexURL, "identity"},
		{"auto native", "smart", "auto", AccountTypeOAuth, chatgptCodexURL, "zstd"},
		{"auto setup", "smart", "auto", AccountTypeSetupToken, chatgptCodexURL, "zstd"},
		{"auto key", "smart", "auto", AccountTypeAPIKey, relay, "identity"},
		{"auto custom host", "smart", "auto", AccountTypeOAuth, relay, "identity"},
		{"auto unary", "smart", "auto", AccountTypeOAuth, chatgptCodexURL + "/compact", "identity"},
		{"manual", "smart", "zstd", AccountTypeAPIKey, relay, "zstd"},
		{"manual unary", "smart", "gzip", AccountTypeAPIKey, relay + "/compact", "gzip"},
		{"images", "smart", "gzip", AccountTypeAPIKey, "https://relay.invalid/v1/images/edits", "skip"},
		{"tokens", "smart", "gzip", AccountTypeAPIKey, relay + "/input_tokens", "skip"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := WithCodexLongSession(context.Background(), CodexLongSessionPolicy{Mode: tc.policy})
			req := newCodexUpstreamTestRequest(t, tc.target, codexCompressionTestBody()).WithContext(ctx)
			account := newCodexCompressionAccount(tc.kind, map[string]any{"codex_long_session_compression": tc.mode})
			require.Nil(t, newCodexHTTPTransfer(req, account), "WS bridge lacks POST admission")
			ctx = WithCodexHTTPState(ctx, strings.HasSuffix(tc.target, "/compact"), false)
			upstreamCtx, release := detachUpstreamContext(ctx)
			defer release()
			req = req.WithContext(upstreamCtx)
			got := newCodexHTTPTransfer(req, account)
			if tc.want == "skip" {
				require.Nil(t, got)
				return
			}
			require.NotNil(t, got)
			require.Equal(t, tc.want, got.Encoding)
			require.Equal(t, req.ContentLength, got.OriginalBytes)
			for _, platform := range []string{PlatformGemini, PlatformDeepseek, PlatformAnthropic} {
				account.Platform = platform
				require.Nil(t, newCodexHTTPTransfer(req, account))
			}
		})
	}
}

func TestCodexLongSessionImageWindowPolicy(t *testing.T) {
	const relay = "https://relay.invalid"
	image := `{"image_url":"data:image/png;base64,` + strings.Repeat("ABCD", 1<<18) + `","type":"input_image"}`
	previous := `{"type":"message","role":"user","content":[` + image + `]},`
	tool := `{"type":"function_call","call_id":"x","name":"view","arguments":"{}"},` +
		`{"type":"function_call_output","call_id":"x","output":[` + image + `]},`
	current := `{"type":"message","content":[` + image + "," + image + `],"role":"user"}`
	body := []byte(`{"model":"gpt-5.4","input":[` + previous + tool + current + `]}`)
	stats := new(requestmodel.ResponseInputStats)
	ctx := WithCodexInputStats(context.Background(), stats)
	_, conflict := requestmodel.ConflictingFieldWithStats("application/json", body, stats)
	require.False(t, conflict)
	require.Equal(t, 2, stats.HistoryImageCount)
	require.Equal(t, int64(2<<20), stats.HistoryImageBytes)
	for _, tc := range []struct {
		name, policy, mode, kind, base string
		large, want                    bool
	}{
		{"manual relay", "smart", "zstd", AccountTypeAPIKey, relay, true, true},
		{"below threshold", "smart", "zstd", AccountTypeAPIKey, relay, false, false},
		{"observe", "observe", "zstd", AccountTypeAPIKey, relay, true, false},
		{"auto", "smart", "auto", AccountTypeAPIKey, relay, true, false},
		{"gzip", "smart", "gzip", AccountTypeAPIKey, relay, true, false},
		{"native", "smart", "zstd", AccountTypeOAuth, relay, true, false},
		{"no origin", "smart", "zstd", AccountTypeAPIKey, "", true, false},
		{"other origin", "smart", "zstd", AccountTypeAPIKey, "https://other.invalid", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			active := WithCodexLongSession(ctx, CodexLongSessionPolicy{Mode: tc.policy})
			active = WithCodexHTTPState(active, false, tc.large)
			upstream, release := detachUpstreamContext(active)
			defer release()
			req := newCodexUpstreamTestRequest(t, relay+"/v1/responses", body).WithContext(upstream)
			account := newCodexCompressionAccount(tc.kind, map[string]any{"codex_long_session_compression": tc.mode})
			account.Credentials = map[string]any{"base_url": tc.base}
			transfer := newCodexHTTPTransfer(req, account)
			require.NotNil(t, transfer)
			require.Equal(t, tc.want, transfer.LargeImageHistory)
		})
	}
}

func TestCodexLongSessionHTTPLegacySwitches(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.OpenAIWS.CodexRequestCompressionEnabled = true
	cfg.Gateway.OpenAIWS.ExactFidelityEnabled = true
	for _, tc := range []struct{ policy, mode, wantLegacy, wantTransport string }{
		{"observe", "off", "zstd", ""},
		{"smart", "inherit", "zstd", ""},
		{"smart", "off", "", "identity"},
		{"smart", "gzip", "", "gzip"},
		{"smart", "auto", "", "zstd"},
	} {
		t.Run(tc.policy+"/"+tc.mode, func(t *testing.T) {
			account := codexCompressionEnabledAccount()
			account.Extra["codex_long_session_compression"] = tc.mode
			ctx := WithCodexLongSession(context.Background(), CodexLongSessionPolicy{Mode: tc.policy})
			ctx = WithCodexHTTPState(ctx, false, false)
			body := codexCompressionTestBody()
			req := newCodexUpstreamTestRequest(t, chatgptCodexURL, body).WithContext(ctx)
			upstream := &codexCompressionCaptureUpstream{}
			gateway := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream}
			resp, err := gateway.doOpenAIUpstream(req, "", account)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			require.Equal(t, tc.wantLegacy, upstream.header.Get("Content-Encoding"))
			transfer := CodexHTTPTransferFromContext(resp.Request.Context())
			require.NotNil(t, transfer)
			require.Equal(t, tc.wantTransport, transfer.Encoding)
			require.Equal(t, int64(len(body)), transfer.OriginalBytes)
			if tc.wantLegacy == "" {
				require.Equal(t, body, upstream.body)
			} else {
				require.Equal(t, body, decodeZstd(t, upstream.body))
			}
		})
	}
}

// codexCompressionCaptureUpstream records the last request it receives.
type codexCompressionCaptureUpstream struct {
	header http.Header
	body   []byte
	length int64
}

func (u *codexCompressionCaptureUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	u.header = req.Header.Clone()
	u.length = req.ContentLength
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	u.body = body
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
}

func (u *codexCompressionCaptureUpstream) DoWithTLS(req *http.Request, proxyURL string, accountID int64, accountConcurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, accountConcurrency)
}

func TestDoOpenAIUpstreamSendsCompressedCodexPassthroughBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	account := codexCompressionEnabledAccount()
	account.Credentials = map[string]any{"chatgpt_account_id": "account-compression"}
	body := codexCompressionTestBody()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))

	upstream := &codexCompressionCaptureUpstream{}
	svc := &OpenAIGatewayService{httpUpstream: upstream}

	req, err := svc.buildUpstreamRequestOpenAIPassthrough(context.Background(), c, account, body, "oauth-token")
	require.NoError(t, err)
	prepared, err := req.GetBody()
	require.NoError(t, err)
	defer prepared.Close()
	expected := readRequestBody(t, prepared)
	// Compression must preserve the request after the Codex builder applies defaults.
	require.Empty(t, req.Header.Get("Content-Encoding"))

	resp, err := svc.doOpenAIUpstream(req, "", account)
	require.NoError(t, err)
	_ = resp.Body.Close()

	require.Equal(t, "zstd", upstream.header.Get("Content-Encoding"))
	require.Equal(t, int64(len(upstream.body)), upstream.length)
	require.Equal(t, expected, decodeZstd(t, upstream.body))
}

func TestDoOpenAIUpstreamKeepsCodexBodyWhenAccountSwitchOff(t *testing.T) {
	account := newCodexCompressionAccount(AccountTypeOAuth, nil)
	body := codexCompressionTestBody()
	upstream := &codexCompressionCaptureUpstream{}
	svc := &OpenAIGatewayService{httpUpstream: upstream}

	resp, err := svc.doOpenAIUpstream(newCodexUpstreamTestRequest(t, chatgptCodexURL, body), "", account)
	require.NoError(t, err)
	_ = resp.Body.Close()

	require.Empty(t, upstream.header.Get("Content-Encoding"))
	require.Equal(t, body, upstream.body)
}

func TestCodexRequestReplayUsesIndependentReaders(t *testing.T) {
	body := []byte(`{"model":"gpt-6-astra","input":"` + strings.Repeat("hello", 8192) + `"}`)
	req := newCodexUpstreamTestRequest(t, chatgptCodexURL, body)
	useOpenAIReplayBytes(req, body)
	r1, err := req.GetBody()
	require.NoError(t, err)
	r2, err := req.GetBody()
	require.NoError(t, err)
	_, err = io.ReadFull(r1, make([]byte, 11))
	require.NoError(t, err)
	require.Equal(t, body, readRequestBody(t, r2))
	require.Equal(t, body[11:], readRequestBody(t, r1))
	require.NoError(t, applyCodexRequestCompression(req, codexCompressionEnabledAccount()))
	replay, err := req.GetBody()
	require.NoError(t, err)
	wire := readRequestBody(t, replay)
	require.Equal(t, wire, readRequestBody(t, req.Body))
	require.Equal(t, body, decodeZstd(t, wire))
	req.GetBody = nil
	useOpenAIReplayBytes(req, wire)
	require.Nil(t, req.GetBody, "one-shot body must not become replayable")
}

func TestCodexResponsesBuilderReplayMatchesFinalBody(t *testing.T) {
	svc := &OpenAIGatewayService{cfg: codexProbeConfig(nil), tiboRouteDisabled: true}
	account := codexCompressionEnabledAccount()
	account.Credentials = map[string]any{"access_token": "synthetic-access", "chatgpt_account_id": "synthetic-account"}
	for _, passthrough := range []bool{false, true} {
		c := codexSourceTestContext(codexSourceTestUA, "codex_cli_rs", "0.0.0")
		body := codexCompressionTestBody()
		var req *http.Request
		var err error
		if passthrough {
			req, err = svc.buildUpstreamRequestOpenAIPassthrough(context.Background(), c, account, body, "synthetic-access")
		} else {
			req, err = svc.buildUpstreamRequest(context.Background(), c, account, body, "synthetic-access", true, "", true)
		}
		require.NoError(t, err)
		require.NotNil(t, req.GetBody)
		expected := readRequestBody(t, req.Body)
		require.Contains(t, string(expected), "client_metadata")
		require.Equal(t, int64(len(expected)), req.ContentLength)
		for i := 0; i < 2; i++ {
			r, err := req.GetBody()
			require.NoError(t, err)
			require.Equal(t, expected, readRequestBody(t, r))
			require.NoError(t, r.Close())
		}
		require.NoError(t, applyCodexRequestCompression(req, account))
		require.Equal(t, expected, decodeZstd(t, readRequestBody(t, req.Body)))
	}
}
