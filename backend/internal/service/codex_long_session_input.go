package service

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/tidwall/gjson"
)

// Avoid materialising a second copy of the history or decoding image data.
// A data URL contributes the bytes of its Base64 payload, not decoded pixels.
// The most recent user message and everything after it is current-turn input.
func CodexHistoricalImageBytes(body []byte) int64 {
	if !bytes.Contains(body, []byte("data:image/")) && !JSONMayEscapePlainASCII(body) {
		return 0
	}
	var stats requestmodel.ResponseInputStats
	requestmodel.ConflictingFieldWithStats("application/json", body, &stats)
	return stats.HistoryImageBytes
}

// Only suppress a soft advisory. A hint can never raise a byte limit.
func CodexCompactionHint(body []byte) bool {
	return (bytes.Contains(body, []byte("request_kind")) || JSONMayEscapePlainASCII(body)) &&
		strings.EqualFold(parseRawJSONView(body).Get("request_kind").Str, "compaction")
}

// Client-generated summaries can use a normal Responses path. A hint may
// suppress an advisory or an optional rewrite, never admit an oversized turn.
// Do not parse an arbitrarily large stringified protocol envelope.
func ProtectCodexTurnMetadata(headers http.Header, body []byte) bool {
	protected := func(metadata gjson.Result) bool {
		return strings.EqualFold(metadata.Get("request_kind").Str, "compaction") ||
			metadata.Get("compaction").Exists() || metadata.Get("x-codex-turn-state").Exists()
	}
	skip := func(raw string) bool {
		return len(raw) > 64<<10 || !gjson.Valid(raw) || protected(gjson.Parse(raw))
	}
	for _, v := range headers.Values("x-codex-turn-metadata") {
		if skip(v) {
			return true
		}
	}
	if headers.Get("x-codex-turn-state") != "" || CodexCompactionHint(body) {
		return true
	}
	cm := parseRawJSONView(body).Get("client_metadata")
	if !cm.Exists() {
		return false
	}
	if !cm.IsObject() || len(cm.Raw) > 128<<10 || protected(cm) {
		return true
	}
	if m := cm.Get("x-codex-turn-metadata"); m.Exists() {
		if m.IsObject() {
			return protected(m)
		}
		return m.Type != gjson.String || skip(m.Str)
	}
	return false
}

// IsCodexTextModel is used after the handler has independently excluded
// image tools and video references on a small, ordinary turn.
func IsCodexTextModel(model string) bool {
	name := strings.ToLower(strings.TrimSpace(model))
	return (strings.HasPrefix(name, "gpt-") || strings.HasPrefix(name, "codex-") || name == "codex" || name == "o3" || name == "o4-mini") && !isOpenAIImageGenerationModel(name)
}

func IsCodexTextBody(model string, body []byte) bool {
	if !IsCodexTextModel(model) {
		return false
	}
	// The model is already parsed. A historical input_image alone is not a
	// declaration of image generation. Without tools or tool_choice there
	// is no reason to walk every item of a large history a second time.
	possibleTools := bytes.Contains(body, []byte(`"tools"`)) || bytes.Contains(body, []byte(`"tool_choice"`)) || bytes.Contains(body, jsonUnicodeEscapeBytes)
	if possibleTools && IsExplicitImageGenerationIntentValidated("/v1/responses", model, body) {
		return false
	}
	if openaivideo.MayContainVideoReference(body) {
		if _, matched, _ := openaivideo.Reference(body); matched {
			return false
		}
	}
	return true
}

// A keyword in a tool output, a nested type, request_kind and beta headers
// are not evidence of a remote compaction. Validate oversized bodies before
// permitting the larger envelope. Field ambiguity is still checked downstream.
func IsCodexRecoveryEnvelope(body []byte, explicit bool) bool {
	if !gjson.ValidBytes(body) {
		return false
	}
	root := parseRawJSONView(body)
	input := root.Get("input")
	if !input.IsArray() || !root.IsObject() {
		return false
	}
	count, triggers := 0, 0
	input.ForEach(func(_, item gjson.Result) bool {
		count++
		if item.IsObject() && item.Get("type").Str == "compaction_trigger" {
			triggers++
		}
		return true
	})
	return count > triggers && (explicit || (triggers == 1 && root.Get("stream").Type == gjson.True))
}

// CodexRetainedImagesKey identifies an already-compacted history whose user
// images alone exceed the configured ordinary limit. Do not include current
// text, or send this digest to a peer. Only the latest checkpoint and exact,
// ordered image bytes matter for a futile repeat of the same V2 operation.
func CodexRetainedImagesKey(body []byte, limit int64) ([32]byte, bool) {
	if int64(len(body)) <= limit || !bytes.Contains(body, []byte(`"encrypted_content"`)) ||
		!bytes.Contains(body, []byte("data:image/")) || !gjson.ValidBytes(body) {
		return [32]byte{}, false
	}
	root := parseRawJSONView(body)
	input := root.Get("input")
	if !input.IsArray() {
		return [32]byte{}, false
	}
	var checkpoint string
	var total int64
	var chunk [32 << 10]byte
	h := sha256.New()
	write := func(s string) {
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(s)))
		h.Write(size[:])
		for len(s) > 0 {
			n := copy(chunk[:], s)
			h.Write(chunk[:n])
			s = s[n:]
		}
	}
	write(root.Get("model").Str)
	input.ForEach(func(_, item gjson.Result) bool {
		if item.Get("type").Str == "compaction" {
			checkpoint = item.Get("encrypted_content").Str
		}
		if item.Get("role").Str != "user" {
			return true
		}
		content := item.Get("content")
		if content.IsArray() {
			content.ForEach(func(_, part gjson.Result) bool {
				if part.Get("type").Str == "input_image" {
					url := part.Get("image_url").Str
					if strings.HasPrefix(url, "data:image/") {
						total += int64(len(url))
						write(url)
					}
				}
				return true
			})
		}
		return true
	})
	if total <= limit || checkpoint == "" {
		return [32]byte{}, false
	}
	write(checkpoint)
	var digest [32]byte
	h.Sum(digest[:0])
	return digest, true
}

// WS messages are counted after WebSocket decompression. Never add them to
// HTTP wire bytes, or raise the per-connection allocation limit for recovery.
func CodexWSBodyAllowed(p CodexLongSessionPolicy, body []byte, model string) bool {
	if (p.Mode != "smart" && p.Mode != "observe") || !IsCodexTextBody(model, body) {
		return true
	}
	n := int64(len(body))
	s := CodexIngressSample{WebSocket: true, Decoded: n, Large: n >= p.StatsMiB<<20, Rejected: p.Mode == "smart" && n > p.HardMiB<<20}
	if s.Large {
		s.HistoryImages = CodexHistoricalImageBytes(body)
		s.Soft = n >= p.SoftMiB<<20 && !HasCompactionTriggerInInput(body)
	}
	s.Record(nil)
	return !s.Rejected
}
