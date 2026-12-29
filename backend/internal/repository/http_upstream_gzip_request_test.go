package repository

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"image"
	"image/png"
	"io"
	randv2 "math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

func newGzipTestService(hosts ...string) *httpUpstreamService {
	return &httpUpstreamService{cfg: &config.Config{Gateway: config.GatewayConfig{UpstreamGzipRequestHosts: hosts}}}
}

func newGzipJSONRequest(t *testing.T, host, body string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, "https://"+host+"/v1/chat/completions", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	return req
}

func gzipRepeatableJSON() string {
	return `{"model":"glm-5.3","messages":[` +
		strings.Repeat(`{"role":"user","content":"the quick brown fox jumps over the lazy dog"},`, 800) +
		`{"role":"user","content":"end"}]}`
}

func gunzipTestBody(t *testing.T, rc io.ReadCloser) string {
	t.Helper()
	defer func() { _ = rc.Close() }()
	gz, err := gzip.NewReader(rc)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = gz.Close() }()
	decoded, err := io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	return string(decoded)
}

func TestGzipUpstreamRequestBodyCompresses(t *testing.T) {
	svc := newGzipTestService("opencode.ai")
	body := gzipRepeatableJSON()
	req := newGzipJSONRequest(t, "opencode.ai", body)

	out := svc.gzipUpstreamRequestBody(req)
	if out == req {
		t.Fatal("expected the request to be compressed")
	}
	if got := out.Header.Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", got)
	}
	if out.ContentLength <= 0 || out.ContentLength >= req.ContentLength {
		t.Fatalf("ContentLength = %d, want smaller than %d", out.ContentLength, req.ContentLength)
	}
	if got := gunzipTestBody(t, out.Body); got != body {
		t.Fatal("decoded body does not match the original")
	}

	replay, err := out.GetBody()
	if err != nil {
		t.Fatal(err)
	}
	if got := gunzipTestBody(t, replay); got != body {
		t.Fatal("GetBody does not replay the original JSON")
	}
}

func TestGzipUpstreamRequestBodySkips(t *testing.T) {
	bigBody := gzipRepeatableJSON()
	tests := []struct {
		name string
		req  func(t *testing.T) *http.Request
		svc  *httpUpstreamService
	}{
		{
			name: "small body",
			svc:  newGzipTestService("opencode.ai"),
			req: func(t *testing.T) *http.Request {
				return newGzipJSONRequest(t, "opencode.ai", `{"a":1}`)
			},
		},
		{
			name: "host not allowlisted",
			svc:  newGzipTestService("example.com"),
			req: func(t *testing.T) *http.Request {
				return newGzipJSONRequest(t, "opencode.ai", bigBody)
			},
		},
		{
			name: "non json content type",
			svc:  newGzipTestService("opencode.ai"),
			req: func(t *testing.T) *http.Request {
				req := newGzipJSONRequest(t, "opencode.ai", bigBody)
				req.Header.Set("Content-Type", "text/plain")
				return req
			},
		},
		{
			name: "already encoded",
			svc:  newGzipTestService("opencode.ai"),
			req: func(t *testing.T) *http.Request {
				req := newGzipJSONRequest(t, "opencode.ai", bigBody)
				req.Header.Set("Content-Encoding", "br")
				return req
			},
		},
		{
			name: "signed body",
			svc:  newGzipTestService("opencode.ai"),
			req: func(t *testing.T) *http.Request {
				req := newGzipJSONRequest(t, "opencode.ai", bigBody)
				req.Header.Set("Digest", "sha-256=:abc:")
				return req
			},
		},
		{
			name: "incompressible",
			svc:  newGzipTestService("opencode.ai"),
			req: func(t *testing.T) *http.Request {
				raw := make([]byte, 64<<10)
				if _, err := rand.Read(raw); err != nil {
					t.Fatal(err)
				}
				return newGzipJSONRequest(t, "opencode.ai", string(raw))
			},
		},
		{
			name: "stale content length",
			svc:  newGzipTestService("opencode.ai"),
			req: func(t *testing.T) *http.Request {
				req := newGzipJSONRequest(t, "opencode.ai", bigBody)
				req.ContentLength = int64(len(bigBody)) - 10
				return req
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := tt.req(t)
			if out := tt.svc.gzipUpstreamRequestBody(req); out != req {
				t.Fatalf("%s: request should not be compressed", tt.name)
			}
		})
	}
}

