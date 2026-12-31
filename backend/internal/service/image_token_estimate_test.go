package service

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func noisyPNGBase64ForTest(t *testing.T, w, h int) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	rng := rand.New(rand.NewSource(3))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.NRGBA{uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256)), 255})
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestEstimateInlineImageTokens(t *testing.T) {
	data := noisyPNGBase64ForTest(t, 700, 900)
	require.Greater(t, len(data), 1_000_000)
	require.Equal(t, int64(840), estimateInlineImageTokens(data))
	require.Equal(t, int64(840), estimateInlineImageTokens("data:image/png;base64,"+data))
	require.Equal(t, imageTokenFallback, estimateInlineImageTokens("UklGRiQAAABXRUJQVlA4IA=="))
	require.Equal(t, imageTokenMinimum, imageTokensForDimensions(10, 10))
	require.LessOrEqual(t, imageTokensForDimensions(8000, 8000), int64(imageTokenMaxPixels/imageTokenPixelDivisor+1))
}

func TestCodexSynthesisEstimatedTokensChargesImagesByPixels(t *testing.T) {
	data := noisyPNGBase64ForTest(t, 700, 900)
	responsesItem := map[string]any{
		"type": "message", "role": "user",
		"content": []any{
			map[string]any{"type": "input_text", "text": "describe"},
			map[string]any{"type": "input_image", "image_url": "data:image/png;base64," + data},
		},
	}
	claudeItem := json.RawMessage(`{"type":"message","role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + data + `"}}]}`)
	got := codexSynthesisEstimatedTokens([]any{responsesItem, claudeItem})
	require.Less(t, got, 3000, "naive len/4 would be ~%d", len(data)/2)
	require.Greater(t, got, 1680)

	// Context-window budget no longer rejects a small conversation with screenshots.
	_, _, err := codexSynthesisTrimToBudget([]any{responsesItem, claudeItem}, codexSynthContextLimits{Advertised: 200_000, Hard: 200_000}, nil)
	require.NoError(t, err)

	text := map[string]any{"type": "message", "role": "user", "content": "data: plain text"}
	raw, _ := json.Marshal(text)
	require.Equal(t, len(raw)/4+1, codexSynthesisEstimatedTokens([]any{text}))
}

// Keep the previous lookup-based classification as a test oracle. In
// particular, decoding into a map would lose the first of duplicate keys.
func legacyPayloadEstimateForTest(raw []byte) (int, int) {
	var payloadBytes, tokens, encrypted int
	checkEncrypted := bytes.Contains(raw, []byte(`"encrypted_content"`))
	var walk func(gjson.Result)
	walk = func(node gjson.Result) {
		if !node.IsObject() && !node.IsArray() {
			return
		}
		var media string
		if node.IsObject() {
			for _, field := range []string{"media_type", "mime_type", "mimeType"} {
				if v := node.Get(field); v.Type == gjson.String {
					media = strings.ToLower(v.String())
					break
				}
			}
		}
		base64Source := node.IsObject() && node.Get("type").String() == "base64"
		node.ForEach(func(key, child gjson.Result) bool {
			if child.Type != gjson.String {
				walk(child)
				return true
			}
			name, value := key.String(), child.String()
			if checkEncrypted && name == "encrypted_content" {
				encrypted += len(child.Raw)
			}
			if strings.HasPrefix(value, "data:image/") || (name == "data" && strings.HasPrefix(media, "image/") && value != "") {
				tokens += int(estimateInlineImageTokens(value))
			} else if isInlineBase64Blob(name, value, base64Source) {
				tokens += int(inlineBlobTokens(len(value)))
			} else {
				return true
			}
			payloadBytes += len(child.Raw)
			return true
		})
	}
	walk(gjson.ParseBytes(raw))
	return max(0, len(raw)-payloadBytes)/estimateBytesPerToken + tokens, encrypted
}

func TestEstimateJSONTokensAndEncryptedBytesMatchesLegacy(t *testing.T) {
	imageData := noisyPNGBase64ForTest(t, 24, 24)
	expand := strings.NewReplacer("$image", imageData, "$file", strings.Repeat("A", 9000))
	for _, tc := range []struct{ name, body string }{
		{"plain text", `{"role":"user","content":"hello 世界"}`},
		{"MIME follows payload", `{"data":"$image","mimeType":"IMAGE/png"}`},
		{"MIME precedence", `{"mimeType":"image/png","data":"$image","mime_type":"text/plain","media_type":"image/png"}`},
		{"non-image wins", `{"mime_type":"image/jpeg","media_type":"text/plain","data":"$image"}`},
		{"duplicate MIME", `{"media_type":"image/png","media_type":"text/plain","data":"$image"}`},
		{"null first MIME", `{"media_type":null,"media_type":"image/png","mime_type":"text/plain","data":"$image"}`},
		{"escaped metadata", `{"d\u0061ta":"$image","mi\u006de_type":"ima\u0067e\/png"}`},
		{"duplicate data", `{"data":"$image","media_type":"image/png","data":null,"d\u0061ta":"$image"}`},
		{"empty and malformed image", `{"data":"","data":"?","media_type":"image/png"}`},
		{"inline and remote URLs", `["data:image/png;base64,$image",{"image_url":"https://example.invalid/image.png"}]`},
		{"escaped URL", `{"url":"d\u0061ta\u003aimage\/png;base64,$image"}`},
		{"file fields", `[{"file_data":"$file"},{"file\u005fdata":"$file"},{"file_data":"short"}]`},
		{"file URL", `{"url":"data:application/pdf;base64,$file"}`},
		{"file type follows data", `{"source":{"data":"$file","type":"base64","media_type":"application/pdf"}}`},
		{"duplicate source type", `{"type":false,"data":"$file","type":"base64"}`},
		{"escaped encrypted key only", `{"encrypted\u005fcontent":"abc"}`},
		{"encrypted raw lengths", `{"encrypted_content":"a\u0062","encrypted\u005fcontent":"abc","encrypted_content":null}`},
		{"nested mixed history", `{"input":[{"encrypted_content":"$file"},{"data":"$image","media_type":"image/png"},{"output":[{"type":"base64","data":"$file"},{"encrypted_content":"x"}]}]}`},
		{"overlapping fields", `{"encrypted_content":"data:image/png;base64,$image"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := expand.Replace(tc.body)
			raw := []byte(body)
			require.True(t, json.Valid(raw))
			wantTokens, wantEncrypted := legacyPayloadEstimateForTest(raw)
			tokens, encrypted := estimateJSONTokensAndEncryptedBytes(raw)
			require.Equal(t, wantTokens, tokens)
			require.Equal(t, wantEncrypted, encrypted)

			// The reservation has a separate literal marker gate. Without a
			// marker it keeps every byte, including the last partial token.
			wantBytes := len(raw)
			if strings.Contains(body, ";base64,") || strings.Contains(body, `"base64"`) ||
				strings.Contains(body, `"file_data"`) || strings.Contains(body, `"encrypted_content"`) {
				wantBytes = max(0, wantTokens-wantEncrypted/estimateBytesPerToken) * estimateBytesPerToken
			}
			require.Equal(t, wantBytes, InflightEffectiveBodyBytes(raw))
		})
	}
}
