//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func codexHistoryTestURL(t *testing.T, prefix string, width int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, width/4))
	// A repeatable, detailed pattern makes the preview smaller even when
	// the original encoder applies better compression.
	var state uint32 = 99
	for i := range img.Pix {
		state = state*1664525 + 1013904223
		img.Pix[i] = byte(state >> 24)
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	var buf bytes.Buffer
	if prefix == codexPNGPrefix {
		require.NoError(t, png.Encode(&buf, img))
	} else {
		require.NoError(t, jpeg.Encode(&buf, img, &jpeg.Options{Quality: 97}))
	}
	return prefix + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func codexHistoryTestBody(oldURL, recentURL string) []byte {
	return []byte(fmt.Sprintf(`  {"model": "gpt-6.3-astra", "input":[
		{"role":"user","content":[{"type":"input_image","image_url":"%s"}]},
		{"type":"function_call","call_id":"a","name":"capture","arguments":"{}"},
		{"type":"function_call_output","call_id":"a","output":[{"type":"input_text","text":"ok"},{"type":"input_image","image_url":"%s","detail":"high"}]},
		{"type":"custom_tool_call","call_id":"b","name":"snap","input":"page"},
		{"type":"function_call","call_id":"c","name":"capture","arguments":"{}"},
		{"type":"function_call_output","call_id":"c","output":[{"type":"input_image","image_url":"%s"}]},
		{"type":"custom_tool_call_output","call_id":"b","output":[{"type":"input_image","image_url":"%s"}]},
		{"role":"user","content":"next"}
	]} `, oldURL, oldURL, recentURL, recentURL))
}

func TestCodexLongSessionReduceHistoryImages(t *testing.T) {
	for _, prefix := range []string{codexPNGPrefix, codexJPEGPrefix} {
		t.Run(prefix, func(t *testing.T) {
			url := codexHistoryTestURL(t, prefix, 1024)
			body := codexHistoryTestBody(url, url)
			if prefix == codexJPEGPrefix {
				body = bytes.Replace(body, []byte(`"function_call","call_id":"a","name":"capture","arguments":"{}"`),
					[]byte(`"custom_tool_call","call_id":"a","name":"capture","input":"page"`), 1)
				body = bytes.Replace(body, []byte(`"function_call_output"`), []byte(`"custom_tool_call_output"`), 1)
			}
			original := bytes.Clone(body)
			const limit = 64 << 20
			ctx, release := httputil.WithRequestBodyMemoryBudget(context.Background(), httputil.NewBodyMemoryBudget(limit))
			defer release()
			out, n, reason := ReduceCodexHistoryImages(ctx, body, 1)
			require.Equal(t, "reduced", reason)
			require.Equal(t, 1, n)
			require.Less(t, len(out), len(body))
			require.True(t, bytes.Equal(body, original))
			replacement := gjson.GetBytes(out, "input.2.output.1.image_url").Str
			require.True(t, strings.HasPrefix(replacement, prefix))
			raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(replacement, prefix))
			require.NoError(t, err)
			config, _, err := image.DecodeConfig(bytes.NewReader(raw))
			require.NoError(t, err)
			require.Equal(t, 768, config.Width)
			require.Equal(t, 192, config.Height)
			// The same bytes occur four times. Only the old tool occurrence
			// can change, even with parallel outputs arriving out of order.
			want := bytes.Replace(original, []byte(`"text":"ok"},{"type":"input_image","image_url":"`+url),
				[]byte(`"text":"ok"},{"type":"input_image","image_url":"`+replacement), 1)
			require.True(t, bytes.Equal(want, out))
			require.NoError(t, httputil.ReserveRequestBodyMemory(ctx, limit-int64(len(out))))
			require.ErrorIs(t, httputil.ReserveRequestBodyMemory(ctx, 1), httputil.ErrRequestBodyMemoryBudget)
		})
	}
}

