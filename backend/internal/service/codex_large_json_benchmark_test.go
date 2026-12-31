//go:build linux && unit

package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
)

// BenchmarkCodexLargeJSONForward times the in-flight estimate plus the real
// non-native OAuth Forward path. The upstream consumes the body in memory and
// returns SSE immediately. TTFT ends at the first text delta written downstream.
// No socket, model, middleware, balance mutation or external cache is involved.
func BenchmarkCodexLargeJSONForward(b *testing.B) {
	gin.SetMode(gin.TestMode)
	previous := codexCanonicalUAResolver
	SetCodexCanonicalUserAgentResolver(func() string { return buildCodexCLIUserAgent("0.163.0") })
	b.Cleanup(func() { SetCodexCanonicalUserAgentResolver(previous) })

	for _, size := range []int{5, 10, 20, 50, 90} {
		b.Run(fmt.Sprintf("%dMiB", size), func(b *testing.B) {
			body := codexLargeJSONHistory(b, size)
			upstream := &codexLargeJSONUpstream{}
			svc := &OpenAIGatewayService{cfg: codexSynthEnabledConfig(), httpUpstream: upstream, tiboRouteDisabled: true}
			account := newCodexSynthTestAccount(7401, AccountTypeOAuth)
			account.Extra[codexClientCapabilityExtraKey] = "compatible"

			b.ReportAllocs()
			b.SetBytes(int64(len(body)))
			runtime.GC()
			var ttft time.Duration
			var effective int
			cpuStart := codexForwardCPUTime(b)
			for b.Loop() {
				writer := &codexDeltaWriter{ResponseRecorder: httptest.NewRecorder()}
				c, _ := gin.CreateTestContext(writer)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
				c.Request.Header.Set("Content-Type", "application/json")
				c.Request.Header.Set("User-Agent", "third-party/1.0")

				start := time.Now()
				effective = InflightEffectiveBodyBytes(body)
				result, err := svc.Forward(context.Background(), c, account, body)
				if err != nil {
					b.Fatal(err)
				}
				if !codexRequestSynthesized(c) || writer.first.IsZero() || result == nil ||
					result.Usage.InputTokens != 37 || result.Usage.OutputTokens != 1 {
					b.Fatal("missing OAuth synthesis, downstream text delta or simulated usage")
				}
				if effective <= 0 || effective >= len(body)/10 || upstream.wireBytes < int64(len(body))*99/100 {
					b.Fatalf("unexpected estimate or truncated history: effective=%d wire=%d", effective, upstream.wireBytes)
				}
				ttft += writer.first.Sub(start)
			}
			cpu := codexForwardCPUTime(b) - cpuStart
			if upstream.calls != b.N {
				b.Fatalf("got %d upstream calls for %d requests", upstream.calls, b.N)
			}
			b.ReportMetric(float64(cpu)/float64(time.Millisecond)/float64(b.N), "cpu-ms/op")
			b.ReportMetric(float64(ttft)/float64(time.Millisecond)/float64(b.N), "mock-ttft-ms/op")
			b.ReportMetric(float64(effective), "effective-B/op")
			b.ReportMetric(float64(upstream.wireBytes), "wire-B/op")
		})
	}
}

func codexForwardCPUTime(b *testing.B) time.Duration {
	var r syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &r); err != nil {
		b.Fatal(err)
	}
	return time.Duration(r.Utime.Nano() + r.Stime.Nano())
}

// One distinct opaque RGB screenshot and one matched tool pair per MiB.
// Uncompressed PNG makes the fixture size predictable. Fill the remaining
// bytes with text to keep the complete request at exactly the target size.
func codexLargeJSONHistory(b *testing.B, size int) []byte {
	const end = `"}]}`
	var body, screenshot bytes.Buffer
	body.Grow(size << 20)
	body.WriteString(`{"model":"gpt-5.5","stream":true,"tools":[{"type":"function","name":"inspect","parameters":{"type":"object","properties":{}}}],"input":[`)
	img := image.NewRGBA(image.Rect(0, 0, 511, 511))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = byte(i), byte(i>>8), byte(i>>16), 255
	}
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	for i := 0; i < size; i++ {
		img.Pix[0] = byte(i)
		screenshot.Reset()
		if err := encoder.Encode(&screenshot, img); err != nil {
			b.Fatal(err)
		}
		body.WriteString(`{"type":"message","role":"user","content":[{"type":"input_text","text":"Inspect this screenshot."},{"type":"input_image","image_url":"data:image/png;base64,`)
		body.WriteString(base64.StdEncoding.EncodeToString(screenshot.Bytes()))
		body.WriteString(`"}]},`)
		fmt.Fprintf(&body, `{"type":"function_call","call_id":"call_%d","name":"inspect","arguments":"{}"},`, i)
		fmt.Fprintf(&body, `{"type":"function_call_output","call_id":"call_%d","output":"`, i)
		if i == size-1 {
			remaining := (size << 20) - body.Len() - len(end)
			if remaining < 0 {
				b.Fatalf("PNG fixture overran target by %d bytes", -remaining)
			}
			body.WriteString(strings.Repeat("x", remaining))
			body.WriteString(end)
		} else {
			body.WriteString(`ok"},`)
		}
	}
	return body.Bytes()
}

type codexLargeJSONUpstream struct {
	calls     int
	wireBytes int64
}

func (u *codexLargeJSONUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	u.calls++
	defer req.Body.Close()
	n, err := io.Copy(io.Discard, req.Body)
	if err != nil {
		return nil, err
	}
	u.wireBytes = n
	const sse = `data: {"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"OK"}

data: {"type":"response.completed","response":{"id":"resp_bench","model":"gpt-5.5","status":"completed","output":[],"usage":{"input_tokens":37,"output_tokens":1,"total_tokens":38}}}

data: [DONE]

`
	return &http.Response{
		StatusCode: http.StatusOK, Request: req,
		Header: http.Header{"Content-Type": {"text/event-stream"}},
		Body:   io.NopCloser(strings.NewReader(sse)),
	}, nil
}

func (u *codexLargeJSONUpstream) DoWithTLS(req *http.Request, proxy string, id int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxy, id, concurrency)
}

type codexDeltaWriter struct {
	*httptest.ResponseRecorder
	first time.Time
}

func (w *codexDeltaWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseRecorder.Write(p)
	if w.first.IsZero() && bytes.Contains(w.Body.Bytes(), []byte("response.output_text.delta")) {
		w.first = time.Now()
	}
	return n, err
}

func (w *codexDeltaWriter) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}
