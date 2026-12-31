package middleware

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// Only an explicit operation key is a promise to replay the same payload.
// In particular a thread, turn, request length or partial JSON prefix is
// not such a promise. One turn can contain many distinct tool calls.
func codexOperationID(r *http.Request) string {
	ids := r.Header.Values("Idempotency-Key")
	if len(ids) != 1 {
		return ""
	}
	id := strings.TrimSpace(ids[0])
	if len(id) > 256 {
		return ""
	}
	return id
}

// Cache only definitive, fully classified ordinary size failures. Bind the
// short-lived digest to both the authenticated identity and effective limits.
// A different key, explicit /compact or a compaction hint gets a fresh check.
func codexSizeRetryKey(c *gin.Context, key *service.APIKey, p service.CodexLongSessionPolicy, threshold int64, guard string) ([32]byte, bool) {
	r := c.Request
	id := codexOperationID(r)
	if id == "" || r.ContentLength <= threshold || service.ProtectCodexTurnMetadata(r.Header, nil) {
		return [32]byte{}, false
	}
	scope := fmt.Sprintf("oversize/%q/%q/%q/%d/%d/%d/%t/%d", r.URL.Path, guard, r.Header.Get("Content-Encoding"), r.ContentLength, threshold, p.RecoveryMiB, p.HistoryImagesEnabled, p.HistoryImagesMiB)
	return codexDigest(key, scope, codexTurnSession(c), id), true
}

func (a *codexAdmission) sizeRejected(k [32]byte) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry := a.windows[k]
	return entry != nil && entry.until.After(time.Now())
}

// A real compact operation can be costly. When the client lacks an
// idempotency key, protect identical oversized compactions within a session.
// Never use this fallback for ordinary turns (even equal user prompts).
func codexCompactionDigest(key *service.APIKey, session string, doc []byte) [32]byte {
	sum := sha256.Sum256(doc)
	return codexDigest(key, "compact-body", session, string(sum[:]))
}

func rejectCodexDuplicate(c *gin.Context) {
	c.Header("X-Should-Retry", "false")
	c.AbortWithStatusJSON(http.StatusConflict, gin.H{"error": gin.H{"code": "duplicate_request", "type": "invalid_request_error", "message": "This operation was already received. Check its result before resubmitting."}})
}

// Codex sends explicit, different turn metadata on ordinary and V2 requests.
// A positive ordinary declaration can only tighten an existing limit, never
// authorize recovery. Unknown, ambiguous or absent metadata needs body checks.
func codexDeclaredOrdinaryTurn(r *http.Request) bool {
	values := r.Header.Values("X-Codex-Turn-Metadata")
	if len(values) != 1 || len(values[0]) > 64<<10 || !gjson.Valid(values[0]) {
		return false
	}
	root := gjson.Parse(values[0])
	if !root.IsObject() {
		return false
	}
	kinds, turns := 0, 0
	valid := true
	root.ForEach(func(k, v gjson.Result) bool {
		switch k.Str {
		case "request_kind":
			kinds++
			valid = v.Type == gjson.String && v.Str == "turn"
		case "turn_id":
			turns++
			valid = v.Type == gjson.String && len(v.Str) <= 256 && strings.TrimSpace(v.Str) != ""
		case "compaction":
			valid = false
		}
		return valid
	})
	return valid && kinds == 1 && turns == 1
}
