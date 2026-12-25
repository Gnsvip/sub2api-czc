//go:build embed || unit

package web

import (
	"net/http"
	"path"
	"strconv"
	"strings"
)

// Vite emits content-hashed filenames under assets/, so the backend can apply
// immutable caching without relying on a reverse proxy to classify paths.
const staticAssetsCacheControl = "public, max-age=31536000, immutable"

// missingAssetCacheControl prevents browsers and CDNs from caching a 404 for a
// missing file under assets/ during a blue-green or process-level version switch.
const missingAssetCacheControl = "no-store"

// An unspecified identity weight (-1) allows fallback without overriding
// explicit compression preferences. A named coding overrides the wildcard.
func encodingWeights(header string) (br, gzip, identity float64) {
	weights := make(map[string]float64, 4)
	for _, item := range strings.Split(strings.ToLower(header), ",") {
		name, parameter, hasParam := strings.Cut(item, ";")
		q := 1.0
		if hasParam {
			key, value, ok := strings.Cut(parameter, "=")
			n, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
			if !ok || strings.TrimSpace(key) != "q" || err != nil || !(n >= 0 && n <= 1) {
				n = 0
			}
			q = n
		}
		weights[strings.TrimSpace(name)] = q
	}
	quality := func(name string) float64 {
		if q, ok := weights[name]; ok {
			return q
		}
		return weights["*"]
	}
	identity, explicit := weights["identity"]
	if wildcard, ok := weights["*"]; !explicit && (!ok || wildcard != 0) {
		identity = -1
	}
	return quality("br"), quality("gzip"), identity
}

// isEmbeddedAssetPath reports whether a cleaned URL path is under assets/.
func isEmbeddedAssetPath(cleanPath string) bool {
	return strings.HasPrefix(strings.TrimPrefix(cleanPath, "/"), "assets/")
}

// isFingerprintedEmbeddedAssetPath reports whether a cleaned URL path refers to
// a Vite asset whose filename contains the default eight-character build hash.
func isFingerprintedEmbeddedAssetPath(cleanPath string) bool {
	cleanPath = strings.TrimPrefix(cleanPath, "/")
	if !strings.HasPrefix(cleanPath, "assets/") {
		return false
	}

	filename := path.Base(cleanPath)
	extension := path.Ext(filename)
	stem := strings.TrimSuffix(filename, extension)
	const fingerprintLength = 8
	delimiterIndex := len(stem) - fingerprintLength - 1
	if extension == "" || delimiterIndex < 1 || stem[delimiterIndex] != '-' {
		return false
	}

	// Vite hashes use URL-safe characters and are stable for immutable caching.
	fingerprint := stem[delimiterIndex+1:]
	for _, char := range fingerprint {
		if (char >= 'a' && char <= 'z') ||
			(char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') ||
			char == '_' || char == '-' {
			continue
		}
		return false
	}
	return true
}

// applyStaticAssetCacheHeaders sets Cache-Control for long-cacheable static paths.
// index.html / SPA routes must keep no-cache and are not handled here.
func applyStaticAssetCacheHeaders(header http.Header, cleanPath string) {
	if header == nil || !isFingerprintedEmbeddedAssetPath(cleanPath) {
		return
	}
	header.Set("Cache-Control", staticAssetsCacheControl)
}
