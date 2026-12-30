//go:build unit && linux

package middleware

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sync/atomic"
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

// Exercise both ingress chains together. Each proxy consumes the actual
// location snippet. Authentication and the final model are fixtures, and
// the relay intentionally forwards the full decoded JSON at the same URI.
func TestCodexLongSessionTwoProxies(t *testing.T) {
	if os.Getenv("CODEX_TEST_NGINX") != "1" {
		t.Skip("requires nginx on a Linux runner")
	}
	dir := t.TempDir()
	dial := func(name string) *http.Client {
		tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(dir, name))
		}}
		t.Cleanup(tr.CloseIdleConnections)
		return &http.Client{Transport: tr, Timeout: 30 * time.Second}
	}
	client, relay := dial("edge"), dial("inner")
	policy := service.CodexLongSessionPolicy{Mode: "smart", StatsMiB: 10, SoftMiB: 20, HardMiB: 50, RecoveryMiB: 96}
	var hops, calls atomic.Int32
	model, innerSettings := sessionRouter(t, policy, 512<<20, func(c *gin.Context) {
		calls.Add(1)
		hash := sha256.New()
		if _, err := io.Copy(hash, c.Request.Body); err != nil {
			c.Status(500)
			return
		}
		c.Data(http.StatusOK, "text/plain", []byte(fmt.Sprintf("%x", hash.Sum(nil))))
	})
	edge, edgeSettings := sessionRouter(t, policy, 512<<20, func(c *gin.Context) {
		hops.Add(1)
		req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, "http://localhost"+c.Request.URL.Path, c.Request.Body)
		if err != nil {
			c.Status(500)
			return
		}
		req.ContentLength = c.Request.ContentLength
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", c.Request.UserAgent())
		req.Header.Set(recoveryGuard, "0")
		res, err := relay.Do(req)
		if err != nil {
			c.Status(502)
			return
		}
		defer res.Body.Close()
		c.Status(res.StatusCode)
		_, _ = io.Copy(c.Writer, res.Body)
	})
	innerServer := httptest.NewServer(httputil.WithBodyReadTimeout(http.MaxBytesHandler(model, 128<<20), 15*time.Second))
	defer innerServer.Close()
	edgeServer := httptest.NewServer(httputil.WithBodyReadTimeout(http.MaxBytesHandler(edge, 128<<20), 15*time.Second))
	defer edgeServer.Close()
	snippet, err := filepath.Abs("../../../../deploy/nginx/codex-long-session-guard-v2.conf")
	require.NoError(t, err)
	config := fmt.Sprintf(`pid %s/pid;
error_log stderr error;
events {}
http {
    access_log off;
    client_body_temp_path %s/body;
    client_max_body_size 50m;
    proxy_next_upstream off;
`, dir, dir)
	for _, site := range []struct{ socket, upstream string }{{"edge", edgeServer.URL}, {"inner", innerServer.URL}} {
		config += fmt.Sprintf(`    server {
        listen unix:%s/%s;
        location = /v1/responses { include "%s"; proxy_pass %s; }
        location = /v1/responses/compact { include "%s"; proxy_pass %s; }
    }
`, dir, site.socket, snippet, site.upstream, snippet, site.upstream)
	}
	path := filepath.Join(dir, "nginx.conf")
	require.NoError(t, os.WriteFile(path, []byte(config+"}\n"), 0600))
	cmd := exec.Command("nginx", "-p", dir, "-c", path, "-g", "daemon off; master_process off;")
	cmd.Stderr = os.Stderr
	require.NoError(t, cmd.Start())
	defer func() { _ = cmd.Process.Signal(syscall.SIGTERM); _ = cmd.Wait() }()
	require.Eventually(t, func() bool {
		conn, err := net.DialTimeout("unix", filepath.Join(dir, "edge"), 100*time.Millisecond)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}, 4*time.Second, 20*time.Millisecond)
	set := func(s *service.SettingService, mode string) {
		p := policy
		if mode == "smart72" {
			p.Mode, p.HardMiB, p.ForwardBudgetMiB = "smart", 72, 512
		} else {
			p.Mode = mode
		}
		require.NoError(t, s.SetCodexLongSession(context.Background(), service.CodexLongSessionSettings{Global: p, Groups: map[string]service.CodexLongSessionPolicy{}}))
	}
	for _, tc := range []struct {
		outer, inner, kind string
		size, status       int
		hops, calls        int32
	}{
		{"off", "smart", "compact", 60, 413, 0, 0},
		{"observe", "smart", "v2", 60, 413, 0, 0},
		{"smart", "off", "v2", 60, 413, 1, 0},
		{"smart", "observe", "compact", 60, 413, 1, 0},
		{"smart", "smart", "turn", 50, 200, 1, 1},
		{"smart", "smart", "turn", 60, 413, 0, 0},
		{"smart72", "smart72", "turn", 60, 200, 1, 1},
		{"smart72", "smart72", "turn", 72, 200, 1, 1},
		{"smart72", "smart", "turn", 60, 413, 1, 0},
		{"smart72", "smart72", "turn", 73, 413, 0, 0},
		{"smart72", "smart72", "v2", 96, 200, 1, 1},
		{"smart72", "smart72", "v2", 97, 413, 0, 0},
		{"smart", "smart", "compact", 90, 200, 1, 1},
		{"smart", "smart", "v2", 90, 200, 1, 1},
	} {
		set(edgeSettings, tc.outer)
		set(innerSettings, tc.inner)
		uri := "/v1/responses"
		if tc.kind == "compact" {
			uri += "/compact"
		}
		body := sessionBody(tc.size<<20, tc.kind == "v2")
		expected := fmt.Sprintf("%x", sha256.Sum256(body))
		req, err := http.NewRequest(http.MethodPost, "http://localhost"+uri, bytes.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("User-Agent", "codex_cli_rs/0.179.0")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(recoveryGuard, "0")
		beforeHops, beforeCalls := hops.Load(), calls.Load()
		start := time.Now()
		resp, err := client.Do(req)
		require.NoError(t, err)
		data, err := io.ReadAll(io.LimitReader(resp.Body, 1024))
		_ = resp.Body.Close()
		require.NoError(t, err)
		h, c := hops.Load()-beforeHops, calls.Load()-beforeCalls
		t.Logf("two proxies edge=%s inner=%s kind=%s MiB=%d status=%d relay=%d mock=%d loopback_ms=%.2f", tc.outer, tc.inner, tc.kind, tc.size, resp.StatusCode, h, c, float64(time.Since(start))/1e6)
		require.Equal(t, tc.status, resp.StatusCode)
		require.Equal(t, tc.hops, h)
		require.Equal(t, tc.calls, c)
		if tc.calls == 1 {
			require.Equal(t, expected, string(data), "content changed across the two hops")
		}
	}
}

