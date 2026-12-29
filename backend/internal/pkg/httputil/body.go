package httputil

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
)

const (
	requestBodyReadInitCap    = 512
	requestBodyReadMaxInitCap = 1 << 20
	jsonUTF8BOMLen            = 3
	// maxDecompressedBodySize limits the decompressed request body to 64 MB
	// to prevent decompression bomb attacks.
	maxDecompressedBodySize  = 64 << 20
	maxRequestZstdWindowSize = 8 << 20
)

// PrereadBody 回填已读取完成的请求体：作为 io.ReadCloser 可被再次顺序消费
// （multipart 流式解析），同时暴露 Bytes() 让 ReadRequestBodyWithPrealloc
// 直接返回原始切片，避免二次分配与复制。
//
// 注意：ReadRequestBodyWithPrealloc 对 PrereadBody 的快速路径不检查内部
// reader 是否已被（部分）消费——包装的字节完整且不可变，即使 reader 已被
// 流式消费过，Bytes() 也始终返回完整请求体。
type PrereadBody struct {
	body   []byte
	reader *bytes.Reader
}

// NewPrereadBody 包装一段已读取的请求体。
func NewPrereadBody(body []byte) *PrereadBody {
	return &PrereadBody{body: body, reader: bytes.NewReader(body)}
}

// Read 实现 io.Reader（转发给内部 bytes.Reader）。
func (p *PrereadBody) Read(b []byte) (int, error) {
	if p == nil {
		return 0, io.EOF
	}
	return p.reader.Read(b)
}

// Close 实现 io.Closer；请求体已在内存中，无需释放资源。
func (p *PrereadBody) Close() error { return nil }

// Bytes 返回完整的原始请求体切片。
func (p *PrereadBody) Bytes() []byte {
	if p == nil {
		return nil
	}
	return p.body
}

// ReadReplayBody reads and closes a fresh GetBody reader. A PrereadBody
// already owns the immutable wire bytes, so synchronous transports can
// borrow them without growing another full-size buffer. Never use the
// original request body here, and never mutate the returned bytes.
func ReadReplayBody(rc io.ReadCloser) ([]byte, error) {
	defer rc.Close()
	if p, ok := rc.(*PrereadBody); ok && p != nil && p.reader != nil && p.reader.Len() == len(p.body) {
		return p.body, nil
	}
	return io.ReadAll(rc)
}

// ReadRequestBodyWithPrealloc reads request body with preallocated buffer based
// on content length, transparently decoding any Content-Encoding the upstream
// client used to compress the body (zstd, gzip, deflate).
// 已由 PrereadBody 回填的请求体直接返回其完整切片（零拷贝），不检查内部
// reader 是否已被消费——见 PrereadBody 的文档说明。
func ReadRequestBodyWithPrealloc(req *http.Request) ([]byte, error) {
	body, err := readRequestBodyWithBudget(req)
	return body.data, err
}

// requestBodyBuffer carries only allocations owned by the current helper.
// Borrowed input (notably PrereadBody) has no charge to release: its original
// owner may still retain it even if normalization creates a replacement.
type requestBodyBuffer struct {
	data    []byte
	charged int64
}

func (b *requestBodyBuffer) release(ctx context.Context) {
	charged := b.charged
	*b = requestBodyBuffer{}
	releaseRequestBodyMemory(ctx, charged)
}

func readRequestBodyWithBudget(req *http.Request) (requestBodyBuffer, error) {
	return readBodyLimited(req, nil)
}

// BodyReadLimits applies only to this read. Neither the existing raw body
// limiter nor the request-scoped memory reservation can be bypassed.
type BodyReadLimits struct {
	MaxDecoded             int64
	Admit                  func(bytes int64) error
	RawBytes, DecodedBytes int64
	Read, Decode           time.Duration
}

func ReadBodyLimited(req *http.Request, limits *BodyReadLimits) ([]byte, error) {
	b, err := readBodyLimited(req, limits)
	return b.data, err
}

type countedBodyReader struct {
	r     io.Reader
	size  *int64
	admit func(int64) error
}

func (r countedBodyReader) Read(b []byte) (int, error) {
	n, err := r.r.Read(b)
	*r.size += int64(n)
	if n > 0 && r.admit != nil && (err == nil || err == io.EOF) {
		if gate := r.admit(*r.size); gate != nil {
			return n, gate
		}
	}
	return n, err
}