func TestUpstreamGzipHostAllowed(t *testing.T) {
	patterns := []string{"opencode.ai", " *.Example.com ", "*.opencode.ai"}
	tests := []struct {
		host string
		want bool
	}{
		{"opencode.ai", true},
		{"OpenCode.AI", true},
		{"api.opencode.ai", true},
		{"example.com", false}, // wildcard requires a subdomain
		{"sub.example.com", true},
		{"badexample.com", false},
		{"other.ai", false},
	}
	for _, tt := range tests {
		if got := upstreamGzipHostAllowed(tt.host, patterns); got != tt.want {
			t.Errorf("upstreamGzipHostAllowed(%q) = %v, want %v", tt.host, got, tt.want)
		}
	}
}

func codexLongSessionRequestJSON() string {
	return `{"model":"gpt-5.4","input":[{"type":"message","role":"user","content":"` +
		strings.Repeat("Synthetic long conversation. ", 1800) + `"}],"stream":true}`
}

func TestCodexLongSessionCompressionHTTP415(t *testing.T) {
	body := codexLongSessionRequestJSON()
	observed := make(chan []byte, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		observed <- data
		w.Header().Set("X-Received-Encoding", r.Header.Get("Content-Encoding"))
		if r.Header.Get("Content-Encoding") == "gzip" {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			_, _ = io.WriteString(w, "rejected")
		}
	}))
	t.Cleanup(server.Close)
	svc := newGzipTestService("127.0.0.1")
	metrics := service.CodexLongSessionMetrics()
	var sent int64
	for _, tc := range []struct {
		id         int64
		mode, want string
		status     int
	}{
		{41, "gzip", "gzip", 415},
		{41, "gzip", "", 200}, // cooldown overrides the legacy gzip allowlist
		{42, "gzip", "gzip", 415},
		{41, "zstd", "zstd", 200},
		{41, "identity", "", 200},
		{41, "", "gzip", 415}, // inherit leaves the allowlist intact
	} {
		ctx := service.WithCodexLongSession(context.Background(), service.CodexLongSessionPolicy{Mode: "smart"})
		ctx = service.WithCodexHTTPState(ctx, false, false)
		ctx = service.WithCodexHTTPTransfer(ctx, service.CodexHTTPTransfer{
			AccountID: tc.id, Encoding: tc.mode, OriginalBytes: int64(len(body)),
		})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/v1/responses", strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		client := svc.httpClientWithRequestCompression(server.Client(), req)
		resp, err := client.Do(req)
		require.NoError(t, err)
		reply, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, tc.status, resp.StatusCode)
		if tc.status == http.StatusUnsupportedMediaType {
			require.Equal(t, "rejected", string(reply))
		}
		require.Equal(t, tc.want, resp.Header.Get("X-Received-Encoding"))
		require.Len(t, observed, 1, "no transparent replay")
		raw := <-observed
		sent += int64(len(raw))
		switch tc.want {
		case "gzip":
			require.Equal(t, body, gunzipTestBody(t, io.NopCloser(bytes.NewReader(raw))))
		case "zstd":
			decoder, err := zstd.NewReader(nil)
			require.NoError(t, err)
			decoded, err := decoder.DecodeAll(raw, nil)
			decoder.Close()
			require.NoError(t, err)
			require.Equal(t, body, string(decoded))
		default:
			require.Equal(t, body, string(raw))
		}
		require.Empty(t, req.Header.Get("Content-Encoding"))
	}
	got := service.CodexLongSessionMetrics()
	for key, expected := range map[string]int64{"forwarded_bytes": sent, "transfer_415": 3} {
		before, ok := metrics[key].(int64)
		require.True(t, ok)
		after, ok := got[key].(int64)
		require.True(t, ok)
		require.Equal(t, expected, after-before)
	}
	key := codexCompressionTarget{accountID: 41, origin: server.URL, path: "/v1/responses", encoding: "gzip"}
	now := time.Now()
	require.True(t, svc.codexCompressionCooldowns.blocked(key, now.Add(9*time.Minute)))
	require.False(t, svc.codexCompressionCooldowns.blocked(key, now.Add(10*time.Minute)))
}

