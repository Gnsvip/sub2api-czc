package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/jpeg"
	"image/png"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"golang.org/x/image/draw"
)

const (
	codexPNGPrefix   = "data:image/png;base64,"
	codexJPEGPrefix  = "data:image/jpeg;base64,"
	codexPreviewEdge = 768
)

// Invalid images, metadata we cannot preserve and unhelpful conversions are
// skipped. Only allocation failures stop the entire optimization.
func codexImagePreview(work context.Context, url string, pixelsLeft *int) (string, error) {
	prefix := codexPNGPrefix
	if strings.HasPrefix(url, codexJPEGPrefix) {
		prefix = codexJPEGPrefix
	}
	data, ok := strings.CutPrefix(url, prefix)
	if !ok || len(data) > 16<<20 || strings.ContainsAny(data, "\r\n") {
		return "", nil
	}

	scratch, release := httputil.WithRequestBodyMemoryScope(work)
	defer release()
	encoding := base64.StdEncoding.Strict()
	if err := httputil.ReserveRequestBodyMemory(scratch, int64(encoding.DecodedLen(len(data)))+128<<10); err != nil {
		return "", err
	}
	raw, err := encoding.DecodeString(data)
	if err != nil {
		return "", nil
	}
	// Reencoding an animated PNG or losing EXIF orientation can change what
	// the model sees. False positives on these markers simply keep the URL.
	if bytes.Contains(raw, []byte("Exif\x00\x00")) || (prefix == codexPNGPrefix &&
		(bytes.Contains(raw, []byte("acTL")) || bytes.Contains(raw, []byte("eXIf")))) {
		return "", nil
	}
	config, decode := png.DecodeConfig, png.Decode
	if prefix == codexJPEGPrefix {
		config, decode = jpeg.DecodeConfig, jpeg.Decode
	}
	info, err := config(bytes.NewReader(raw))
	w, h := info.Width, info.Height
	if err != nil || w <= 0 || h <= 0 || w > 8192 || h > 8192 || w*h > min(16_000_000, *pixelsLeft) || max(w, h) <= codexPreviewEdge {
		return "", nil
	}
	*pixelsLeft -= w * h
	// Bound decoder planes, progressive JPEG blocks, RGBA preview, encoder
	// scratch and compressed output. Charge the final URL separately.
	if err := httputil.ReserveRequestBodyMemory(scratch, int64(w*h)*12+16<<20); err != nil {
		return "", err
	}
	if work.Err() != nil {
		return "", nil
	}
	src, err := decode(bytes.NewReader(raw))
	if err != nil || src.Bounds().Dx() != w || src.Bounds().Dy() != h || work.Err() != nil {
		return "", nil
	}
	width := max(1, w*codexPreviewEdge/max(w, h))
	height := max(1, h*codexPreviewEdge/max(w, h))
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	var preview bytes.Buffer
	if prefix == codexJPEGPrefix {
		err = jpeg.Encode(&preview, dst, &jpeg.Options{Quality: 80})
	} else {
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		err = enc.Encode(&preview, dst)
	}
	n := encoding.EncodedLen(preview.Len())
	if err != nil || n >= len(data) || work.Err() != nil {
		return "", nil
	}
	total := n + len(prefix) + 2
	if err := httputil.ReserveRequestBodyMemory(work, int64(total)); err != nil {
		return "", err
	}
	var result strings.Builder
	result.Grow(total)
	result.WriteByte('"')
	result.WriteString(prefix)
	b64 := base64.NewEncoder(encoding, &result)
	_, _ = b64.Write(preview.Bytes())
	_ = b64.Close()
	result.WriteByte('"')
	return result.String(), nil
}
