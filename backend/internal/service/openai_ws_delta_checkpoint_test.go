package service

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIWSDeltaRecorderTerminalOutputBaseline(t *testing.T) {
	recorder := &openAIWSDeltaRecorder{}
	recorder.observe([]byte(`{"type":"response.completed","response":{"id":"resp_terminal","status":"completed","output":[{"type":"function_call","id":"fc_one","call_id":"call_one","name":"lookup","arguments":"{}"}]}}`))
	input := []json.RawMessage{json.RawMessage(`{"type":"message","role":"user","content":"lookup"}`)}
	chain, changed := recorder.finalize(1, "fp", openAIWSDeltaItemsHash(input), nil)
	require.True(t, changed)
	require.NotNil(t, chain)
	require.Len(t, chain.BaselineHashes, 2, "a terminal-only tool call is part of the anchored context")
	current := append(input,
		json.RawMessage(`{"type":"function_call","id":"fc_one","call_id":"call_one","name":"lookup","arguments":"{}"}`),
		json.RawMessage(`{"type":"function_call_output","call_id":"call_one","output":"found"}`))
	decision := resolveOpenAIWSDelta(chain, 1, "fp", current)
	require.True(t, decision.Delta, decision.Reason)
	require.Len(t, decision.TailItems, 1, "do not resend the anchored tool call as new input")
}

func TestOpenAIWSDeltaRecorderRejectsConflictingOrFailedCompletion(t *testing.T) {
	for _, terminal := range []string{
		`{"type":"response.completed","response":{"id":"resp_bad","status":"failed","output":[]}}`,
		`{"type":"response.completed","response":{"id":"resp_bad","error":{"code":"bad"},"output":[]}}`,
		`{"type":"response.completed","response":{"id":"resp_bad","output":[{"type":"message","id":"msg_one","role":"assistant","content":"changed"}]}}`,
	} {
		t.Run(terminal, func(t *testing.T) {
			recorder := &openAIWSDeltaRecorder{}
			recorder.observe([]byte(`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_one","role":"assistant","content":"first"}}`))
			recorder.observe([]byte(terminal))
			chain, _ := recorder.finalize(1, "fp", nil, nil)
			require.Nil(t, chain, "ambiguous/failed output must not establish a continuation checkpoint")
		})
	}
}

func TestOpenAIWSDeltaWireItemsKeepPayloadMutation(t *testing.T) {
	body := []byte(`{"input":[{"type":"message","role":"user","content":"original"}]}`)
	current := []any{map[string]any{"type": "message", "role": "user", "content": "changed"}}
	items := openAIWSDeltaWireItems(body, current)
	require.Len(t, items, 1)
	require.JSONEq(t, `{"type":"message","role":"user","content":"changed"}`, string(items[0]), "equal lengths do not imply equivalent logical input")
}

func TestOpenAIWSDeltaUnknownParameterChangeUsesFullInput(t *testing.T) {
	payload := map[string]any{"model": "gpt-test", "truncation": "disabled"}
	before := openAIWSDeltaFieldsFingerprint(payload)
	payload["truncation"] = "auto"
	require.NotEqual(t, before, openAIWSDeltaFieldsFingerprint(payload), "unknown request properties may alter context")
}

func TestOpenAIWSDeltaPreservesNativeIdentityAndLateToolMetadata(t *testing.T) {
	base := json.RawMessage(`{"type":"function_call_output","id":"fco_one","call_id":"call_one","output":"ok","name":null,"namespace":null,"internal_chat_message_metadata_passthrough":{"turn_id":"first","create_time":1}}`)
	replay := json.RawMessage(`{"type":"function_call_output","id":"fco_one","call_id":"call_one","output":"ok","internal_chat_message_metadata_passthrough":{"turn_id":"next","create_time":2}}`)
	require.Equal(t, openAIWSDeltaItemHash(base), openAIWSDeltaItemHash(replay), "nullable and tracing fields do not change native model history")
	for _, changed := range []string{
		`{"type":"function_call_output","id":"fco_other","call_id":"call_one","output":"ok"}`,
		`{"type":"function_call_output","id":"fco_one","call_id":"call_other","output":"ok"}`,
		`{"type":"function_call_output","id":"fco_one","call_id":"call_one","output":"ok","internal_chat_message_metadata_passthrough":{"executed_tool_calls":[{"name":"lookup","arguments":{},"tool_result_metadata":{"late":true}}]}}`,
	} {
		require.NotEqual(t, openAIWSDeltaItemHash(replay), openAIWSDeltaItemHash(json.RawMessage(changed)))
	}
}

