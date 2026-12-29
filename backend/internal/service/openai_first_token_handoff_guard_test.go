package service

import (
	"bytes"
	"crypto/sha256"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAIFirstTokenHandoffLargeToolLog(t *testing.T) {
	const prefix = `{"input":[{"role":"user","content":"review these logs"},{"type":"function_call","name":"read_log","arguments":"{}","call_id":"one"},{"type":"function_call_output","call_id":"one","output":"`
	const suffix = `"}],"stream":true}`
	// Reproduce a 25.7 MiB history with escaped strings. An eager unmarshal
	// would allocate a second copy of the entire log.
	line := []byte(`sample \"quoted\" line\n`)
	body := bytes.Repeat(line, 26989547/len(line))
	begin := (len(prefix) + len(line) - 1) / len(line) * len(line)
	end := (len(body) - len(suffix)) / len(line) * len(line)
	copy(body[begin-len(prefix):], prefix)
	copy(body[end:], suffix)
	body = body[begin-len(prefix) : end+len(suffix)]
	before := sha256.Sum256(body)
	require.False(t, FirstTokenTurnMovable(body), "same-turn replay must stay restricted")
	require.True(t, firstTokenHandoffMovable(body))
	require.Equal(t, before, sha256.Sum256(body))
	require.Less(t, len(firstTokenHandoffShape(body)), 512)
	body = append(body[:len(body)-1], `,"previous_response_id":"resp_123"}`...)
	require.False(t, firstTokenHandoffMovable(body), "the tail must be checked too")
}

func TestOpenAIFirstTokenHandoffGuard(t *testing.T) {
	for _, body := range []string{
		`{"input":"hello"}`,
		`{"messages":[{"role":"user","content":"hi"}]}`,
		`{"input":[{"role":"user","content":[{"type":"input_text","text":"hi"}]},{"type":"custom_tool_call","call_id":"q","name":"run","input":"test"},{"type":"custom_tool_call_output","call_id":"q","output":"ok"}],"tools":[{"type":"custom","name":"run"}]}`,
		`{"input":"sample ` + strings.Repeat(`\"file_id\" \n`, 1000) + `end"}`,
	} {
		require.True(t, firstTokenHandoffMovable([]byte(body)))
	}
	for name, body := range map[string]string{
		"truncated":       `{"input":"x"`,
		"duplicate":       `{"input":"ok","in\u0070ut":"bad"}`,
		"nested conflict": `{"input":"ok","tools":[{"type":"function","name":"a","name":"b"}]}`,
		"opaque history":  `{"input":[{"role":"user","content":"ok"},{"type":"compaction","encrypted_content":"opaque"}]}`,
		"trigger":         `{"input":[{"role":"user","content":"ok"},{"type":"compaction_trigger"}]}`,
		"summary":         `{"input":"ok","request_kind":"compaction"}`,
		"tool anchor":     `{"input":"ok","tools":[{"type":"function","name":"f","extra":{"nested":[{"fi\u006ce_id":"file_a"}]}}]}`,
		"tool container":  `{"input":"ok","tools":[{"type":"custom","name":"f","container_id":"ctr"}]}`,
		"hosted tool":     `{"input":"ok","tools":[{"type":"file_search"}]}`,
		"vector store":    `{"input":"ok","tools":[{"type":"function","name":"f","params":{"vector_store_ids":["vs"]}}]}`,
		"partial history": `{"input":[{"role":"user","content":"hi"},{"role":"assistant","content":"partial","status":"in_progress"}]}`,
		"item reference":  `{"input":[{"role":"user","content":[{"type":"input_text","text":"hi","extra":{"type":"item_reference"}}]}]}`,
		"unpaired call":   `{"input":[{"role":"user","content":"hi"},{"type":"function_call","name":"read","arguments":"{}","call_id":"c"}]}`,
		"unpaired output": `{"input":[{"role":"user","content":"hi"},{"type":"function_call_output","call_id":"c","output":"x"}]}`,
		"image":           `{"input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,AAAA"}]}]}`,
		"empty":           `{"input":"` + strings.Repeat(" ", 2000) + `"}`,
		"unknown schema":  `{"input":"x","extra":"` + strings.Repeat("x", 1000) + `"}`,
		"deep":            `{"input":"x","tools":` + strings.Repeat("[", 40) + strings.Repeat("]", 40) + `}`,
		"wide":            `{"input":"x","metadata":[` + strings.Repeat("0,", 17000) + `0]}`,
	} {
		t.Run(name, func(t *testing.T) {
			require.False(t, firstTokenHandoffMovable([]byte(body)))
		})
	}
}
