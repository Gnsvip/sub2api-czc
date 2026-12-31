//go:build unit

package middleware

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type unexpectedCodexUpload struct{ t *testing.T }

func (u unexpectedCodexUpload) Read([]byte) (int, error) {
	u.t.Error("gateway read a body after a conclusive header decision")
	return 0, io.EOF
}

func TestCodexLongSessionReplayOversize(t *testing.T) {
	p := sessionPolicy("smart")
	var calls int
	r, _ := sessionRouter(t, p, 128<<20, func(c *gin.Context) { calls++; c.Status(204) })
	run := func(rq *http.Request, want int) {
		t.Helper()
		rq.Header.Set(recoveryGuard, "2")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, rq)
		require.Equal(t, want, w.Code, w.Body.String())
		if want == 413 {
			require.Equal(t, "false", w.Header().Get("X-Should-Retry"))
		}
	}
	q := func(v2 bool) *http.Request {
		req := codexUpload("/responses", sessionBody(4<<20, v2))
		req.Header.Set("Idempotency-Key", "one-operation")
		return req
	}
	run(q(false), 413)
	retry := q(false)
	retry.Header.Set("Expect", "100-continue")
	retry.Body = io.NopCloser(unexpectedCodexUpload{t})
	before := service.CodexLongSessionMetrics()["early_413"].(int64)
	run(retry, 413)
	require.Equal(t, before+1, service.CodexLongSessionMetrics()["early_413"])
	// Changed session, key, or compaction intent is independently classified.
	for h, value := range map[string]string{"Test-Key": "4", "Session_id": "other", "Idempotency-Key": "other", "X-Codex-Turn-Metadata": `{"request_kind":"compaction"}`} {
		req := q(true)
		req.Header.Set(h, value)
		run(req, 204)
	}
	req := q(true)
	req.URL.Path = "/v1/responses/compact"
	run(req, 204)
	for _, v2 := range []bool{false, true} {
		req = q(v2)
		req.Header.Del("Idempotency-Key")
		req.Header.Set("X-Client-Request-Id", "same-thread")
		if v2 {
			run(req, 204)
		} else {
			run(req, 413)
		}
	}
	require.Equal(t, 6, calls)
}

func TestCodexLongSessionConcurrentCompactions(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls int
	r, _ := sessionRouter(t, sessionPolicy("smart"), 256<<20, func(c *gin.Context) {
		calls++
		if calls == 1 {
			close(entered)
			<-release
		}
		c.Status(204)
	})
	data := sessionBody(4<<20, true)
	run := func(req *http.Request) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- run(codexUpload("/responses", data)) }()
	select {
	case <-entered:
	case w := <-done:
		t.Fatalf("first request %d", w.Code)
	}
	duplicate := run(codexUpload("/v1/responses", data))
	other := codexUpload("/responses", data)
	other.Header.Set("Test-Key", "4")
	independent := run(other)
	changed := run(codexUpload("/responses", bytes.Replace(data, []byte("continue"), []byte("new task"), 1)))
	close(release)
	require.Equal(t, 204, (<-done).Code)
	require.Equal(t, 409, duplicate.Code)
	require.Equal(t, "false", duplicate.Header().Get("X-Should-Retry"))
	require.Equal(t, 204, independent.Code)
	require.Equal(t, 204, changed.Code)
	// The fixture did not submit upstream. Its reservation must be gone.
	require.Equal(t, 204, run(codexUpload("/responses", data)).Code)
	require.Equal(t, 4, calls)
}

func TestCodexLongSessionEarlyAdmission(t *testing.T) {
	p := service.CodexLongSessionPolicy{Mode: "smart", StatsMiB: 10, SoftMiB: 60, HardMiB: 96, RecoveryMiB: 128, HistoryImagesEnabled: true, HistoryImagesMiB: 80}
	a := newCodexAdmission()
	a.canResize = func(context.Context, *int64) bool { return true }
	var budget int64 = 198
	a.autoBudgetMiB = func() int64 { return budget }
	key := &service.APIKey{ID: 3, UserID: 5, Group: &service.Group{ID: 1, Platform: service.PlatformOpenAI}}
	key.GroupID = &key.Group.ID
	router := gin.New()
	router.Use(RequestBodyLimit(256<<20, httputil.NewBodyMemoryBudget(512<<20)))
	router.POST("/responses", func(c *gin.Context) { a.http(c, key, p, true, false, "2", 256<<20) }, func(c *gin.Context) { t.Error("unexpected forwarding") })
	run := func(n int64, extra string, want int) {
		t.Helper()
		req := codexUpload("/responses", nil)
		req.ContentLength = n
		req.Header.Set("Expect", "100-continue")
		if extra != "" {
			req.Header.Set(extra, "protected")
		}
		req.Body = io.NopCloser(unexpectedCodexUpload{t})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, want, w.Code, w.Body.String())
		require.Zero(t, a.recovery)
	}
	before := service.CodexLongSessionMetrics()
	run(994*(1<<20)/10, "", 429)
	run((128<<20)+1, "Content-Digest", 413)
	run(257<<20, "", 413)
	after := service.CodexLongSessionMetrics()
	require.Equal(t, before["recovery_busy"].(int64)+1, after["recovery_busy"])
	require.Equal(t, before["early_413"].(int64)+2, after["early_413"])
	require.Equal(t, before["recovery_admitted"], after["recovery_admitted"])
}

