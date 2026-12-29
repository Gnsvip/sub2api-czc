//go:build unit

package middleware

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type sessionSettingsRepo struct {
	service.SettingRepository
	settings string
}

func (r *sessionSettingsRepo) GetValue(context.Context, string) (string, error) {
	return r.settings, nil
}
func (r *sessionSettingsRepo) Set(_ context.Context, _ string, value string) error {
	r.settings = value
	return nil
}

func sessionPolicy(mode string) service.CodexLongSessionPolicy {
	return service.CodexLongSessionPolicy{Mode: mode, StatsMiB: 1, SoftMiB: 2, HardMiB: 3, RecoveryMiB: 5}
}
func sessionRouter(t *testing.T, p service.CodexLongSessionPolicy, budget int64, next gin.HandlerFunc) (*gin.Engine, *service.SettingService) {
	t.Helper()
	svc := service.NewSettingService(&sessionSettingsRepo{}, &config.Config{})
	require.NoError(t, svc.SetCodexLongSession(context.Background(), service.CodexLongSessionSettings{Global: p, Groups: map[string]service.CodexLongSessionPolicy{}}))
	r := gin.New()
	r.Use(RequestBodyLimit(128<<20, httputil.NewBodyMemoryBudget(budget)))
	r.Use(func(c *gin.Context) {
		k := &service.APIKey{ID: 3, UserID: 5, Group: &service.Group{ID: 1, Platform: service.PlatformOpenAI}}
		if c.GetHeader("Test-Group") == "2" {
			k.Group.ID = 2
		}
		if c.GetHeader("Test-Key") == "4" {
			k.ID = 4
		}
		if c.GetHeader("Test-Other") == "1" {
			k.Group.Platform = service.PlatformGemini
		}
		k.GroupID = &k.Group.ID
		c.Set(string(ContextKeyAPIKey), k)
	})
	r.Use(CodexLongSession(svc, 128<<20), GroupModelAllowlist(), RejectConflictingRequestFields())
	for _, path := range []string{"/responses", "/v1/responses", "/backend-api/codex/responses", "/responses/compact", "/v1/responses/compact", "/v1/responses/input_tokens", "/v1/images/edits"} {
		r.POST(path, next)
	}
	return r, svc
}

func codexUpload(path string, data []byte) *http.Request {
	r := httptest.NewRequest("POST", path, bytes.NewReader(data))
	r.Header.Set("User-Agent", "codex_cli_rs/0.179.0")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("session_id", "session-for-tests")
	return r
}

func sessionBody(n int, trigger bool) []byte {
	start := `{"model":"gpt-5.4","stream":true,"input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,YWJj"}]},{"type":"function_call","name":"test","call_id":"a","arguments":"{}"},{"type":"function_call_output","call_id":"a","output":"`
	end := `"},{"role":"user","content":"continue"}`
	if trigger {
		end += `,{"type":"compaction_trigger"}`
	}
	end += `]}`
	b := bytes.Repeat([]byte("x"), n)
	copy(b, start)
	copy(b[len(b)-len(end):], end)
	return b
}