// Alternate modes to reduce warm-up bias. Measure only middleware plus an
// in-memory response, with the same guard header and prepared input per size.
func TestCodexLongSessionSmallRequests(t *testing.T) {
	for _, size := range []int{1024, 128 << 10} {
		body := sessionBody(size, false)
		var routes [2]*gin.Engine
		var samples [2][]time.Duration
		for i, mode := range []string{"off", "smart"} {
			routes[i], _ = sessionRouter(t, service.CodexLongSessionPolicy{Mode: mode, StatsMiB: 10, SoftMiB: 20, HardMiB: 50, RecoveryMiB: 96}, 128<<20, func(c *gin.Context) {
				b, err := httputil.ReadLenientJSONRequestBodyWithPrealloc(c.Request, 128<<20)
				if err != nil || !bytes.Equal(b, body) {
					c.Status(500)
					return
				}
				// Reuse the already classified model just as Responses does.
				ActivateSmallCodexTurn(c, "gpt-5.4")
				if service.CodexLongSessionActive(c.Request.Context()) != (mode == "smart") {
					c.Status(500)
					return
				}
				c.Data(200, "text/plain", []byte("OK"))
			})
		}
		for n := 0; n < 550; n++ {
			for j := 0; j < 2; j++ {
				i := (n + j) % 2
				w := httptest.NewRecorder()
				req := codexUpload("/v1/responses", body)
				req.Header.Set(recoveryGuard, "1")
				start := time.Now()
				routes[i].ServeHTTP(w, req)
				d := time.Since(start)
				require.Equal(t, 200, w.Code)
				if n >= 50 {
					samples[i] = append(samples[i], d)
				}
			}
		}
		for i, mode := range []string{"off", "smart"} {
			s := samples[i]
			slices.Sort(s)
			t.Logf("small requests bytes=%d mode=%s n=%d p50_us=%.2f p95_us=%.2f", size, mode, len(s), float64(s[249])/1e3, float64(s[474])/1e3)
		}
	}
}

