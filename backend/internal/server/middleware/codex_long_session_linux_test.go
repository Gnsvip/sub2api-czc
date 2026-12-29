//go:build unit && linux

package middleware

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Synthetic, local admission only. No inference, cache hits, upstream cost or
// network latency can be inferred from the delay to the mock first event.
func TestCodexLongSessionMatrix(t *testing.T) {
	if testing.Short() {
		t.Skip("full-size ingress fixtures")
	}
	cpu := func() int64 {
		var u syscall.Rusage
		require.NoError(t, syscall.Getrusage(syscall.RUSAGE_SELF, &u))
		return u.Utime.Nano() + u.Stime.Nano()
	}
	var expected []byte
	calls := 0
	sink := func(c *gin.Context) {
		body, err := httputil.ReadLenientJSONRequestBodyWithPrealloc(c.Request, 128<<20)
		require.NoError(t, err)
		require.True(t, bytes.Equal(body, expected), "history or tool bytes changed")
		calls++
		c.Data(http.StatusOK, "text/event-stream", []byte("data: {\"type\":\"response.output_text.delta\",\"delta\":\"OK\"}\n\n"))
	}
	for _, mode := range []string{"off", "smart"} {
		policy := service.CodexLongSessionPolicy{Mode: mode, StatsMiB: 10, SoftMiB: 20, HardMiB: 50, RecoveryMiB: 96}
		r, _ := sessionRouter(t, policy, 512<<20, sink)
		for _, size := range []int{5, 10, 20, 30, 50, 60, 90, 96} {
			for _, kind := range []string{"turn", "compact", "v2"} {
				expected = sessionBody(size<<20, kind == "v2")
				path := "/v1/responses"
				if kind == "compact" {
					path += "/compact"
				}
				req := codexUpload(path, expected)
				req.Header.Set(recoveryGuard, "1")
				// Keep the old reverse proxy ceiling in the baseline. An outer
				// rejection has no Sub2API CPU, so no performance sample is emitted.
				if mode == "off" && size > 50 {
					t.Logf("MiB matrix mode=off size=%d kind=%s proxy_limit=50 forward=0", size, kind)
					continue
				}
				w := httptest.NewRecorder()
				runtime.GC()
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				prev, c0, start := calls, cpu(), time.Now()
				r.ServeHTTP(w, req)
				elapsed, cost := time.Since(start), cpu()-c0
				runtime.ReadMemStats(&after)
				want := 200
				if size > 50 && kind == "turn" {
					want = 413
				}
				require.Equal(t, want, w.Code, w.Body.String())
				if want == 200 {
					require.Equal(t, prev+1, calls)
				} else {
					require.Equal(t, prev, calls)
				}
				t.Logf("MiB matrix mode=%s size=%d kind=%s status=%d forward=%d mock_response_ms=%.2f cpu_ms=%.2f allocated_mib=%.2f", mode, size, kind, w.Code, calls-prev, float64(elapsed)/1e6, float64(cost)/1e6, float64(after.TotalAlloc-before.TotalAlloc)/(1<<20))
			}
		}
	}
	// Boundary plus one must never reach the mock, even with a V2-looking header.
	for _, n := range []int{(50 << 20) + 1, (96 << 20) + 1} {
		p := service.CodexLongSessionPolicy{Mode: "smart", StatsMiB: 10, SoftMiB: 20, HardMiB: 50, RecoveryMiB: 96}
		r, _ := sessionRouter(t, p, 512<<20, func(*gin.Context) { t.Fatal("oversize forwarded") })
		req := codexUpload("/v1/responses", sessionBody(n, n > 96<<20))
		req.Header.Set(recoveryGuard, "1")
		req.Header.Set("X-Codex-Beta-Features", "remote_compaction_v2")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, 413, w.Code)
	}
	// A 90 MiB decoded recovery must be accepted on the protected HTTP path.
	expected = sessionBody(90<<20, true)
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	_, err := z.Write(expected)
	require.NoError(t, err)
	require.NoError(t, z.Close())
	r, _ := sessionRouter(t, service.CodexLongSessionPolicy{Mode: "smart", StatsMiB: 10, SoftMiB: 20, HardMiB: 50, RecoveryMiB: 96}, 512<<20, sink)
	req := codexUpload("/responses", buf.Bytes())
	req.Header.Set("Content-Encoding", "gzip")
	req.ContentLength = -1
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, 200, w.Code, w.Body.String())
}