func TestCodexLongSessionAdmission(t *testing.T) {
	var calls atomic.Int32
	r, svc := sessionRouter(t, sessionPolicy("smart"), 128<<20, func(c *gin.Context) {
		calls.Add(1)
		c.Status(200)
		if service.CodexLongSessionActive(c.Request.Context()) {
			c.Header("Active", "1")
		}
		service.MarkCodexHTTPSuccess(c)
	})
	run := func(req *http.Request, want int) *httptest.ResponseRecorder {
		t.Helper()
		before := calls.Load()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, want, w.Code, w.Body.String())
		if want == 200 {
			before++
		}
		require.Equal(t, before, calls.Load())
		return w
	}
	for _, path := range []string{"/v1/responses", "/responses", "/backend-api/codex/responses"} {
		run(codexUpload(path, sessionBody(3<<20, false)), 200)
		run(codexUpload(path, sessionBody((3<<20)+1, false)), 413)
		run(codexUpload(path, sessionBody(5<<20, true)), 200)
		run(codexUpload(path, sessionBody((5<<20)+1, true)), 413)
	}
	for _, path := range []string{"/responses/compact", "/v1/responses/compact"} {
		w := run(codexUpload(path, sessionBody(4<<20, false)), 200)
		require.Empty(t, w.Header().Get("X-Sub2api-Context-Advice"))
	}
	advice := codexUpload("/responses", sessionBody(2<<20, false))
	advice.Header.Set("Session-Id", "advice-window")
	w := run(advice, 200)
	require.Equal(t, "compact-before-next-turn", w.Header().Get("X-Sub2api-Context-Advice"))
	advice = codexUpload("/responses", sessionBody(2<<20, false))
	advice.Header.Set("Session-Id", "advice-window")
	require.Empty(t, run(advice, 200).Header().Get("X-Sub2api-Context-Advice"))
	run(codexUpload("/responses", sessionBody(2<<20-1, false)), 200)
	for _, path := range []string{"/v1/images/edits", "/v1/responses/input_tokens"} {
		require.Empty(t, run(codexUpload(path, sessionBody(4<<20, false)), 200).Header().Get("Active"))
	}
	req := codexUpload("/responses", sessionBody(4<<20, false))
	req.Header.Set("Test-Other", "1")
	run(req, 200)
	req = codexUpload("/responses", sessionBody(4<<20, false))
	req.ContentLength = -1
	req.Header.Set("x-codex-beta-features", "remote_compaction_v2")
	run(req, 413)
	for _, model := range []string{"gpt-image-2", "deepseek-chat", "gemini-3", "claude-test"} {
		payload := bytes.Replace(sessionBody(6<<20, false), []byte("gpt-5.4"), []byte(model), 1)
		require.Empty(t, run(codexUpload("/responses", payload), 200).Header().Get("Active"))
	}
	for _, trigger := range []bool{false, true} {
		var buf bytes.Buffer
		z := gzip.NewWriter(&buf)
		_, err := z.Write(sessionBody(4<<20, trigger))
		require.NoError(t, err)
		require.NoError(t, z.Close())
		req = codexUpload("/responses", buf.Bytes())
		req.Header.Set("Content-Encoding", "gzip")
		if trigger {
			run(req, 200)
		} else {
			run(req, 413)
		}
	}
	for i, id := range []string{"3", "3", "4"} {
		req := codexUpload("/responses", sessionBody(2<<20, false))
		req.Header.Set("Idempotency-Key", "stable-id")
		req.Header.Set("Test-Key", id)
		if i == 1 {
			run(req, 409)
		} else {
			run(req, 200)
		}

	}
	// Equal bodies without an explicit idempotency key must not be swallowed.
	for i := 0; i < 2; i++ {
		run(codexUpload("/responses", sessionBody(2<<20, false)), 200)
	}
	require.NoError(t, svc.SetCodexLongSession(context.Background(), service.CodexLongSessionSettings{Global: sessionPolicy("off"), Groups: map[string]service.CodexLongSessionPolicy{"2": sessionPolicy("smart")}}))
	run(codexUpload("/responses", sessionBody(4<<20, false)), 200)
	req = codexUpload("/responses", sessionBody(4<<20, false))
	req.Header.Set("Test-Group", "2")
	run(req, 413)
	for _, mode := range []string{"off", "observe"} {
		require.NoError(t, svc.SetCodexLongSession(context.Background(), service.CodexLongSessionSettings{Global: sessionPolicy(mode), Groups: map[string]service.CodexLongSessionPolicy{}}))
		req = codexUpload("/responses", sessionBody(4<<20, false))
		req.ContentLength = 51 << 20
		req.Header.Set(recoveryGuard, "1")
		run(req, 413)
		require.Empty(t, run(codexUpload("/responses", sessionBody(4<<20, false)), 200).Header().Get("Active"))
	}
}

func TestCodexLongSessionRecoveryCapacity(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	r, _ := sessionRouter(t, sessionPolicy("smart"), 128<<20, func(c *gin.Context) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		c.Status(200)
	})
	body := sessionBody(4<<20, true)
	send := func(path string) int {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, codexUpload(path, body))
		return w.Code
	}
	done := make(chan int, 1)
	go func() { done <- send("/responses") }()
	select {
	case <-started:
	case code := <-done:
		t.Fatalf("first admission %d", code)
	}
	code := send("/v1/responses/compact")
	close(release)
	require.Equal(t, 429, code)
	require.Equal(t, 200, <-done)
	require.Equal(t, 200, send("/v1/responses"))
	r, _ = sessionRouter(t, sessionPolicy("smart"), 1<<20, func(c *gin.Context) { t.Error("budget bypassed") })
	require.Equal(t, 503, send("/responses"))
}

