//go:build unit

package middleware

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"io"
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
func sessionRouter(t *testing.T, p service.CodexLongSessionPolicy, budget int64, next gin.HandlerFunc, checks ...func(context.Context, *int64) bool) (*gin.Engine, *service.SettingService) {
	t.Helper()
	svc := service.NewSettingService(&sessionSettingsRepo{}, &config.Config{})
	require.NoError(t, svc.SetCodexLongSession(context.Background(), service.CodexLongSessionSettings{Global: p, Groups: map[string]service.CodexLongSessionPolicy{}}))
	r := gin.New()
	r.Use(RequestBodyLimit(256<<20, httputil.NewBodyMemoryBudget(budget)))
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
	r.Use(CodexLongSession(svc, 256<<20, checks...), GroupModelAllowlist(), RejectConflictingRequestFields())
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
		req := codexUpload(path, body)
		if path == "/v1/responses/compact" {
			req.Header.Set("Session-Id", "second-session")
		}
		r.ServeHTTP(w, req)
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
	require.Equal(t, 200, code, "a separate recovery must make progress while the first is blocked")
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

func TestCodexLongSessionGuardCompatibility(t *testing.T) {
	p := service.CodexLongSessionPolicy{Mode: "smart", StatsMiB: 60, SoftMiB: 62, HardMiB: 96, RecoveryMiB: 128}
	r, _ := sessionRouter(t, p, 256<<20, func(c *gin.Context) {
		require.Empty(t, c.GetHeader(recoveryGuard))
		c.Status(204)
	})
	data := sessionBody(50<<20+1, false)
	for _, tc := range []struct {
		guard string
		other bool
		code  int
	}{
		{"1", false, 413}, {"2", false, 204}, {"2", true, 413}, {"unknown", false, 413},
	} {
		req := codexUpload("/responses", data)
		req.Header.Set(recoveryGuard, tc.guard)
		if tc.other {
			req.Header.Set("Test-Other", "1")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, tc.code, w.Code)
	}
	// A new group policy cannot expand a legacy proxy's recovery limit.
	// Known-length requests must be rejected before attempting to parse JSON.
	for _, markers := range [][]string{{"1"}, {"unknown"}, {"2", "1"}} {
		req := codexUpload("/responses/compact", sessionBody(1024, false))
		req.ContentLength = (96 << 20) + 1
		for _, value := range markers {
			req.Header.Add(recoveryGuard, value)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, 413, w.Code)
		require.Equal(t, "false", w.Header().Get("X-Should-Retry"))
	}
}

func TestCodexLongSessionForwardBudget(t *testing.T) {
	p := service.CodexLongSessionPolicy{Mode: "smart", StatsMiB: 10, SoftMiB: 11, HardMiB: 12, RecoveryMiB: 96, ForwardBudgetMiB: 32}
	called := make(chan struct{})
	done := make(chan struct{})
	var count atomic.Int32
	r, _ := sessionRouter(t, p, 128<<20, func(c *gin.Context) {
		if count.Add(1) == 1 {
			close(called)
			<-done
		}
		c.Status(204)
	})
	send := func(route string, n int) *httptest.ResponseRecorder {
		req := codexUpload(route, sessionBody(n, false))
		req.Header.Set(recoveryGuard, "2")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	first := make(chan int, 1)
	go func() { first <- send("/responses", 8<<20).Code }()
	select {
	case <-called:
	case status := <-first:
		t.Fatalf("initial response %d", status)
	}
	busy := send("/v1/responses", 8<<20)
	small := send("/v1/responses", 8<<20-1)
	oversize := send("/responses", 12<<20+1)
	close(done)
	require.Equal(t, 204, <-first)
	require.Equal(t, 503, busy.Code)
	require.Equal(t, "1", busy.Header().Get("Retry-After"))
	require.Contains(t, busy.Body.String(), "responses_forward_busy")
	require.Equal(t, 204, small.Code)
	require.Equal(t, 413, oversize.Code)
	require.Empty(t, oversize.Header().Get("Retry-After"))
	require.Equal(t, 204, send("/v1/responses", 8<<20).Code)
	big := send("/responses", 8<<20+1)
	require.Equal(t, 413, big.Code)
	require.Equal(t, "false", big.Header().Get("X-Should-Retry"))
	require.Contains(t, big.Body.String(), "responses_forward_too_large")
	require.Equal(t, int32(3), count.Load())
}

func codexHistoryFixturePNG(t *testing.T, side int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, side, side))
	var seed uint32 = 19
	for i := range img.Pix {
		seed = seed*1664525 + 1013904223
		img.Pix[i] = byte(seed >> 24)
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, img))
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

