package service

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/tidwall/gjson"
)

// Busy workers must not turn an optional optimization into a request queue.
var codexImageWorkers = make(chan struct{}, 2)

// ReduceCodexHistoryImages makes a smaller copy for forwarding. It never edits
// the incoming bytes, deletes images, or calls a model. The caller checks HTTP
// integrity headers, client eligibility, route and ordinary request limits.
// The returned reason is a fixed label suitable for counters.
func ReduceCodexHistoryImages(ctx context.Context, body []byte, targetBytes int64) (out []byte, reduced int, reason string) {
	if targetBytes <= 0 || int64(len(body)) < targetBytes || !bytes.Contains(body, []byte("data:image/")) {
		return body, 0, "unchanged"
	}
	if ctx.Err() != nil {
		return body, 0, "canceled"
	}
	if len(body) > httputil.MaxExplicitDecodedBodySize {
		return body, 0, "protected"
	}
	select {
	case codexImageWorkers <- struct{}{}:
		defer func() { <-codexImageWorkers }()
	default:
		return body, 0, "busy"
	}

	// Candidate URLs borrow body. Bound bookkeeping, decoder work and the
	// string replacements separately from the final handler-owned allocation.
	work, release := httputil.WithRequestBodyMemoryScope(ctx)
	defer release()
	if httputil.ReserveRequestBodyMemory(work, 2<<20) != nil {
		return body, 0, "budget"
	}
	images, safe := codexHistoricalScreenshots(ctx, body)
	if ctx.Err() != nil {
		return body, 0, "canceled"
	}
	if !safe {
		return body, 0, "protected"
	}
	slices.SortStableFunc(images, func(a, b gjson.Result) int { return len(b.Raw) - len(a.Raw) })
	var edits []jsonSpanEdit
	size := int64(len(body))
	pixels := 64_000_000
	for _, url := range images[:min(32, len(images))] {
		if size < targetBytes || pixels == 0 {
			break
		}
		if ctx.Err() != nil {
			return body, 0, "canceled"
		}
		replacement, err := codexImagePreview(work, url.Str, &pixels)
		if err != nil {
			return body, 0, "budget"
		}
		if replacement == "" || len(replacement) >= len(url.Raw) {
			continue
		}
		edit, ok := newJSONSpanEdit(url, replacement)
		if !ok {
			return body, 0, "protected"
		}
		edits = append(edits, edit)
		size -= int64(len(url.Raw) - len(replacement))
	}
	if ctx.Err() != nil {
		return body, 0, "canceled"
	}
	if len(edits) == 0 {
		return body, 0, "unchanged"
	}
	if httputil.ReserveRequestBodyMemory(ctx, size) != nil {
		return body, 0, "budget"
	}
	out, ok := applyJSONSpanEdits(body, edits)
	if !ok {
		httputil.ReleaseRequestBodyMemory(ctx, size)
		return body, 0, "protected"
	}
	return out, len(edits), "reduced"
}

// CodexHistoryPrefixProtected looks only at complete fields and items from
// a bounded prefix. A positive result means that the existing screenshot
// reducer would refuse the history even if there are more tools at the end.
// Missing, truncated or unfamiliar fields can never authorize a rewrite.
func CodexHistoryPrefixProtected(prefix []byte) bool {
	d := json.NewDecoder(bytes.NewReader(prefix))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return false
	}
	var raw json.RawMessage
	for fields := 0; fields < 96 && d.More(); fields++ {
		tok, err := d.Token()
		if err != nil {
			return false
		}
		key, ok := tok.(string)
		if !ok {
			return false
		}
		if codexImageProtectedKey(key) {
			return true
		}
		if key != "input" {
			if d.Decode(&raw) != nil {
				return false
			}
			continue
		}
		if t, err := d.Token(); err != nil || t != json.Delim('[') {
			return false
		}
		for i := 0; i < 128 && d.More(); i++ {
			if d.Decode(&raw) != nil {
				return false
			}
			item := parseRawJSONView(raw)
			if !codexImageObjectSafe(raw, item) {
				return true
			}
		}
		return false
	}
	return false
}

func codexImageProtectedKey(key string) bool {
	switch key {
	case "encrypted_content", "signature", "thought_signature", "digest", "compaction", "compaction_trigger",
		"previous_response_id", "conversation", "conversation_id", "context_management":
		return true
	}
	return false
}

