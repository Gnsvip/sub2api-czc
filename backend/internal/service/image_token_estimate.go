package service

import (
	"bytes"
	"encoding/base64"
	"image"
	_ "image/gif"  // register GIF header decoder for image.DecodeConfig
	_ "image/jpeg" // register JPEG header decoder for image.DecodeConfig
	_ "image/png"  // register PNG header decoder for image.DecodeConfig
	"io"
	"math"
	"strings"

	"github.com/tidwall/gjson"
)

// Byte-length token heuristics must not be applied to inline image data: the
// model bills images by pixel area, not by base64 size.
const (
	estimateBytesPerToken        = 4
	imageTokenPixelDivisor       = 750
	imageTokenMaxLongEdge        = 2576
	imageTokenMaxPixels          = 3_750_000
	imageTokenFallback     int64 = 1600
	imageTokenMinimum      int64 = 85
)

// estimateInlineImageTokens approximates one inline image's input tokens from
// base64 data or a data: URL. Only the image header is decoded.
func estimateInlineImageTokens(data string) int64 {
	data = strings.TrimSpace(data)
	if strings.HasPrefix(data, "data:") {
		if idx := strings.IndexByte(data, ','); idx >= 0 {
			data = data[idx+1:]
		}
	}
	if data == "" {
		return 0
	}
	trimmed := strings.TrimRight(data, "=")
	var encoded io.Reader = strings.NewReader(trimmed)
	if rem := len(trimmed) % 4; rem != 0 {
		// Do not copy an entire screenshot to append one or two padding bytes.
		encoded = io.MultiReader(encoded, strings.NewReader("==="[:4-rem]))
	}
	cfg, _, err := image.DecodeConfig(base64.NewDecoder(base64.StdEncoding, encoded))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return imageTokenFallback
	}
	return imageTokensForDimensions(cfg.Width, cfg.Height)
}

func imageTokensForDimensions(width, height int) int64 {
	w, h := float64(width), float64(height)
	scale := 1.0
	if long := math.Max(w, h); long > imageTokenMaxLongEdge {
		scale = imageTokenMaxLongEdge / long
	}
	if pixels := w * h * scale * scale; pixels > imageTokenMaxPixels {
		scale *= math.Sqrt(imageTokenMaxPixels / pixels)
	}
	tokens := int64(w * scale * h * scale / imageTokenPixelDivisor)
	if tokens < imageTokenMinimum {
		tokens = imageTokenMinimum
	}
	return tokens
}

// estimateJSONTokensAndEncryptedBytes returns separate counts because the
// context budget rounds per item while the reservation rounds the whole body.
// All views are synchronous; no body, image or derived text is retained.
func estimateJSONTokensAndEncryptedBytes(raw []byte) (int, int) {
	// Preserve the old literal-key gate for encrypted replay data. Escaped
	// media fields/URLs must still take the full path.
	encrypted := bytes.Contains(raw, []byte("\"encrypted_content\""))
	if !encrypted && !bytes.Contains(raw, []byte("data:")) &&
		!bytes.Contains(raw, []byte("\"data\"")) && !bytes.Contains(raw, []byte("\"file_data\"")) &&
		!bytes.Contains(raw, []byte("\\u")) {
		return len(raw) / estimateBytesPerToken, 0
	}
	var stats inlinePayloadEstimate
	stats.scan(parseRawJSONView(raw))
	if !encrypted {
		stats.encryptedBytes = 0
	}
	return max(0, len(raw)-stats.payloadBytes)/estimateBytesPerToken + stats.tokens, stats.encryptedBytes
}

type inlinePayloadEstimate struct {
	payloadBytes, tokens, encryptedBytes int
}

func (s *inlinePayloadEstimate) addString(name string, raw gjson.Result, imageData, base64Data bool) {
	value := raw.Str
	switch {
	case strings.HasPrefix(value, "data:image/") || (imageData && value != ""):
		s.tokens += int(estimateInlineImageTokens(value))
	case isInlineBase64Blob(name, value, base64Data):
		s.tokens += int(inlineBlobTokens(len(value)))
	default:
		return
	}
	s.payloadBytes += len(raw.Raw)
}

