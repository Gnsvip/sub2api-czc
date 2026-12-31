//go:build unit && linux

package middleware

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// A real app-server talks through two Nginx hops and the production ingress
// middleware. Authentication, model selection, billing and SSE are fixtures.
// A response counts only if the client can use the opaque item on a new turn.
func TestCodexLongSessionRealClient(t *testing.T) {
	if os.Getenv("CODEX_REAL_CLIENT") != "1" {
		t.Skip("requires Linux, Nginx and the pinned Codex CLI")
	}
	dir := t.TempDir()
	var listeners []net.Listener
	port := func() int {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		require.NoError(t, err)
		listeners = append(listeners, l)
		return l.Addr().(*net.TCPAddr).Port
	}
	legacy, guarded, inner, model := port(), port(), port(), port()
	guardedV2, innerV2 := port(), port()
	for _, l := range listeners {
		require.NoError(t, l.Close())
	}
	addr := func(port int) string { return fmt.Sprintf("http://127.0.0.1:%d", port) }
	policy := service.CodexLongSessionPolicy{Mode: "smart", StatsMiB: 10, SoftMiB: 20, HardMiB: 50, RecoveryMiB: 96}
	var edgeCalls, innerCalls atomic.Int32
	gateway := func(to int, counter *atomic.Int32, policy service.CodexLongSessionPolicy) *httptest.Server {
		target, err := url.Parse(addr(to))
		require.NoError(t, err)
		proxy := httputil.NewSingleHostReverseProxy(target)
		r, _ := sessionRouter(t, policy, 512<<20, func(c *gin.Context) {
			if c.GetHeader("Authorization") != "Bearer sk-loopback-only" || c.Request.ContentLength <= 0 {
				c.AbortWithStatus(403)
				return
			}
			counter.Add(1)
			proxy.ServeHTTP(c.Writer, c.Request)
		})
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if to == innerV2 {
				// Observe the real client before admission, even on a rejected
				// turn. Never print identifiers, header values or payloads.
				var meta map[string]json.RawMessage
				_ = json.Unmarshal([]byte(req.Header.Get("X-Codex-Turn-Metadata")), &meta)
				_, kind := meta["request_kind"]
				_, turn := meta["turn_id"]
				t.Logf("guard2 bytes=%d idempotency=%t client_request_id=%t request_kind=%t ordinary_kind=%t compact_kind=%t turn_id=%t turn_state=%t",
					req.ContentLength, req.Header.Get("Idempotency-Key") != "", req.Header.Get("X-Client-Request-Id") != "",
					kind, string(meta["request_kind"]) == `"turn"`, string(meta["request_kind"]) == `"compaction"`, turn, req.Header.Get("X-Codex-Turn-State") != "")
			}
			r.ServeHTTP(w, req)
		}))
		t.Cleanup(s.Close)
		return s
	}
	edge, upstream := gateway(inner, &edgeCalls, policy), gateway(model, &innerCalls, policy)
	// Isolate recovery from optional lossy screenshot reduction. The V2
	// compaction must deliver the original image digests and paired calls.
	large := codexLargeSessionTestPolicy()
	large.HistoryImagesEnabled = false
	edgeV2, upstreamV2 := gateway(innerV2, &edgeCalls, large), gateway(model, &innerCalls, large)
	snippet, err := filepath.Abs("../../../../deploy/nginx/codex-long-session-recovery.conf")
	require.NoError(t, err)
	snippetV2, err := filepath.Abs("../../../../deploy/nginx/codex-long-session-guard-v2.conf")
	require.NoError(t, err)
	config := fmt.Sprintf(`pid %s/pid;
error_log stderr error;
events {}
http {
log_format size '$server_port $uri $status bytes=$http_content_length forwarded=$upstream_status';
access_log %s/requests.log size;
underscores_in_headers on;
client_body_temp_path %s/body;
client_max_body_size 50m;
proxy_next_upstream off;
proxy_buffering off;
proxy_http_version 1.1;
server { listen 127.0.0.1:%d; location / { proxy_pass %s; } }
`, dir, dir, dir, legacy, edge.URL)
	for _, s := range []struct {
		port            int
		target, snippet string
	}{
		{guarded, edge.URL, snippet}, {inner, upstream.URL, snippet},
		{guardedV2, edgeV2.URL, snippetV2}, {innerV2, upstreamV2.URL, snippetV2},
	} {
		config += fmt.Sprintf("server { listen 127.0.0.1:%d;\n", s.port)
		if s.snippet == snippetV2 {
			config += "proxy_request_buffering off;\n"
		}
		for _, path := range []string{"/responses", "/v1/responses", "/responses/compact", "/v1/responses/compact"} {
			config += fmt.Sprintf("location = %s { include %s; proxy_pass %s; }\n", path, s.snippet, s.target)
		}
		config += "}\n"
	}
	path := filepath.Join(dir, "nginx.conf")
	require.NoError(t, os.WriteFile(path, []byte(config+"}\n"), 0600))
	nginx := exec.Command("nginx", "-p", dir, "-c", path, "-g", "daemon off; master_process off;")
	nginx.Stderr = os.Stderr
	require.NoError(t, nginx.Start())
	defer func() { _ = nginx.Process.Signal(syscall.SIGTERM); _ = nginx.Wait() }()
	require.Eventually(t, func() bool {
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", guarded), time.Second)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}, 5*time.Second, 50*time.Millisecond)
	args := []string{"../../../../tools/codex_recovery_client.py", "--legacy", addr(legacy),
		"--guarded", addr(guarded), "--guarded-v2", addr(guardedV2),
		"--upstream-port", fmt.Sprint(model), "--ingress-log", filepath.Join(dir, "requests.log")}
	if template := os.Getenv("CODEX_CC_TEST_CONFIG"); template != "" {
		args = append(args, "--config", template)
	}
	before := service.CodexLongSessionMetrics()["early_413"].(int64)
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "python3", args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.WaitDelay = 3 * time.Second
	err = cmd.Run()
	raw, readErr := os.ReadFile(filepath.Join(dir, "requests.log"))
	t.Logf("edge=%d inner=%d nginx:\n%s", edgeCalls.Load(), innerCalls.Load(), raw)
	require.NoError(t, err)
	require.NoError(t, readErr)
	require.GreaterOrEqual(t, strings.Count(string(raw), " 413 "), 2)
	require.Greater(t, service.CodexLongSessionMetrics()["early_413"].(int64), before, "99 MiB ordinary turn was not stopped at admission")
	probeSlowCodexTurn(t, guardedV2)
	require.EqualValues(t, 12, edgeCalls.Load())
	require.EqualValues(t, 12, innerCalls.Load())
}

// Do not finish the advertised upload. Nginx must return the gateway's
// decision without first buffering 99.4 MiB or reaching the model.
func probeSlowCodexTurn(t *testing.T, port int) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 2*time.Second)
	require.NoError(t, err)
	defer conn.Close()
	require.NoError(t, conn.SetDeadline(time.Now().Add(9*time.Second)))
	start := time.Now()
	const advertised = 104207485
	_, err = fmt.Fprintf(conn, "POST /v1/responses HTTP/1.1\r\nHost: localhost\r\nContent-Type: application/json\r\nUser-Agent: codex_cli_rs/0.179.0\r\nAuthorization: Bearer sk-loopback-only\r\nX-Codex-Turn-Metadata: {\"turn_id\":\"slow-test\",\"request_kind\":\"turn\"}\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", advertised, strings.Repeat(" ", 64<<10))
	require.NoError(t, err)
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, http.StatusRequestEntityTooLarge, res.StatusCode)
	require.Equal(t, "false", res.Header.Get("X-Should-Retry"))
	t.Logf("early decision: announced=%d sent=65536 status=%d elapsed_ms=%d", advertised, res.StatusCode, time.Since(start).Milliseconds())
}
