package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/klauspost/compress/zstd"
)

// codexRequestContentEncoding is the encoding the official Codex client uses
// for Responses request bodies sent to the ChatGPT Codex backend.
const codexRequestContentEncoding = "zstd"

// CodexHTTPTransfer is created only for requests classified as Codex text
// Responses by the gateway. The transport applies an override per physical
// send, after any body rewrites. Empty Encoding keeps the old zstd and host
// gzip switches intact. "identity" explicitly overrides both.
type CodexHTTPTransfer struct {
	AccountID      int64
	Encoding       string
	OriginalBytes  int64
	LegacyDuration time.Duration
}

type codexHTTPTransferKey struct{}

func WithCodexHTTPTransfer(ctx context.Context, transfer CodexHTTPTransfer) context.Context {
	return context.WithValue(ctx, codexHTTPTransferKey{}, &transfer)
}

func CodexHTTPTransferFromContext(ctx context.Context) *CodexHTTPTransfer {
	transfer, _ := ctx.Value(codexHTTPTransferKey{}).(*CodexHTTPTransfer)
	return transfer
}

func newCodexHTTPTransfer(req *http.Request, account *Account) *CodexHTTPTransfer {
	// A WS bridge may also carry a long-session policy, but it does not have
	// the POST admission marker that proves this is a Codex text request.
	if req == nil || codexHTTP(req.Context()) == nil || !CodexLongSessionObserved(req.Context()) || req.URL == nil || req.Method != http.MethodPost ||
		account == nil || !account.IsOpenAI() || (!account.UsesOpenAICodexProtocol() && !account.IsOpenAIApiKey()) ||
		account.GetExtraString("openai_display_provider") == PlatformGemini {
		return nil
	}
	path := strings.TrimSuffix(req.URL.Path, "/")
	if !strings.HasSuffix(path, "/responses") && !strings.HasSuffix(path, "/responses/compact") {
		return nil
	}
	transfer := &CodexHTTPTransfer{AccountID: account.ID, OriginalBytes: req.ContentLength}
	if CodexLongSessionActive(req.Context()) {
		switch mode := strings.ToLower(strings.TrimSpace(account.GetExtraString("codex_long_session_compression"))); mode {
		case "off":
			transfer.Encoding = "identity"
		case "auto":
			// API compatibility alone does not imply an upstream supports
			// compressed uploads. Native /compact is a distinct endpoint.
			transfer.Encoding = "identity"
			if account.UsesOpenAICodexProtocol() && isCodexResponsesUpstreamRequest(req) {
				transfer.Encoding = codexRequestContentEncoding
			}
		case "gzip", "zstd":
			transfer.Encoding = mode
		}
	}
	return transfer
}

// codexRequestZstdEncoder is shared by all requests. EncodeAll is safe for
// concurrent use; SpeedDefault corresponds to zstd level 3, the level used by
// the official Codex client.
var codexRequestZstdEncoder = sync.OnceValues(func() (*zstd.Encoder, error) {
	return zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault))
})

// codexResponsesEndpoint is the parsed form of chatgptCodexURL.
var codexResponsesEndpoint = sync.OnceValue(func() *url.URL {
	parsed, err := url.Parse(chatgptCodexURL)
	if err != nil {
		panic(fmt.Sprintf("invalid chatgptCodexURL %q: %v", chatgptCodexURL, err))
	}
	return parsed
})

// isCodexResponsesUpstreamRequest reports whether req targets the ChatGPT Codex
// Responses endpoint itself. Sub-paths such as /compact are left unchanged.
func isCodexResponsesUpstreamRequest(req *http.Request) bool {
	if req == nil || req.URL == nil || req.Method != http.MethodPost {
		return false
	}
	endpoint := codexResponsesEndpoint()
	return strings.EqualFold(req.URL.Scheme, endpoint.Scheme) &&
		strings.EqualFold(req.URL.Host, endpoint.Host) &&
		strings.TrimSuffix(req.URL.Path, "/") == endpoint.Path
}

// Both Responses builders have the final immutable slice at this point.
// Each replay gets an independent cursor. Later rewrites (including Lite
// compatibility and compression) must replace GetBody with their own bytes.
func useOpenAIReplayBytes(req *http.Request, body []byte) {
	if len(body) == 0 || req.GetBody == nil || req.ContentLength != int64(len(body)) {
		return
	}
	req.GetBody = func() (io.ReadCloser, error) { return httputil.NewPrereadBody(body), nil }
}

// applyCodexRequestCompression compresses the final body of an upstream request
// to the ChatGPT Codex Responses endpoint with zstd when the account enables it,
// as the official Codex client does when signed in with ChatGPT. It must run
// after every step that reads or rewrites the request body. Requests that
// already carry a Content-Encoding, have no body, or target other endpoints are
// left unchanged.
func applyCodexRequestCompression(req *http.Request, account *Account) error {
	if !account.IsCodexRequestCompressionEnabled() || !isCodexResponsesUpstreamRequest(req) {
		return nil
	}
	if req.GetBody == nil || strings.TrimSpace(req.Header.Get("Content-Encoding")) != "" {
		return nil
	}

	bodyReader, err := req.GetBody()
	if err != nil {
		return fmt.Errorf("read codex request body for compression: %w", err)
	}
	body, err := httputil.ReadReplayBody(bodyReader)
	if err != nil {
		return fmt.Errorf("read codex request body for compression: %w", err)
	}
	if len(body) == 0 {
		return nil
	}

	encoder, err := codexRequestZstdEncoder()
	if err != nil {
		return fmt.Errorf("create zstd encoder: %w", err)
	}
	compressed := encoder.EncodeAll(body, make([]byte, 0, len(body)/4))

	if req.Body != nil {
		_ = req.Body.Close()
	}
	req.Body = io.NopCloser(bytes.NewReader(compressed))
	req.ContentLength = int64(len(compressed))
	useOpenAIReplayBytes(req, compressed)
	req.Header.Del("Content-Length")
	req.Header.Set("Content-Encoding", codexRequestContentEncoding)
	return nil
}