func TestCodexLongSessionRejectFakeRecovery(t *testing.T) {
	r, _ := sessionRouter(t, sessionPolicy("smart"), 128<<20, func(c *gin.Context) { t.Error("unexpected forwarding") })
	for _, fragment := range []string{`{"content":"compaction_trigger"}`, `{"content":[{"type":"compaction_trigger"}]}`, `{"type":"compaction_trigger"},{"type":"compaction_trigger"}`} {
		body := fmt.Sprintf(`{"model":"gpt-5.4","stream":true,"request_kind":"compaction","input":[{"role":"user","content":"%s"},%s]}`, strings.Repeat("t", 3<<20), fragment)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, codexUpload("/responses", []byte(body)))
		require.Equal(t, 413, w.Code)
	}
	for _, disabled := range []string{`"stream":false`, `"stream":"true"`, `"other":true`} {
		w := httptest.NewRecorder()
		b := bytes.Replace(sessionBody(4<<20, true), []byte(`"stream":true`), []byte(disabled), 1)
		r.ServeHTTP(w, codexUpload("/responses", b))
		require.Equal(t, 413, w.Code)
	}
}

func TestCodexLongSessionRetainedImages(t *testing.T) {
	var forwarded int
	r, _ := sessionRouter(t, sessionPolicy("smart"), 128<<20, func(c *gin.Context) {
		forwarded++
		c.Status(200)
	})
	post := func(compact bool, id, model, checkpoint, last, key string, size int) *httptest.ResponseRecorder {
		t.Helper()
		tail := ""
		if compact {
			tail = `,{"type":"compaction_trigger"}`
		}
		b := fmt.Sprintf(`{"model":%q,"stream":true,"input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,%s%s"}]},{"type":"compaction","encrypted_content":%q},{"role":"user","content":"continue"}%s]}`,
			model, strings.Repeat("A", size), last, checkpoint, tail)
		req := codexUpload("/responses", []byte(b))
		req.Header.Set("session_id", id)
		req.Header.Set("Test-Key", key)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	const n = 3 << 20
	// A checkpoint by itself must not prevent a first legitimate compaction.
	require.Equal(t, 200, post(true, "a", "gpt-5.4", "token", "AA", "3", n).Code)
	w := post(false, "a", "gpt-5.4", "token", "AA", "3", n)
	require.Equal(t, 413, w.Code)
	require.Contains(t, w.Body.String(), "retained_images_too_large")
	require.Equal(t, 413, post(true, "a", "gpt-5.4", "token", "AA", "3", n).Code)
	require.Equal(t, 1, forwarded)
	require.Equal(t, 200, post(true, "b", "gpt-5.4", "token", "AA", "3", n).Code)
	require.Equal(t, 200, post(true, "a", "gpt-5.4", "token", "AA", "4", n).Code)
	require.Equal(t, 200, post(true, "a", "gpt-5.5", "token", "AA", "3", n).Code)
	require.Equal(t, 200, post(true, "a", "gpt-5.4", "other", "AA", "3", n).Code)
	require.Equal(t, 200, post(true, "a", "gpt-5.4", "token", "BB", "3", n).Code)
	require.Equal(t, 200, post(false, "a", "gpt-5.4", "token", "AA", "3", 100).Code)
}

func TestCodexLongSessionInFlightKeys(t *testing.T) {
	a := newCodexAdmission()
	key := [32]byte{1}
	first, duplicate := a.claim(key)
	require.False(t, duplicate)
	require.True(t, first.until.IsZero(), "an active request has no expiry")
	_, duplicate = a.claim(key)
	require.True(t, duplicate)
	a.finish(key, first, false)
	second, duplicate := a.claim(key)
	require.False(t, duplicate)
	a.finish(key, first, false)
	require.Same(t, second, a.operations[key])
	a.finish(key, second, true)
	require.False(t, second.until.IsZero())
	_, duplicate = a.claim(key)
	require.True(t, duplicate)
}

func TestCodexLongSessionSmallTurnClassification(t *testing.T) {
	r, _ := sessionRouter(t, sessionPolicy("smart"), 128<<20, func(c *gin.Context) {
		if service.CodexReplayProtected(c.Request.Context()) {
			c.Status(202)
			return
		}
		require.False(t, service.CodexLongSessionActive(c.Request.Context()))
		ActivateSmallCodexTurn(c, c.GetHeader("Test-Classified-Model"))
		if service.CodexLongSessionActive(c.Request.Context()) {
			c.Status(200)
			return
		}
		c.Status(204)
	})
	for _, tc := range []struct {
		model string
		v2    bool
		want  int
	}{
		{"gpt-5.4", false, 200}, {"gpt-image-2", false, 204}, {"gemini-3", false, 204}, {"gpt-5.4", true, 202},
	} {
		req := codexUpload("/v1/responses", bytes.Replace(sessionBody(1024, tc.v2), []byte("gpt-5.4"), []byte(tc.model), 1))
		req.Header.Set("Test-Classified-Model", tc.model)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, tc.want, w.Code)
	}
}