func readBodyLimited(req *http.Request, limits *BodyReadLimits) (requestBodyBuffer, error) {
	if req == nil || req.Body == nil {
		return requestBodyBuffer{}, nil
	}
	if err := req.Context().Err(); err != nil {
		return requestBodyBuffer{}, err
	}
	if preread, ok := req.Body.(*PrereadBody); ok {
		if limits != nil {
			limits.RawBytes = int64(len(preread.Bytes()))
			limits.DecodedBytes = limits.RawBytes
			if limits.MaxDecoded > 0 && limits.DecodedBytes > limits.MaxDecoded {
				return requestBodyBuffer{}, &http.MaxBytesError{Limit: limits.MaxDecoded}
			}
			if limits.Admit != nil {
				if err := limits.Admit(limits.DecodedBytes); err != nil {
					return requestBodyBuffer{}, err
				}
			}
		}
		return requestBodyBuffer{data: preread.Bytes()}, nil
	}

	capHint := requestBodyReadInitCap
	if req.ContentLength > 0 {
		switch {
		case req.ContentLength < int64(requestBodyReadInitCap):
			capHint = requestBodyReadInitCap
		case req.ContentLength > int64(requestBodyReadMaxInitCap):
			capHint = requestBodyReadMaxInitCap
		default:
			capHint = int(req.ContentLength)
		}
	}

	var reader io.Reader = req.Body
	var started time.Time
	if limits != nil {
		started = time.Now()
		reader = countedBodyReader{reader, &limits.RawBytes, limits.Admit}
	}
	raw, err := readRequestBodyChunksWithBudget(req.Context(), reader, capHint, req.ContentLength)
	if limits != nil {
		limits.Read = time.Since(started)
	}
	if err != nil {
		return requestBodyBuffer{}, err
	}

	enc := strings.ToLower(strings.TrimSpace(req.Header.Get("Content-Encoding")))
	if enc == "" || enc == "identity" {
		if limits != nil {
			limits.DecodedBytes = limits.RawBytes
			if limits.MaxDecoded > 0 && limits.DecodedBytes > limits.MaxDecoded {
				raw.release(req.Context())
				return requestBodyBuffer{}, &http.MaxBytesError{Limit: limits.MaxDecoded}
			}
		}
		return raw, nil
	}

	defer raw.release(req.Context())
	if limits != nil {
		started = time.Now()
	}
	decoded, err := decompressBodyLimited(req.Context(), enc, raw.data, limits)
	if limits != nil {
		limits.Decode = time.Since(started)
	}
	if err != nil {
		return requestBodyBuffer{}, fmt.Errorf("decode Content-Encoding %q: %w", enc, err)
	}

	req.Header.Del("Content-Encoding")
	req.Header.Del("Content-Length")
	req.ContentLength = int64(len(decoded.data))

	return decoded, nil
}

// Read bounded chunks as bytes arrive, then assemble the exact-size result.
// This avoids doubling large buffers or eagerly allocating an untrusted
// Content-Length before the corresponding bytes have arrived.
func readRequestBodyChunksWithBudget(ctx context.Context, reader io.Reader, initialCapacity int, contentLength int64) (result requestBodyBuffer, err error) {
	var reserved int64
	startedAt := time.Now()
	var readCalls int64
	var firstByteAt, lastProgressAt time.Time
	var lastReadElapsed time.Duration
	defer func() {
		var progress *RequestBodyReadError
		if errors.As(err, &progress) {
			progress.Elapsed = time.Since(startedAt)
			progress.ReadCalls = readCalls
			progress.LastReadElapsed = lastReadElapsed
			if !firstByteAt.IsZero() {
				progress.FirstByteElapsed = firstByteAt.Sub(startedAt)
				progress.LastProgressElapsed = lastProgressAt.Sub(startedAt)
			}
		}
		// Chunks and the EOF probe are temporary once the final buffer is
		// assembled. On failure there is no result, so refund all allocations.
		releaseRequestBodyMemory(ctx, reserved-result.charged)
	}()
	capacity := initialCapacity
	var chunks [][]byte
	total := 0
	for {
		chunkCapacity := capacity
		if remaining := contentLength - int64(total); remaining >= 0 && remaining < int64(chunkCapacity) {
			chunkCapacity = int(remaining) + 1
		}
		if err := reserveRequestBodyMemory(ctx, int64(chunkCapacity)); err != nil {
			return requestBodyBuffer{}, err
		}
		reserved += int64(chunkCapacity)
		chunk := make([]byte, chunkCapacity)
		n := 0
		var err error
		for n < len(chunk) && err == nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return requestBodyBuffer{}, &RequestBodyReadError{Err: ctxErr, BytesRead: int64(total + n)}
			}
			var read int
			readStartedAt := time.Now()
			read, err = reader.Read(chunk[n:])
			readFinishedAt := time.Now()
			readCalls++
			lastReadElapsed = readFinishedAt.Sub(readStartedAt)
			if read > 0 {
				if firstByteAt.IsZero() {
					firstByteAt = readFinishedAt
				}
				lastProgressAt = readFinishedAt
			}
			n += read
		}
		// Report the read error before the context: on HTTP/1 a read deadline
		// also cancels the request context, which would hide the timeout.
		if err != nil && err != io.EOF {
			return requestBodyBuffer{}, &RequestBodyReadError{Err: err, BytesRead: int64(total + n)}
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return requestBodyBuffer{}, &RequestBodyReadError{Err: ctxErr, BytesRead: int64(total + n)}
		}
		if n > 0 {
			chunks = append(chunks, chunk[:n])
			total += n
		}
		if err != nil {
			if len(chunks) == 0 {
				return requestBodyBuffer{}, nil
			}
			if len(chunks) == 1 {
				return requestBodyBuffer{data: chunks[0], charged: int64(cap(chunks[0]))}, nil
			}
			if err := reserveRequestBodyMemory(ctx, int64(total)); err != nil {
				return requestBodyBuffer{}, err
			}
			reserved += int64(total)
			body := make([]byte, total)
			offset := 0
			for _, part := range chunks {
				offset += copy(body[offset:], part)
			}
			return requestBodyBuffer{data: body, charged: int64(total)}, nil
		}
		if capacity < requestBodyReadMaxInitCap {
			capacity *= 2
			if capacity > requestBodyReadMaxInitCap {
				capacity = requestBodyReadMaxInitCap
			}
		}
	}
}

