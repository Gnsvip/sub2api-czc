package service

import (
	"bytes"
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
	return count > triggers && (explicit || triggers == 1)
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