// A slow upload on a resize-capable route must not consume the sole
// opportunity to recover another session. Supply a declared size but only
// the protected prefix; the model must never see the blocked request.
func TestCodexLongSessionProtectedPrefix(t *testing.T) {
	const rootProtected = `{"model":"gpt-5.4","previous_response_id":"prior","input":[`
	const itemProtected = `{"model":"gpt-5.4","input":[{"type":"compaction","encrypted_content":"fixture"},`
	const rootSafe = `{"model":"gpt-5.4","input":[{"type":"message","role":"user"},`
	for _, tc := range []struct {
		prefix    string
		protected bool
	}{
		{rootProtected, true},
		{itemProtected, true},
		{rootSafe, false},
		{`{"input":[{"type":"function_call_output","output":"encrypted_content`, false},
		{`{"input":[{"type":"message","content":[{"type":"input_text","text":"signature"}]}`, false},
	} {
		require.Equal(t, tc.protected, service.CodexHistoryPrefixProtected([]byte(tc.prefix)))
	}
	a := newCodexAdmission()
	a.autoBudgetMiB = func() int64 { return 512 }
	a.canResize = func(context.Context, *int64) bool { return true }
	p := service.CodexLongSessionPolicy{Mode: "smart", StatsMiB: 10, SoftMiB: 60, HardMiB: 96, RecoveryMiB: 128, HistoryImagesEnabled: true, HistoryImagesMiB: 80}
	key := &service.APIKey{ID: 3, UserID: 5, Group: &service.Group{ID: 1, Platform: service.PlatformOpenAI}}
	key.GroupID = &key.Group.ID
	router := gin.New()
	router.Use(RequestBodyLimit(256<<20, httputil.NewBodyMemoryBudget(512<<20)))
	router.POST("/responses", func(c *gin.Context) { a.http(c, key, p, true, false, "2", 256<<20) }, func(c *gin.Context) { t.Error("unexpected forwarding") })
	send := func(req *http.Request) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	slow := codexUpload("/responses", nil)
	rd, wr := io.Pipe()
	defer wr.Close()
	defer rd.Close()
	slow.ContentLength = 104207485
	slow.Body = rd
	slow.Header.Set("X-Codex-Turn-Metadata", `{"turn_id":"test","request_kind":"turn"}`)
	slow.Header.Set("Expect", "100-continue")
	before := service.CodexLongSessionMetrics()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- send(slow) }()
	_, err := wr.Write([]byte(itemProtected))
	require.NoError(t, err)
	a.mu.Lock()
	active := a.recovery.active
	a.mu.Unlock()
	require.Equal(t, 1, active)
	// Another upload is admitted in parallel, up to the dynamic total.
	second := a.tryRecovery(context.Background(), 128<<20)
	require.NotNil(t, second)
	second.release()
	_, err = wr.Write(bytes.Repeat([]byte(" "), (32<<10)-len(itemProtected)))
	require.NoError(t, err)
	select {
	case w := <-done:
		require.Equal(t, 413, w.Code)
		require.Equal(t, "false", w.Header().Get("X-Should-Retry"))
	case <-time.After(5 * time.Second):
		t.Fatal("protected ordinary turn waited for the rest of a slow body")
	}
	after := service.CodexLongSessionMetrics()
	require.Equal(t, before["early_413"].(int64)+1, after["early_413"])
	require.Equal(t, before["recovery_admitted"].(int64)+1, after["recovery_admitted"])
	require.Zero(t, a.recovery)
}

func TestCodexLongSessionDeclaredTurn(t *testing.T) {
	for _, tc := range []struct {
		meta     string
		ordinary bool
	}{
		{`{"turn_id":"a","request_kind":"turn"}`, true},
		{`{"turn_id":"a","request_kind":"compaction"}`, false},
		{`{"turn_id":"a","request_kind":"turn","request_kind":"compaction"}`, false},
		{`{"turn_id":"a","request_kind":"turn","compaction":{}}`, false},
		{`{"request_kind":"turn"}`, false},
		{`{}`, false},
	} {
		req := codexUpload("/responses", nil)
		req.Header.Set("X-Codex-Turn-Metadata", tc.meta)
		require.Equal(t, tc.ordinary, codexDeclaredOrdinaryTurn(req))
		req.Header.Add("X-Codex-Turn-Metadata", tc.meta)
		require.False(t, codexDeclaredOrdinaryTurn(req))
	}
}