func TestCodexLongSessionCompressionNative(t *testing.T) {
	for _, lane := range []string{"openssl36", "rustls-h2"} {
		t.Run(lane, func(t *testing.T) {
			body := codexLongSessionRequestJSON()
			received := make(chan []byte, 1)
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				data, err := io.ReadAll(r.Body)
				if err != nil || int64(len(data)) != r.ContentLength || r.Header.Get("Content-Encoding") != "zstd" {
					t.Errorf("bad native upload, err=%v length=%d actual=%d encoding=%s", err, r.ContentLength, len(data), r.Header.Get("Content-Encoding"))
				}
				received <- data
				_, _ = io.WriteString(w, "ok")
			}))
			srv.EnableHTTP2 = true
			srv.StartTLS()
			t.Cleanup(srv.Close)
			profile := *tlsfingerprint.BuiltinProfile(lane)
			profile.RootCAs = x509.NewCertPool()
			profile.RootCAs.AddCert(srv.Certificate())
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			ctx = service.WithCodexLongSession(ctx, service.CodexLongSessionPolicy{Mode: "smart"})
			ctx = service.WithCodexHTTPState(ctx, false, false)
			ctx = service.WithCodexHTTPTransfer(ctx, service.CodexHTTPTransfer{AccountID: 41, Encoding: "zstd", OriginalBytes: int64(len(body))})
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/backend-api/codex/responses", strings.NewReader(body))
			require.NoError(t, err)
			req.Header.Set("Content-Type", "application/json")
			upstream := &httpUpstreamService{}
			defer upstream.codexH2().CloseAll()
			before := service.CodexLongSessionMetrics()
			resp, err := upstream.DoWithTLS(req, "", 41, 1, &profile)
			require.NoError(t, err)
			_, err = io.Copy(io.Discard, resp.Body)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			require.Same(t, req, resp.Request)
			decoder, err := zstd.NewReader(nil)
			require.NoError(t, err)
			defer decoder.Close()
			raw := <-received
			decoded, err := decoder.DecodeAll(raw, nil)
			require.NoError(t, err)
			require.Equal(t, body, string(decoded))
			require.Eventually(t, func() bool {
				now := service.CodexLongSessionMetrics()
				return now["forwarded_bytes"].(int64)-before["forwarded_bytes"].(int64) == int64(len(raw)) &&
					now["transfer_saved_bytes"].(int64)-before["transfer_saved_bytes"].(int64) == int64(len(body)-len(raw)) &&
					now["upload_samples"].(int64)-before["upload_samples"].(int64) == 1
			}, time.Second, 5*time.Millisecond)
		})
	}
}