// ReadLenientJSONRequestBodyWithPrealloc reads a request body and normalizes
// JSON string control bytes before strict validation.
func ReadLenientJSONRequestBodyWithPrealloc(req *http.Request, maxNormalizedBytes int64) ([]byte, error) {
	if req == nil {
		return nil, nil
	}
	body, err := readRequestBodyWithBudget(req)
	if err != nil {
		return nil, err
	}
	normalized, err := normalizeLenientJSONRequestBody(req.Context(), body.data, maxNormalizedBytes)
	if err != nil || normalized.charged > 0 {
		body.release(req.Context())
	}
	return normalized.data, err
}

func decompressRequestBody(encoding string, raw []byte) ([]byte, error) {
	body, err := decompressRequestBodyWithBudget(context.Background(), encoding, raw)
	return body.data, err
}

func decompressRequestBodyWithBudget(ctx context.Context, encoding string, raw []byte) (requestBodyBuffer, error) {
	return decompressBodyLimited(ctx, encoding, raw, nil)
}

func decompressBodyLimited(ctx context.Context, encoding string, raw []byte, limits *BodyReadLimits) (requestBodyBuffer, error) {
	maxDecoded := int64(maxDecompressedBodySize)
	if limits != nil && limits.MaxDecoded > 0 && limits.MaxDecoded <= 96<<20 {
		maxDecoded = limits.MaxDecoded
	}
	var reader io.Reader
	switch encoding {
	case "zstd":
		if err := reserveRequestBodyMemory(ctx, maxRequestZstdWindowSize); err != nil {
			return requestBodyBuffer{}, err
		}
		defer releaseRequestBodyMemory(ctx, maxRequestZstdWindowSize)
		dec, err := zstd.NewReader(bytes.NewReader(raw),
			zstd.WithDecoderConcurrency(1),
			zstd.WithDecoderMaxWindow(maxRequestZstdWindowSize),
			zstd.WithDecoderMaxMemory(uint64(max(maxDecoded, maxRequestZstdWindowSize))))
		if err != nil {
			return requestBodyBuffer{}, err
		}
		defer dec.Close()
		reader = dec
	case "gzip", "x-gzip":
		gr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return requestBodyBuffer{}, err
		}
		defer func() { _ = gr.Close() }()
		reader = gr
	case "deflate":
		zr, err := zlib.NewReader(bytes.NewReader(raw))
		if err != nil {
			return requestBodyBuffer{}, err
		}
		defer func() { _ = zr.Close() }()
		reader = zr
	default:
		return requestBodyBuffer{}, errors.New("unsupported Content-Encoding")
	}
	if limits != nil {
		reader = countedBodyReader{reader, &limits.DecodedBytes, limits.Admit}
	}
	decoded, err := readRequestBodyChunksWithBudget(ctx, io.LimitReader(reader, maxDecoded+1), requestBodyReadInitCap, -1)
	if err != nil {
		return requestBodyBuffer{}, err
	}
	if int64(len(decoded.data)) > maxDecoded {
		decoded.release(ctx)
		return requestBodyBuffer{}, &http.MaxBytesError{Limit: maxDecoded}
	}
	return decoded, nil
}