func TestOpenAIWSDeltaEmptyTailIsAnArray(t *testing.T) {
	input := []json.RawMessage{json.RawMessage(`{"type":"message","role":"user","content":"hello"}`)}
	chain := &openAIWSDeltaChainState{ResponseID: "resp_same", AccountID: 1, FieldsFP: "fp", BaselineHashes: openAIWSDeltaItemsHash(input)}
	decision := resolveOpenAIWSDelta(chain, 1, "fp", input)
	require.True(t, decision.Delta, decision.Reason)
	tail, err := json.Marshal(decision.TailItems)
	require.NoError(t, err)
	require.Equal(t, "[]", string(tail), "Codex permits equality with the baseline, including prewarm")
}

func TestOpenAIWSDeltaToolPairsAndCompactionBoundaries(t *testing.T) {
	user := json.RawMessage(`{"type":"message","role":"user","content":"hello"}`)
	call := json.RawMessage(`{"type":"function_call","id":"fc_one","call_id":"call_one","name":"lookup","arguments":"{}"}`)
	base := []json.RawMessage{user, call}
	checkpoint := &openAIWSDeltaChainState{ResponseID: "resp_tool", AccountID: 1, FieldsFP: "fp", BaselineHashes: openAIWSDeltaItemsHash(base)}
	for _, tail := range []string{
		`{"type":"message","role":"user","content":"missing result"}`,
		`{"type":"custom_tool_call_output","call_id":"call_one","output":"wrong kind"}`,
		`{"type":"function_call_output","call_id":"other_call","output":"wrong call"}`,
		`{"type":"function_call_output","call_id":"call_one","output":null}`,
		`{"type":"compaction_trigger"}`,
		`{"type":"item_reference","id":"fc_one"}`,
	} {
		items := append(append([]json.RawMessage{}, base...), json.RawMessage(tail))
		require.False(t, resolveOpenAIWSDelta(checkpoint, 1, "fp", items).Delta, tail)
	}
}

func TestOpenAIWSDeltaCheckpointInvalidatedByEveryWrite(t *testing.T) {
	for _, failed := range []bool{false, true} {
		captured := &openAIWSCaptureConn{closed: failed}
		conn := newOpenAIWSConn("checkpoint", 1, captured, nil)
		conn.deltaCheckpoint.Store(&openAIWSDeltaChainState{ResponseID: "resp_old"})
		conn.bindCodexWSAnchor("owner", "resp_old")
		require.True(t, conn.ownsCodexWSAnchor("owner", "resp_old"))
		require.False(t, conn.ownsCodexWSAnchor("other", "resp_old"))
		require.False(t, conn.ownsCodexWSAnchor("owner", "resp_other"))
		err := conn.writeJSON(map[string]any{"type": "response.create", "generate": false}, context.Background())
		if failed {
			require.Error(t, err)
		} else {
			require.NoError(t, err)
		}
		require.Nil(t, conn.deltaCheckpoint.Load(), "prewarm/native/failed writes all supersede the old socket checkpoint")
		require.False(t, conn.ownsCodexWSAnchor("owner", "resp_old"))
		_ = captured.Close()
	}
}