func TestCodexLongSessionRepeatedScreenshots(t *testing.T) {
	// Repeated valid, high-entropy screenshots more than 1 MiB apart. Each
	// node, including the current turn and tool pair, must reach the decoder.
	img := image.NewGray(image.Rect(0, 0, 1280, 1280))
	_, err := randv2.NewChaCha8([32]byte{41}).Read(img.Pix)
	require.NoError(t, err)
	var encoded bytes.Buffer
	require.NoError(t, png.Encode(&encoded, img))
	part := `{"type":"input_image","image_url":"data:image/png;base64,` +
		base64.StdEncoding.EncodeToString(encoded.Bytes()) + `","detail":"high"}`
	message := `{"role":"user","content":[` + part + `]}`
	body := []byte(`{"model":"gpt-5.4","input":[` + strings.Repeat(message+",", 3) +
		`{"type":"function_call","call_id":"x","name":"view","arguments":"{}"},` +
		`{"type":"function_call_output","call_id":"x","output":[` + part + `]},` + message + `]}`)
	require.Greater(t, len(body), 10<<20)
	received := make(chan int64, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limits := &httputil.BodyReadLimits{MaxDecoded: 50 << 20}
		data, err := httputil.ReadBodyLimited(r, limits)
		if err != nil || !bytes.Equal(body, data) {
			t.Errorf("gateway decode changed screenshot history: got=%d err=%v", len(data), err)
		}
		received <- limits.RawBytes
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	svc := newGzipTestService()
	send := func(wide bool, budget int64) int64 {
		t.Helper()
		ctx, release := httputil.WithRequestBodyMemoryBudget(context.Background(), httputil.NewBodyMemoryBudget(budget))
		defer release()
		ctx = service.WithCodexHTTPTransfer(ctx, service.CodexHTTPTransfer{
			Encoding: "zstd", LargeImageHistory: wide, OriginalBytes: int64(len(body)), AccountID: 41,
		})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/v1/responses", bytes.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		resp, err := svc.httpClientWithRequestCompression(server.Client(), req).Do(req)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, http.StatusNoContent, resp.StatusCode)
		require.Len(t, received, 1, "no extra upstream submission")
		require.NoError(t, httputil.ReserveRequestBodyMemory(ctx, budget), "upload budget leaked")
		return <-received
	}
	baseline := send(false, 64<<20)
	optimized := send(true, 64<<20)
	tight := send(true, 2*(int64(len(body))*9/10)+8<<20)
	t.Logf("repeated screenshot bytes raw=%d baseline=%d optimized=%d tight_budget=%d", len(body), baseline, optimized, tight)
	require.Less(t, optimized, baseline*8/10)
	require.Less(t, optimized, int64(len(body))*6/10, "must also exploit repeats beyond base64 entropy coding")
	require.Equal(t, baseline, tight, "low memory must retain the original encoder")
}

func TestCodexLongSessionCompressionBoundaries(t *testing.T) {
	for _, mib := range []int{5, 10, 20, 30, 50, 60, 90} {
		t.Run(strconv.Itoa(mib)+"MiB", func(t *testing.T) {
			// Stream synthetic tool output through the same GetBody path without
			// requiring a second 90 MiB fixture in memory.
			body := bytes.Repeat([]byte("a"), mib<<20)
			copy(body, `{"model":"gpt-5.4","input":[{"type":"function_call","call_id":"call1","name":"search","arguments":"{}"},{"type":"function_call_output","call_id":"call1","output":"`)
			copy(body[len(body)-4:], `"}]}`)
			req, err := http.NewRequest(http.MethodPost, "https://relay.invalid/v1/responses/compact", bytes.NewReader(body))
			require.NoError(t, err)
			req.Header.Set("Content-Type", "application/json")
			require.True(t, codexBodyCompressible(req))
			start := time.Now()
			wire, release := compressCodexUpload(req, &service.CodexHTTPTransfer{Encoding: "zstd"})
			require.NotNil(t, wire)
			defer release()
			t.Logf("synthetic repetitive tool output: plain=%d zstd=%d elapsed=%s", req.ContentLength, wire.ContentLength, time.Since(start))
			require.LessOrEqual(t, wire.ContentLength, req.ContentLength*9/10)
			replay, err := wire.GetBody()
			require.NoError(t, err)
			raw, err := httputil.ReadReplayBody(replay)
			require.NoError(t, err)
			require.Equal(t, wire.ContentLength, int64(len(raw)))
			decoder, err := zstd.NewReader(bytes.NewReader(raw), zstd.WithDecoderConcurrency(1))
			require.NoError(t, err)
			defer decoder.Close()
			buf := make([]byte, 64<<10)
			for offset := 0; offset < len(body); offset += len(buf) {
				_, err := io.ReadFull(decoder, buf)
				require.NoError(t, err)
				require.True(t, bytes.Equal(body[offset:offset+len(buf)], buf))
			}
			_, err = decoder.Read(buf)
			require.ErrorIs(t, err, io.EOF)
		})
	}
}

func TestCodexLongSessionCompressionSafeSkips(t *testing.T) {
	svc := newGzipTestService("relay.invalid")
	body := codexLongSessionRequestJSON()
	for name, change := range map[string]func(*http.Request){
		"small":        func(r *http.Request) { r.ContentLength = 128 },
		"oversized":    func(r *http.Request) { r.ContentLength = codexMaxCompressionBytes + 1 },
		"one shot":     func(r *http.Request) { r.GetBody = nil },
		"signature":    func(r *http.Request) { r.Header["signature"] = []string{"signed"} },
		"signed query": func(r *http.Request) { r.URL.RawQuery = "signature=synthetic" },
		"file":         func(r *http.Request) { r.Header.Set("Content-Type", "multipart/form-data") },
		"encoded":      func(r *http.Request) { r.Header["content-encoding"] = []string{"br"} },
		"stale":        func(r *http.Request) { r.ContentLength-- },
		"redirect":     func(r *http.Request) { r.Response = &http.Response{} },
	} {
		t.Run(name, func(t *testing.T) {
			req := newGzipJSONRequest(t, "relay.invalid", body)
			req.URL.Path = "/v1/responses"
			change(req)
			transfer := &service.CodexHTTPTransfer{Encoding: "zstd"}
			_, err := svc.sendCodexHTTP(req, transfer, true, func(wire *http.Request) (*http.Response, error) {
				require.Equal(t, req.Header, wire.Header)
				data, err := io.ReadAll(wire.Body)
				require.NoError(t, err)
				require.Equal(t, body, string(data))
				return nil, nil
			})
			require.NoError(t, err)
		})
	}
	ctx, closeScope := httputil.WithRequestBodyMemoryBudget(context.Background(), httputil.NewBodyMemoryBudget(1024))
	defer closeScope()
	req := newGzipJSONRequest(t, "relay.invalid", body).WithContext(ctx)
	out, _ := compressCodexUpload(req, &service.CodexHTTPTransfer{Encoding: "gzip"})
	require.Nil(t, out)
	require.NoError(t, httputil.ReserveRequestBodyMemory(ctx, 1024))
	random := make([]byte, 64<<10)
	_, err := rand.Read(random)
	require.NoError(t, err)
	req = newGzipJSONRequest(t, "relay.invalid", string(random))
	out, _ = compressCodexUpload(req, &service.CodexHTTPTransfer{Encoding: "zstd"})
	require.Nil(t, out)
	data, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	require.Equal(t, random, data)
}
