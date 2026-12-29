package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

type codexWSDeltaScopeKey struct{}

// Compute this before provider-specific rewriting can replace a client identity.
// Neither a cache key nor a derived anonymous session can establish ownership.
// The digest is process-local checkpoint metadata, never sent or logged.
func codexWSDeltaScope(c *gin.Context, body []byte, executionScope, nativeModel string) string {
	if c == nil || c.Request == nil || executionScope == "" || isExplicitOpenAICompactContext(c) {
		return ""
	}
	key := getAPIKeyFromContext(c)
	if key == nil || key.ID <= 0 || key.UserID <= 0 {
		return ""
	}
	root := parseRawJSONView(body)
	if !root.IsObject() || hasDuplicateJSONObjectKeys(root) {
		return ""
	}
	// Native clients can omit the model after the first frame. Validate and
	// use the model inherited by the ingress parser, not an empty raw value.
	native := nativeModel != ""
	fields := root.Map()
	model := fields["model"].String()
	if native {
		model = nativeModel
	}
	if fields["conversation"].Exists() || fields["conversation_id"].Exists() || fields["background"].Bool() ||
		(!native && (!fields["input"].IsArray() || fields["previous_response_id"].String() != "" || fields["generate"].Type == gjson.False)) {
		return ""
	}
	meta := fields["client_metadata"]
	if meta.IsObject() && hasDuplicateJSONObjectKeys(meta) {
		return ""
	}
	evidence := collectCodexTurnEvidence(meta, c.Request.Header, gjson.Result{})
	explicit := explicitOpenAIHeaderSessionID(c)
	anonymous := c.GetString(codexFingerprintRequestIDContextKey)
	// For an explicit native chain, an anonymous executionScope is unique to
	// this downstream connection. Do not use it to infer HTTP continuations.
	if !native && ((evidence.ClientThreadID == "" && evidence.ClientSessionID == "" && explicit == "") ||
		(anonymous != "" && (anonymous == evidence.ClientThreadID || anonymous == evidence.ClientSessionID || anonymous == explicit))) {
		return ""
	}
	// Bind both the thread and its parent session (including agent forks).
	// Different stream lanes, model aliases and client windows must never
	// inherit a checkpoint just because they share a connection or API key.
	identity, err := json.Marshal([]any{
		key.UserID, key.ID, getOpenAIGroupIDFromContext(c), executionScope,
		explicit, evidence.ClientSessionID, evidence.ClientThreadID, evidence.ParentThreadID, evidence.ForkedThreadID,
		c.GetHeader(openAIWSThreadIDHeader), c.GetHeader(openAIWSWindowIDHeader),
		gjson.Get(c.GetHeader(openAIWSTurnMetadataHeader), "window_id").String(),
		meta.Get("window_id").String(), meta.Get(openAIWSWindowIDHeader).String(),
		gjson.Get(meta.Get(openAIWSTurnMetadataHeader).String(), "window_id").String(),
		fields["stream_id"].String(), model, fields["user"].String(), fields["safety_identifier"].String(),
	})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(identity)
	return hex.EncodeToString(sum[:])
}

// Keep only the latest acknowledged native response on this physical socket.
// Neither sticky account selection nor a response ID alone proves ownership.
func (conn *openAIWSConn) ownsCodexWSAnchor(scope, responseID string) bool {
	owner := conn.nativeAnchor.Load()
	return owner != nil && scope != "" && responseID != "" && *owner == sha256.Sum256([]byte(scope+":"+responseID))
}

func (conn *openAIWSConn) bindCodexWSAnchor(scope, responseID string) {
	if scope != "" && responseID != "" {
		owner := sha256.Sum256([]byte(scope + ":" + responseID))
		conn.nativeAnchor.Store(&owner)
	}
}

func codexWSHandshakeCredential(h http.Header) [sha256.Size]byte {
	return sha256.Sum256([]byte(h.Get("Authorization") + "\x00" + h.Get("ChatGPT-Account-ID")))
}

// A failed write or a lost socket after submission does not prove the upstream
// discarded the request. Give relays an explicit terminal error, not a 5xx that
// invites another paid generation. No upstream body or credentials are exposed.
func codexWSDeliveryUnknown(c *gin.Context) error {
	const message = "Upstream delivery is uncertain. Check the previous turn before resubmitting."
	if c != nil && c.Writer != nil && !c.Writer.Written() {
		setOpsUpstreamError(c, http.StatusConflict, message, "")
		c.Header("Content-Type", "application/json")
		writeOpenAIResponsesErrorJSON(c, http.StatusConflict, gin.H{"error": gin.H{
			"type": "upstream_error", "code": "upstream_delivery_unknown", "message": message,
		}})
	}
	return errors.New(message)
}

// Reject contradictory terminal payloads even if their message mentions a
// missing anchor. A previous_response_not_found substring alone is not proof.
func codexWSDeltaRejected(message []byte, rejection gjson.Result) bool {
	root := parseRawJSONView(message)
	if !rejection.IsObject() || hasDuplicateJSONObjectKeys(rejection) {
		return false
	}
	for _, obj := range []gjson.Result{root, root.Get("response")} {
		if obj.IsObject() && hasDuplicateJSONObjectKeys(obj) {
			return false
		}
		if output := obj.Get("output"); output.Exists() && (!output.IsArray() || len(output.Array()) > 0) {
			return false
		}
		if usage := obj.Get("usage"); usage.Exists() && usage.Type != gjson.Null {
			return false
		}
		if status := strings.TrimSpace(obj.Get("status").String()); status != "" && status != "failed" {
			return false
		}
	}
	return true
}

// Never replay a paid turn based solely on a message substring. The provider
// must report an explicit protocol rejection, with no output or usage.
func codexWSProtocolRejected(message []byte) bool {
	rejection := parseRawJSONView(message).Get("error")
	switch rejection.Get("code").String() {
	case "upgrade_required", "websocket_not_supported", "websocket_unsupported", "websocket_connection_limit_reached":
		return codexWSDeltaRejected(message, rejection)
	default:
		return false
	}
}
