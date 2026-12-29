package repository

import (
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/codexwire"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/klauspost/compress/zstd"
	"golang.org/x/sync/semaphore"
)

const (
	codexMaxCompressionBytes = 128 << 20
	codexCompressionCooldown = 10 * time.Minute
	// The receiving gateway's zstd request decoder caps the window at 8 MiB.
	codexImageZstdWindow = 8 << 20
)

// A busy encoder or exhausted budget falls back to the original request.
// Never queue a large upload while holding a scheduling slot.
var (
	codexEncodingSlots  = make(chan struct{}, 2)
	codexEncodingMemory = semaphore.NewWeighted(256 << 20)
)

type codexCompressionTarget struct {
	accountID              int64
	origin, path, encoding string
}

type codexCompressionCooldowns struct {
	mu    sync.Mutex
	until map[codexCompressionTarget]time.Time
}

func (c *codexCompressionCooldowns) blocked(key codexCompressionTarget, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	until, found := c.until[key]
	if found && !now.Before(until) {
		delete(c.until, key)
	}
	return now.Before(until)
}

func (c *codexCompressionCooldowns) reject(key codexCompressionTarget, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.until == nil {
		c.until = make(map[codexCompressionTarget]time.Time)
	}
	if len(c.until) >= 4096 {
		for candidate, until := range c.until {
			if !now.Before(until) {
				delete(c.until, candidate)
			}
		}
		if len(c.until) >= 4096 {
			for candidate := range c.until {
				delete(c.until, candidate)
				break
			}
		}
	}
	c.until[key] = now.Add(codexCompressionCooldown)
}

// sendCodexHTTP handles one send only. An upstream 415 must reach the existing
// response handler; the cooldown changes subsequent requests, never this one.
// Native H1/H2 send the replay bytes directly and have no legacy gzip hook.
func (s *httpUpstreamService) sendCodexHTTP(req *http.Request, transfer *service.CodexHTTPTransfer, netHTTP bool, send func(*http.Request) (*http.Response, error)) (*http.Response, error) {
	if req.Method != http.MethodPost || req.URL == nil || req.Body == nil || req.ContentLength <= 0 {
		return send(req)
	}
	started := time.Now()
	wire := req
	var target codexCompressionTarget
	var duration time.Duration
	var releaseUpload func()
	switch transfer.Encoding {
	case "":
		if netHTTP && s.cfg != nil && len(s.cfg.Gateway.UpstreamGzipRequestHosts) != 0 {
			wire = s.gzipUpstreamRequestBody(req)
		}
		if wire.ContentLength != transfer.OriginalBytes {
			duration = transfer.LegacyDuration + time.Since(started)
		}
	case "gzip", "zstd":
		if codexBodyCompressible(req) {
			target = codexCompressionTarget{
				accountID: transfer.AccountID,
				origin:    strings.ToLower(req.URL.Scheme + "://" + req.URL.Host),
				path:      req.URL.EscapedPath(),
				encoding:  transfer.Encoding,
			}
			if !s.codexCompressionCooldowns.blocked(target, started) {
				if compressed, release := compressCodexUpload(req, transfer); compressed != nil {
					releaseUpload = release
					wire = compressed
					_ = req.Body.Close()
				}
				duration = time.Since(started)
			}
		}
	}
	encoding := strings.ToLower(strings.TrimSpace(wire.Header.Get("Content-Encoding")))
	if encoding != "gzip" && encoding != "zstd" {
		encoding = "identity"
	}
	encodedHere := target.encoding != "" && wire != req
	before := transfer.OriginalBytes
	if before <= 0 || req.Response != nil {
		before = req.ContentLength
	}
	var counter *codexUploadCounter
	if netHTTP {
		if releaseUpload != nil {
			defer releaseUpload()
		}
		// Content-Length alone overstates rejected or interrupted uploads.
		counter = &codexUploadCounter{ReadCloser: wire.Body}
		wire = wire.WithContext(wire.Context())
		wire.Body = counter
	} else {
		// Native writers bypass both RoundTripper and httptrace. Count only
		// confirmed writes and keep the budget until the final writer exits.
		ctx, expected := req.Context(), wire.ContentLength
		traced, drop := codexwire.WithUploadTrace(ctx, func(sent int64, elapsed time.Duration) {
			if sent == 0 {
				return
			}
			original := sent
			if sent == expected {
				original = before
				service.RecordCodexUpload(ctx, elapsed)
			}
			service.RecordCodexTransfer(ctx, encoding, original, sent, duration)
		}, releaseUpload)
		defer drop()
		wire = wire.WithContext(traced)
	}
	resp, err := send(wire)
	if resp != nil {
		// The body is replayable through the caller's request. Don't retain a
		// second, compressed copy on the response for the whole SSE stream.
		if wire != req && resp.Request == wire {
			resp.Request = req
		}
		if resp.StatusCode == http.StatusUnsupportedMediaType && encoding != "identity" {
			service.RecordCodexTransferRejected(req.Context())
			if encodedHere {
				s.codexCompressionCooldowns.reject(target, time.Now())
			}
		}
	}
	if counter != nil {
		after := counter.read.Load()
		if after != wire.ContentLength {
			before = after // no savings attributed to an incomplete upload
		}
		if resp != nil || after > 0 {
			service.RecordCodexTransfer(req.Context(), encoding, before, after, duration)
		}
	}
	return resp, err
}

type codexUploadCounter struct {
	io.ReadCloser
	read atomic.Int64
}