func TestCodexLongSessionReduceLargestFirstAndProtectCurrentTurn(t *testing.T) {
	small := codexHistoryTestURL(t, codexJPEGPrefix, 960)
	large := codexHistoryTestURL(t, codexPNGPrefix, 1024)
	body := codexHistoryTestBody(small, small)
	body = bytes.Replace(body, []byte(`{"type":"input_text","text":"ok"}`),
		[]byte(`{"type":"input_image","image_url":"`+large+`"}`), 1)
	out, n, _ := ReduceCodexHistoryImages(context.Background(), body, int64(len(body)))
	require.Equal(t, 1, n)
	require.False(t, bytes.Contains(out, []byte(large)))
	require.Equal(t, 4, bytes.Count(out, []byte(small)))
	// Without the new user message all tool batches are still in the current turn.
	current := bytes.Replace(body, []byte(`{"role":"user","content":"next"}`), []byte(`{"role":"assistant","content":"ok"}`), 1)
	unchanged, n, _ := ReduceCodexHistoryImages(context.Background(), current, 1)
	require.Zero(t, n)
	require.Same(t, &current[0], &unchanged[0])
}

func TestCodexLongSessionProtectAmbiguousImageHistory(t *testing.T) {
	original := string(codexHistoryTestBody(codexHistoryTestURL(t, codexJPEGPrefix, 960), "https://example.invalid/latest"))
	for _, mutation := range [][2]string{
		{`"input":[`, `"input":[],"input":[`},
		{`"input":[`, `"previous_response_id":"resp_1","input":[`},
		{`"input":[`, `"signature":"signed","input":[`},
		{`"input":[`, `"input":[{"type":"reasoning","encrypted_content":"secret"},`},
		{`"input":[`, `"input":[{"type":"compaction_trigger"},`},
		{`"input":[`, `"input":[{"type":"item_reference","id":"a"},`},
		{`"input":[`, `"input":[{"type":"function_call","call_id":"unanswered"},`},
		{`"call_id":"a"`, `"call_id":"a","call_id":"b"`},
		{`"call_id":"a"`, `"call_id":"missing"`},
		{`"function_call_output"`, `"custom_tool_call_output"`},
		{`"call_id":"c"`, `"call_id":"a"`},
		{`"call_id":"c"`, `"call_id":"c","status":"in_progress"`},
		{`"gpt-6.3-astra"`, `"gpt-image-2"`},
		{`"model":`, `"model"`},
	} {
		body := []byte(strings.Replace(original, mutation[0], mutation[1], 1))
		out, n, reason := ReduceCodexHistoryImages(context.Background(), body, 1)
		require.Equal(t, "protected", reason, mutation[1])
		require.Zero(t, n)
		require.Same(t, &body[0], &out[0])
	}
}

func TestCodexLongSessionImageBudget(t *testing.T) {
	body := codexHistoryTestBody(codexHistoryTestURL(t, codexJPEGPrefix, 960), "https://example.invalid/latest")
	ctx, release := httputil.WithRequestBodyMemoryBudget(context.Background(), httputil.NewBodyMemoryBudget(4<<20))
	defer release()
	out, n, reason := ReduceCodexHistoryImages(ctx, body, 1)
	require.Equal(t, "budget", reason)
	require.Zero(t, n)
	require.Same(t, &body[0], &out[0])
	require.NoError(t, httputil.ReserveRequestBodyMemory(ctx, 4<<20))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, reason = ReduceCodexHistoryImages(ctx, body, 1)
	require.Equal(t, "canceled", reason)
}

func TestCodexLongSessionSkipUnsafePreviews(t *testing.T) {
	valid := codexHistoryTestURL(t, codexPNGPrefix, 1024)
	for _, url := range []string{
		codexPNGPrefix + "%%%",
		codexHistoryTestURL(t, codexPNGPrefix, 64),
		codexJPEGPrefix + strings.TrimPrefix(valid, codexPNGPrefix),
		valid[:len(valid)-16],
	} {
		remaining := 1_000_000
		preview, err := codexImagePreview(context.Background(), url, &remaining)
		require.NoError(t, err)
		require.Empty(t, preview)
	}
	remaining := 100
	preview, err := codexImagePreview(context.Background(), valid, &remaining)
	require.NoError(t, err)
	require.Empty(t, preview)
}