// Inspect only validated objects. Do not materialize large string members
// merely to detect duplicate keys or opaque state. Reject escaped identifiers
// so a second decoder cannot pair different calls.
func codexImageObjectSafe(body []byte, obj gjson.Result) bool {
	if !obj.IsObject() || obj.Index < 0 || obj.Index > len(body)-len(obj.Raw) {
		return false
	}
	seen := make(map[string]bool)
	return visitOpenAIResponsesOrphanPrecheckFields(body[obj.Index:obj.Index+len(obj.Raw)], func(k, v []byte) bool {
		if len(k) > 128 || len(seen) >= 96 {
			return false
		}
		key := string(k[1 : len(k)-1])
		if seen[key] {
			return false
		}
		seen[key] = true
		if codexImageProtectedKey(key) {
			return false
		}
		switch key {
		case "type", "call_id", "status", "role", "model", "request_kind":
			return len(v) <= 512 && v[0] == '"' && bytes.IndexByte(v, '\\') < 0
		case "output", "input":
			// Avoid materializing a large escaped text result just to learn
			// whether the field is an array of tool output parts.
			return len(v) <= 256<<10 || v[0] != '"' || bytes.IndexByte(v, '\\') < 0
		case "image_url":
			return bytes.IndexByte(v, '\\') < 0
		}
		return true
	})
}

// Calls remain one batch until all parallel outputs have arrived. A new user
// message closes the preceding turn. Both boundaries must be passed before an
// image is eligible. Even a remote image protects its entire latest batch.
func codexHistoricalScreenshots(ctx context.Context, body []byte) ([]gjson.Result, bool) {
	if !json.Valid(body) {
		return nil, false
	}
	root := parseRawJSONView(body)
	if !codexImageObjectSafe(body, root) || !IsCodexTextBody(root.Get("model").Str, body) || CodexCompactionHint(body) {
		return nil, false
	}
	input := root.Get("input")
	if !input.IsArray() {
		return nil, false
	}

	var candidates []gjson.Result
	var turnStart, batchStart, latestBatchStart, pending, items int
	// An empty expected output marks an already consumed ID.
	calls := make(map[string]string)
	safe := true
	input.ForEach(func(_, item gjson.Result) bool {
		items++
		if items > 8192 || ctx.Err() != nil || !codexImageObjectSafe(body, item) {
			safe = false
			return false
		}
		if status := item.Get("status"); status.Exists() && status.Str != "completed" {
			safe = false
			return false
		}
		kind := item.Get("type").Str
		id := item.Get("call_id").Str
		if kind != "" && kind != "message" && item.Get("role").Exists() {
			safe = false
			return false
		}
		switch kind {
		case "", "message":
			role := item.Get("role").Str
			safe = pending == 0 && (role == "user" || role == "assistant" || role == "developer" || role == "system")
			if role == "user" {
				turnStart = len(candidates)
			}
		case "reasoning":
			// Opaque reasoning and signed items were already excluded.
		case "function_call", "custom_tool_call":
			_, seen := calls[id]
			if seen || id == "" || id != strings.TrimSpace(id) || len(calls) >= 2048 {
				safe = false
				return false
			}
			if pending == 0 {
				batchStart = len(candidates)
			}
			calls[id] = kind + "_output"
			pending++
		case "function_call_output", "custom_tool_call_output":
			if calls[id] != kind {
				safe = false
				return false
			}
			calls[id] = ""
			pending--
			output := item.Get("output")
			if output.Type == gjson.String {
				return true
			}
			if !output.IsArray() {
				safe = false
				return false
			}
			output.ForEach(func(_, part gjson.Result) bool {
				items++
				if items > 8192 || !codexImageObjectSafe(body, part) {
					safe = false
					return false
				}
				switch part.Get("type").Str {
				case "input_text":
					return true
				case "input_image":
					latestBatchStart = batchStart
					url := part.Get("image_url")
					if url.Type != gjson.String || url.Str == "" || part.Get("file_id").Exists() {
						safe = false
						return false
					}
					if (strings.HasPrefix(url.Str, codexPNGPrefix) || strings.HasPrefix(url.Str, codexJPEGPrefix)) &&
						filteredObject(part, "type", "image_url", "detail") {
						candidates = append(candidates, url)
					}
				default:
					safe = false
				}
				return safe
			})
		default:
			safe = false
		}
		return safe
	})
	return candidates[:min(turnStart, latestBatchStart)], safe && pending == 0
}

// Never rewrite mixed or externally managed pools. Listing failures preserve
// the original request and all existing size checks.
func (s *OpenAIGatewayService) CanResizeCodexHistory(ctx context.Context, groupID *int64) bool {
	if groupID == nil || *groupID <= 0 || s == nil {
		return false
	}
	candidates, err := s.listSchedulableAccounts(ctx, groupID, PlatformOpenAI)
	if err != nil || len(candidates) == 0 {
		return false
	}
	for i := range candidates {
		if !s.CanResizeCodexAccount(&candidates[i]) {
			return false
		}
	}
	return true
}

func (s *OpenAIGatewayService) CanResizeCodexAccount(a *Account) bool {
	return a != nil && a.Platform == PlatformOpenAI && (a.Type == AccountTypeAPIKey || a.IsOpenAIOAuthLike()) &&
		!a.IsOpenAIPassthroughEnabled() && !a.IsExcelBPSEnabled() && !a.IsOpenAIAgentIdentity() &&
		!a.IsOpenAIPersonalAccessToken() && !s.IsOpenAIOAuthRoutedToPlugin(a)
}