func (c *codexUploadCounter) Read(p []byte) (int, error) {
	n, err := c.ReadCloser.Read(p)
	c.read.Add(int64(n))
	return n, err
}

func codexBodyCompressible(req *http.Request) bool {
	if req.Body == nil || req.Body == http.NoBody || req.GetBody == nil ||
		req.ContentLength < upstreamGzipMinBodyBytes || req.ContentLength > codexMaxCompressionBytes ||
		req.Response != nil || req.URL.Opaque != "" || req.URL.RawQuery != "" ||
		(req.Host != "" && !strings.EqualFold(req.Host, req.URL.Host)) ||
		len(req.TransferEncoding) != 0 || len(req.Trailer) != 0 ||
		req.Context().Err() != nil || !compressibleUpstreamJSON(req.Header) {
		return false
	}
	for name, values := range req.Header {
		switch strings.ToLower(name) {
		case "content-encoding", "repr-digest", "x-goog-content-sha256", "x-signature", "transfer-encoding", "trailer":
			return false
		case "authorization":
			for _, value := range values {
				if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(value)), "bearer ") {
					return false
				}
			}
		}
	}
	return true
}

// Limit the encoded result while it grows. Repetitive tool output should
// not force an allocation proportional to the size of the original request.
type codexEncodedBody struct {
	ctx    context.Context
	data   []byte
	maxLen int
}

func (b *codexEncodedBody) Write(p []byte) (int, error) {
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	required := len(b.data) + len(p)
	if required > b.maxLen {
		return 0, io.ErrShortWrite
	}
	if required > cap(b.data) {
		next := make([]byte, len(b.data), min(b.maxLen, max(required, 64<<10, cap(b.data)*2)))
		copy(next, b.data)
		b.data = next
	}
	b.data = append(b.data, p...)
	return len(p), nil
}

// Read only a fresh replay cursor. Never consume or replace the original
// request on a short read, cancellation, or savings of less than ten percent.
func compressCodexUpload(req *http.Request, transfer *service.CodexHTTPTransfer) (*http.Request, func()) {
	select {
	case codexEncodingSlots <- struct{}{}:
		defer func() { <-codexEncodingSlots }()
	default:
		return nil, nil
	}
	limit := req.ContentLength * 9 / 10
	// At most two live output buffers during growth, plus a single-threaded
	// encoder and scratch space. Charge both the process cap and ingress budget.
	reserved := 2*limit + 8<<20
	if !codexEncodingMemory.TryAcquire(reserved) {
		return nil, nil
	}
	ctx, closeScope := httputil.WithRequestBodyMemoryScope(req.Context())
	release := func() {
		closeScope()
		codexEncodingMemory.Release(reserved)
	}
	if err := httputil.ReserveRequestBodyMemory(ctx, reserved); err != nil {
		release()
		return nil, nil
	}
	// Longer references let zstd reuse screenshot bytes across message and
	// tool boundaries within this one body. Reserve two windows for the encoder
	// history, on top of the existing tables and scratch allowance. If either
	// budget is tight, retain the normal encoder without an extra send.
	const extra = 2 * codexImageZstdWindow
	wide := false
	encoding := transfer.Encoding
	if encoding == "zstd" && transfer.LargeImageHistory && codexEncodingMemory.TryAcquire(extra) {
		if httputil.ReserveRequestBodyMemory(ctx, extra) == nil {
			reserved += extra
			wide = true
		} else {
			codexEncodingMemory.Release(extra)
		}
	}
	out := &codexEncodedBody{ctx: ctx, maxLen: int(limit)}
	if !out.encode(req, encoding, wide) {
		release()
		return nil, nil
	}
	unused := reserved - int64(cap(out.data))
	httputil.ReleaseRequestBodyMemory(ctx, unused)
	codexEncodingMemory.Release(unused)
	reserved -= unused

	wire := req.Clone(req.Context())
	for name := range wire.Header {
		if strings.EqualFold(name, "Content-Length") {
			delete(wire.Header, name)
		}
	}
	wire.Header.Set("Content-Encoding", encoding)
	wire.ContentLength = int64(len(out.data))
	wire.GetBody = func() (io.ReadCloser, error) { return httputil.NewPrereadBody(out.data), nil }
	wire.Body = httputil.NewPrereadBody(out.data)
	return wire, release
}

func (b *codexEncodedBody) encode(req *http.Request, encoding string, wide bool) bool {
	reader, err := req.GetBody()
	if err != nil || reader == nil {
		return false
	}
	defer func() { _ = reader.Close() }()
	var writer io.WriteCloser
	switch encoding {
	case "gzip":
		writer, err = gzip.NewWriterLevel(b, gzip.BestSpeed)
	case "zstd":
		level, window := zstd.SpeedFastest, 1<<20
		if wide {
			level, window = zstd.SpeedDefault, codexImageZstdWindow
		}
		// Base64 has a restricted alphabet even in blocks with no matches.
		writer, err = zstd.NewWriter(b, zstd.WithEncoderLevel(level), zstd.WithAllLitEntropyCompression(wide),
			zstd.WithEncoderConcurrency(1), zstd.WithWindowSize(window))
	default:
		return false
	}
	if err != nil {
		return false
	}
	n, readErr := io.Copy(writer, io.LimitReader(reader, req.ContentLength+1))
	closeErr := writer.Close()
	return readErr == nil && closeErr == nil && n == req.ContentLength && len(b.data) != 0 && b.ctx.Err() == nil
}