func TestCodexLongSessionGuardedHistoryImages(t *testing.T) {
	data := []byte(fmt.Sprintf(`{"model":"gpt-5.4","stream":true,"input":[{"role":"user","content":"look"},
       {"type":"function_call","name":"test","call_id":"A","arguments":"{}"},
       {"type":"function_call_output","call_id":"A","output":[{"type":"input_image","image_url":"data:image/png;base64,%s"}]},
       {"type":"function_call","name":"test","call_id":"B","arguments":"{}"},
       {"type":"function_call_output","call_id":"B","output":[{"type":"input_image","image_url":"data:image/png;base64,dGVzdA=="}]},
       {"role":"user","content":"now"}]}`, codexHistoryFixturePNG(t, 1024)))
	p := sessionPolicy("smart")
	p.HistoryImagesEnabled, p.HistoryImagesMiB = true, 2
	require.Greater(t, len(data), 3<<20)
	var calls int
	allow := true
	r, _ := sessionRouter(t, p, 256<<20, func(c *gin.Context) {
		calls++
		projected, err := io.ReadAll(c.Request.Body)
		require.NoError(t, err)
		require.True(t, bytes.Equal(data, CodexOriginalForReview(c)))
		require.Less(t, len(projected), 3<<20)
		require.Equal(t, int64(len(projected)), c.Request.ContentLength)
		require.True(t, bytes.Contains(projected, []byte("base64,dGVzdA==")))
		c.Status(204)
	}, func(context.Context, *int64) bool { return allow })
	run := func(guard string, signed bool, want int) {
		req := codexUpload("/responses", data)
		req.Header.Set(recoveryGuard, guard)
		req.Header.Set("X-Codex-Turn-Metadata", `{"request_kind":"turn","turn_id":"history"}`)
		if signed {
			req.Header.Set("Content-Digest", "test")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, want, w.Code, w.Body.String())
		if want == 204 {
			require.Equal(t, "reduced", w.Header().Get("X-Sub2api-History-Images"))
		}
	}
	run("1", false, 413)
	run("2", true, 413)
	run("2", false, 204)
	allow = false
	run("2", false, 413)
	require.Equal(t, 1, calls)

	// The same older tool screenshot pushes both original inputs over 8 MiB.
	// After resizing, only the second one still exceeds the forwarding quota.
	p.HardMiB, p.RecoveryMiB, p.ForwardBudgetMiB = 12, 16, 32
	var received int
	r, _ = sessionRouter(t, p, 128<<20, func(c *gin.Context) {
		received++
		require.Greater(t, len(CodexOriginalForReview(c)), 8<<20)
		require.Less(t, c.Request.ContentLength, int64(8<<20))
		c.Status(http.StatusOK)
	}, func(context.Context, *int64) bool { return true })
	for _, tc := range []struct{ padding, status int }{{5, 200}, {7, 413}} {
		payload := bytes.Replace(data, []byte(`"now"`), []byte(`"`+strings.Repeat("x", tc.padding<<20)+`"`), 1)
		req := codexUpload("/v1/responses", payload)
		req.ContentLength = -1
		req.Header.Set(recoveryGuard, "2")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, "reduced", w.Header().Get("X-Sub2api-History-Images"))
		require.Equal(t, tc.status, w.Code, w.Body.String())
		if w.Code == 413 {
			require.Contains(t, w.Body.String(), "responses_forward_too_large")
			require.Equal(t, "false", w.Header().Get("X-Should-Retry"))
		}
	}
	require.Equal(t, 1, received)
}