// NormalizeLenientJSONRequestBody escapes raw control bytes that broken
// OpenAI-compatible clients sometimes place inside JSON strings.
func NormalizeLenientJSONRequestBody(body []byte, maxNormalizedBytes int64) ([]byte, error) {
	normalized, err := normalizeLenientJSONRequestBody(context.Background(), body, maxNormalizedBytes)
	return normalized.data, err
}

func normalizeLenientJSONRequestBody(ctx context.Context, body []byte, maxNormalizedBytes int64) (requestBodyBuffer, error) {
	if err := ctx.Err(); err != nil {
		return requestBodyBuffer{}, err
	}
	if maxNormalizedBytes <= 0 {
		maxNormalizedBytes = maxDecompressedBodySize
	}

	body = trimUTF8BOM(body)
	if len(body) == 0 {
		return requestBodyBuffer{data: body}, nil
	}
	if int64(len(body)) > maxNormalizedBytes {
		return requestBodyBuffer{}, &http.MaxBytesError{Limit: maxNormalizedBytes}
	}

	if len(body) >= 64<<10 && !mayContainJSONControl(body) {
		return requestBodyBuffer{data: body}, nil
	}
	normalizedSize := int64(len(body))
	inString := false
	escaped := false
	for _, b := range body {
		if inString && isJSONControlByte(b) {
			if maxNormalizedBytes-normalizedSize < 5 {
				return requestBodyBuffer{}, &http.MaxBytesError{Limit: maxNormalizedBytes}
			}
			normalizedSize += 5
			escaped = false
			continue
		}

		switch {
		case escaped:
			escaped = false
		case inString && b == '\\':
			escaped = true
		case b == '"':
			inString = !inString
		}
	}
	if err := ctx.Err(); err != nil {
		return requestBodyBuffer{}, err
	}
	if normalizedSize == int64(len(body)) {
		return requestBodyBuffer{data: body}, nil
	}
	if err := reserveRequestBodyMemory(ctx, normalizedSize); err != nil {
		return requestBodyBuffer{}, err
	}
	// Allocate once after counting expansion, so escaped control bytes cannot
	// bypass the ingress budget through append's geometric capacity growth.
	out := make([]byte, 0, int(normalizedSize))
	inString, escaped = false, false
	for _, b := range body {
		if inString && isJSONControlByte(b) {
			out = appendJSONUnicodeEscape(out, b)
			escaped = false
			continue
		}
		switch {
		case escaped:
			escaped = false
		case inString && b == '\\':
			escaped = true
		case b == '"':
			inString = !inString
		}
		out = append(out, b)
	}
	if err := ctx.Err(); err != nil {
		releaseRequestBodyMemory(ctx, normalizedSize)
		return requestBodyBuffer{}, err
	}
	return requestBodyBuffer{data: out, charged: normalizedSize}, nil
}

func trimUTF8BOM(body []byte) []byte {
	if len(body) >= jsonUTF8BOMLen && body[0] == 0xef && body[1] == 0xbb && body[2] == 0xbf {
		return body[jsonUTF8BOMLen:]
	}
	return body
}

// Quickly rule out control bytes in compact JSON (notably tool output and
// Base64). Each byte lane is biased before subtraction to avoid borrowing.
// A possible DEL or whitespace falls back to the existing string-aware scan.
func mayContainJSONControl(b []byte) bool {
	const high uint64 = 0x8080808080808080
	for len(b) >= 8 {
		word := binary.LittleEndian.Uint64(b)
		if (((word|high)-0x2020202020202020)|word)&high != high {
			return true
		}
		diff := word ^ 0x7f7f7f7f7f7f7f7f
		if (diff-0x0101010101010101)&^diff&high != 0 {
			return true
		}
		b = b[8:]
	}
	for _, c := range b {
		if isJSONControlByte(c) {
			return true
		}
	}
	return false
}

func isJSONControlByte(b byte) bool {
	return b < 0x20 || b == 0x7f
}

func appendJSONUnicodeEscape(dst []byte, b byte) []byte {
	const hex = "0123456789abcdef"
	return append(dst, '\\', 'u', '0', '0', hex[b>>4], hex[b&0x0f])
}
