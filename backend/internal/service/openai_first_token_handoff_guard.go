package service

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/tidwall/gjson"
)

// firstTokenHandoffMovable checks a new turn only when the previous account
// has a timeout streak. It must never authorize replay of the current POST.
func firstTokenHandoffMovable(body []byte) bool {
	if len(body) > 50<<20 || !utf8.Valid(body) || !json.Valid(body) {
		return false
	}
	shape := firstTokenHandoffShape(body)
	if len(shape) == 0 {
		return false
	}
	if _, conflict := requestmodel.ConflictingField("application/json", shape); conflict {
		return false
	}
	root := parseRawJSONView(shape)
	if !root.IsObject() || CodexCompactionHint(shape) || !firstTokenHandoffReferencesSafe(root) {
		return false
	}
	if tools := root.Get("tools"); tools.Exists() {
		if !tools.IsArray() {
			return false
		}
		ok := true
		tools.ForEach(func(_, tool gjson.Result) bool {
			switch tool.Get("type").Str {
			case "function", "custom":
				ok = strings.TrimSpace(tool.Get("name").Str) != ""
			case "web_search", "web_search_preview":
			default:
				ok = false
			}
			return ok
		})
		if !ok {
			return false
		}
	}
	// Reuse the existing message, text part and ordered call/output checks.
	return FirstTokenTurnMovable(shape)
}

// Produce a bounded, inspection-only view of validated JSON. GJSON decodes
// escaped strings even when reading adjacent fields. Keep identifiers, keys,
// types and nesting intact, but skip large payload strings such as a 26 MiB
// tool log. The forwarded bytes are never modified or retained.
func firstTokenHandoffShape(body []byte) []byte {
	const maxShape = 1 << 20
	var out, key []byte
	last, depth, nodes := 0, 0, 0
	for i := 0; i < len(body); i++ {
		switch body[i] {
		case '{', '[':
			depth++
			nodes++
		case '}', ']':
			depth--
		case ',':
			nodes++
		case '"':
			start := i + 1
			// json.Valid has already checked the closing quote and escapes.
			for i = start; body[i] != '"'; i++ {
				if body[i] == '\\' {
					i++
				}
			}
			value := body[start:i]
			tail := bytes.TrimLeft(body[i+1:], " \t\r\n")
			if len(tail) > 0 && tail[0] == ':' {
				if len(value) > 256 {
					return nil
				}
				key = value
			} else if len(value) > 512 {
				if start-last+len(out)+1 > maxShape {
					return nil
				}
				prefix := bytes.TrimRight(body[:start-1], " \t\r\n")
				if len(prefix) == 0 || prefix[len(prefix)-1] != ':' {
					return nil
				}
				switch string(key) {
				case "input":
					// Never turn empty input into a valid user prompt.
					trimmed := bytes.TrimSpace(value)
					if len(trimmed) == 0 || trimmed[0] == '\\' {
						return nil
					}
				case "instructions", "text", "content", "arguments", "output", "description":
				default:
					return nil
				}
				out = append(out, body[last:start]...)
				out = append(out, 'x')
				last = i
			}
		}
		if depth > 32 || nodes > 16384 || len(out)+i+1-last > maxShape {
			return nil
		}
	}
	if last == 0 {
		return body
	}
	return append(out, body[last:]...)
}

// Hosted state can appear in tool definitions as well as in history. A
// conservative false negative keeps the original sticky account.
func firstTokenHandoffReferencesSafe(v gjson.Result) bool {
	if v.Type != gjson.JSON {
		return true
	}
	ok := true
	v.ForEach(func(k, child gjson.Result) bool {
		switch strings.ToLower(k.Str) {
		case "id", "previous_response_id", "conversation", "conversation_id", "response_id", "item_id", "item_reference",
			"encrypted_content", "compaction_trigger", "file_id", "file_ids", "vector_store_id", "vector_store_ids",
			"container_id", "image_url", "file_url", "file_data", "attachments", "audio", "turn_state", "x-codex-turn-state", "thread_id":
			ok = false
		case "type":
			switch strings.ToLower(child.Str) {
			case "item_reference", "compaction", "compaction_trigger", "compaction_summary",
				"input_image", "input_file", "input_audio", "reasoning", "file_search", "code_interpreter":
				ok = false
			}
		case "status":
			if child.Type == gjson.String && child.Str != "completed" {
				ok = false
			}
		}
		ok = ok && firstTokenHandoffReferencesSafe(child)
		return ok
	})
	return ok
}