// Use a fixed copy of a high-entropy screenshot at multiple distinct tool calls.
// The client does not discard old images. Only the forwarded copy may shrink.
func TestCodexLongSessionHistoryImagesFullSize(t *testing.T) {
	if os.Getenv("CODEX_TEST_NGINX") != "1" {
		t.Skip("large payloads run with the Linux ingress matrix")
	}
	encoded := codexHistoryFixturePNG(t, 1640)
	p := service.CodexLongSessionPolicy{Mode: "smart", StatsMiB: 10, SoftMiB: 30, HardMiB: 72, RecoveryMiB: 96,
		HistoryImagesEnabled: true, HistoryImagesMiB: 40, ForwardBudgetMiB: 512}
	seen := 0
	r, _ := sessionRouter(t, p, 768<<20, func(c *gin.Context) {
		seen++
		original := CodexOriginalForReview(c)
		payload, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
		require.NoError(t, err)
		require.NotEmpty(t, len(original))
		require.Less(t, len(payload), len(original))
		require.LessOrEqual(t, len(payload), 72<<20)
		require.Equal(t, bytes.Count(original, []byte("data:image/png;base64,")), bytes.Count(payload, []byte("data:image/png;base64,")))
		// Latest tool screenshot and the final user's copy are protected.
		require.GreaterOrEqual(t, bytes.Count(payload, []byte(encoded)), 2)
		t.Logf("history image matrix raw=%d forwarded=%d saved=%d", len(original), len(payload), len(original)-len(payload))
		c.Status(http.StatusOK)
	}, func(context.Context, *int64) bool { return true })
	for _, size := range []int{40, 90, 128} {
		target := size << 20
		var b bytes.Buffer
		b.Grow(target)
		b.WriteString(`{"model":"gpt-5.4","stream":true,"input":[{"role":"user","content":"capture"},`)
		for i := 0; b.Len()+2*len(encoded)+1024 < target; i++ {
			fmt.Fprintf(&b, `{"type":"function_call","name":"snap","call_id":"step%d","arguments":"{}"},{"type":"function_call_output","call_id":"step%d","output":[{"type":"input_image","image_url":"data:image/png;base64,%s"}]},`, i, i, encoded)
		}
		fmt.Fprintf(&b, `{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,%s"},{"type":"input_text","text":"`, encoded)
		const suffix = `"}]}]}`
		b.Write(bytes.Repeat([]byte("x"), target-b.Len()-len(suffix)))
		b.WriteString(suffix)
		req := codexUpload("/v1/responses", b.Bytes())
		req.Header.Set(recoveryGuard, "2")
		if size == 90 {
			req.ContentLength = -1
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, 200, w.Code, w.Body.String())
		require.Equal(t, "reduced", w.Header().Get("X-Sub2api-History-Images"))
	}
	req := codexUpload("/v1/responses", []byte("{}"))
	req.ContentLength = 128<<20 + 1
	req.Header.Set(recoveryGuard, "2")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, 413, w.Code)
	require.Equal(t, 3, seen)
}