func TestOpenAIWSDeltaSmartScope(t *testing.T) {
	c, _ := httpBridgeContext("")
	body := []byte(`{"model":"gpt-5.1","input":[]}`)
	require.Empty(t, codexWSDeltaScope(c, body, "execution", ""), "no authenticated user")
	c.Set("api_key", &APIKey{ID: 123, UserID: 456})
	require.Empty(t, codexWSDeltaScope(c, body, "execution", ""), "no explicit HTTP session")
	native := codexWSDeltaScope(c, body, "socket", "gpt-5.1")
	require.NotEmpty(t, native)
	require.Equal(t, native, codexWSDeltaScope(c, []byte(`{"input":[],"previous_response_id":"resp_a"}`), "socket", "gpt-5.1"))
	require.NotEqual(t, native, codexWSDeltaScope(c, body, "other-socket", "gpt-5.1"))
	c.Request.Header.Set("session-id", "explicit-session")
	owner := codexWSDeltaScope(c, body, "execution", "")
	require.NotEmpty(t, owner)
	for _, changed := range []string{
		`{"model":"gpt-5.1","input":[],"stream_id":"worker"}`,
		`{"model":"gpt-5.1","input":[],"client_metadata":{"forked_from_thread_id":"fork"}}`,
		`{"model":"gpt-5.1","input":[],"client_metadata":{"parent_thread_id":"parent"}}`,
		`{"model":"gpt-5.1","input":[],"client_metadata":{"window_id":"other"}}`,
	} {
		scope := codexWSDeltaScope(c, []byte(changed), "execution", "")
		require.NotEmpty(t, scope)
		require.NotEqual(t, owner, scope)
	}
	for _, invalid := range []string{
		`{"model":"gpt-5.1","input":[],"previous_response_id":"resp_client"}`,
		`{"model":"gpt-5.1","input":[],"input":[]}`,
		`{"model":"gpt-5.1","input":[],"conversation":"conv"}`,
	} {
		require.Empty(t, codexWSDeltaScope(c, []byte(invalid), "execution", ""))
	}
}

func TestOpenAIWSDeltaSmartRejection(t *testing.T) {
	for _, event := range []string{
		`{"error":{"code":"previous_response_not_found"},"usage":{"input_tokens":5}}`,
		`{"error":{"code":"previous_response_not_found"},"response":{"output":[{}]}}`,
		`{"error":{"code":"previous_response_not_found","code":"server_error"}}`,
		`{"error":{"code":"previous_response_not_found"},"response":{"status":"completed"}}`,
	} {
		require.False(t, codexWSDeltaRejected([]byte(event), gjson.Get(event, "error")))
	}
	require.True(t, codexWSProtocolRejected([]byte(`{"error":{"code":"websocket_not_supported"}}`)))
	require.False(t, codexWSProtocolRejected([]byte(`{"error":{"message":"websocket unsupported"}}`)))
	require.False(t, codexWSProtocolRejected([]byte(`{"error":{"code":"upgrade_required"},"usage":{"input_tokens":5}}`)))
}

func TestOpenAIWSDeltaSmartHistoricalImagesAndToolOutput(t *testing.T) {
	// Synthetic Base64 text only. No image leaves this in-process comparison.
	const mib = 1 << 20
	image := `{"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,` + strings.Repeat("A", mib) + `"}]}`
	tool := `{"type":"function_call_output","call_id":"call_lookup","output":"` + strings.Repeat("x", 2*mib) + `"}`
	body := autoContinuationBody(true, image, image, autoContinuationCall, tool, autoContinuationAnswer, image)
	require.Equal(t, int64(2*mib), CodexHistoricalImageBytes(body))
	items := openAIWSExtractRawInputItems(body)
	require.Len(t, items, 8)
	baseline, reason := openAIWSDeltaInputSnapshot(items[:7])
	require.Empty(t, reason)
	checkpoint := &openAIWSDeltaChainState{ResponseID: "resp_images", AccountID: 1, FieldsFP: "fp", BaselineHashes: baseline}
	resolve := func() openAIWSDeltaDecision {
		hashes, why := openAIWSDeltaInputSnapshot(items)
		require.Empty(t, why)
		return resolveOpenAIWSDeltaWithHashes(checkpoint, 1, "fp", items, hashes)
	}
	decision := resolve()
	require.True(t, decision.Delta, decision.Reason)
	require.Len(t, decision.TailItems, 1)
	require.True(t, bytes.Equal(decision.TailItems[0], []byte(image)), "even an identical current screenshot must be sent in full")
	t.Logf("synthetic repetitive WS input: complete_json_bytes=%d new_image_item_bytes=%d", len(body), len(decision.TailItems[0]))
	for _, idx := range []int{2, 5} {
		original := items[idx]
		changed := bytes.Clone(original)
		changed[len(changed)/2] = 'B'
		items[idx] = changed
		require.False(t, resolve().Delta, "a changed screenshot or tool result must invalidate the prefix")
		items[idx] = original
	}
}