// Walk each container once. In particular, looking up each possible MIME key
// separately with Get would rescan entire arrays of historical screenshots.
func (s *inlinePayloadEstimate) scan(node gjson.Result) {
	if !node.IsObject() && !node.IsArray() {
		return
	}
	var data gjson.Result
	var duplicateData, base64Data bool
	var seen uint8
	mediaPriority := 4
	var imageData bool
	node.ForEach(func(key, child gjson.Result) bool {
		name := key.Str
		// As with gjson.Get, the first occurrence of a metadata key wins,
		// including null. MIME field precedence is independent of key order.
		priority := 0
		switch name {
		case "type":
			if seen&1 == 0 {
				base64Data = child.Str == "base64"
				seen |= 1
			}
		case "media_type":
			priority = 1
		case "mime_type":
			priority = 2
		case "mimeType":
			priority = 3
		}
		if priority > 0 && priority < mediaPriority && seen&(1<<priority) == 0 {
			seen |= 1 << priority
			if child.Type == gjson.String {
				mediaPriority = priority
				imageData = strings.HasPrefix(strings.ToLower(child.Str), "image/")
			}
		}
		if child.Type != gjson.String {
			if child.Type == gjson.JSON {
				s.scan(child)
			}
			return true
		}
		switch name {
		case "encrypted_content":
			s.encryptedBytes += len(child.Raw)
		case "data":
			// Sibling metadata can appear after the payload.
			duplicateData = duplicateData || data.Type == gjson.String
			data = child
			return true
		}
		s.addString(name, child, false, false)
		return true
	})
	if duplicateData {
		// Preserve duplicate field behavior without retaining a list of
		// attacker-controlled size. Only ambiguous objects need a second pass.
		node.ForEach(func(key, child gjson.Result) bool {
			if key.Str == "data" && child.Type == gjson.String {
				s.addString("data", child, imageData, base64Data)
			}
			return true
		})
	} else if data.Type == gjson.String {
		s.addString("data", data, imageData, base64Data)
	}
}

const inlineBlobTokenCap int64 = imageTokenFallback

func isInlineBase64Blob(key, value string, sourceIsBase64 bool) bool {
	if len(value) < 256 {
		return false
	}
	if strings.HasPrefix(value, "data:") && strings.Contains(value[:min(len(value), 128)], ";base64,") {
		return true
	}
	switch key {
	case "file_data":
		return true
	case "data":
		return sourceIsBase64
	}
	return false
}

func inlineBlobTokens(size int) int64 {
	tokens := int64(size / estimateBytesPerToken)
	if tokens > inlineBlobTokenCap {
		return inlineBlobTokenCap
	}
	return tokens
}

// InflightEffectiveBodyBytes converts a request body into the byte count the
// in-flight balance reservation should charge at 4 bytes/token: inline images
// count by pixel area, other inline base64 files are capped, and opaque
// encrypted_content replay blobs are excluded. Bodies without such payloads
// are returned unchanged without parsing.
func InflightEffectiveBodyBytes(body []byte) int {
	if len(body) == 0 {
		return 0
	}
	if !bytes.Contains(body, []byte(";base64,")) &&
		!bytes.Contains(body, []byte(`"encrypted_content"`)) &&
		!bytes.Contains(body, []byte(`"file_data"`)) &&
		!bytes.Contains(body, []byte(`"base64"`)) {
		return len(body)
	}
	if !gjson.ValidBytes(body) {
		return len(body)
	}
	tokens, encryptedBytes := estimateJSONTokensAndEncryptedBytes(body)
	tokens -= encryptedBytes / estimateBytesPerToken
	if tokens < 0 {
		tokens = 0
	}
	return int(tokens * estimateBytesPerToken)
}
