package service

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// ccVersionInBillingRe matches the semver part of cc_version (X.Y.Z).
var ccVersionInBillingRe = regexp.MustCompile(`cc_version=\d+\.\d+\.\d+`)

var ccVersionWithFingerprintInBillingRe = regexp.MustCompile(`cc_version=\d+\.\d+\.\d+\.[0-9a-fA-F]{3}\b`)

const claudeBillingSourceTextKey = "claude_billing_source_text"

// captureClaudeBillingSource 在 system 注入/改写之前保存指纹采样的源文本，
// 供后续 billing version sync 复用。不要从文本前缀推断来源。
func captureClaudeBillingSource(c *gin.Context, body []byte) {
	if c != nil {
		c.Set(claudeBillingSourceTextKey, extractFirstUserText(body))
	}
}

var ccThirdPartyEntrypointInBillingRe = regexp.MustCompile(`(?i)\bcc_entrypoint=claude-(?:[a-z0-9]+-)+3p([;\s]|$)`)

// effectiveBillingUserAgent 选择写进 x-anthropic-billing-header 的 User-Agent。
// OAuth mimicry 强制使用调用方传入的 mimicUserAgent（与出站 User-Agent 头同源、
// 同一次请求内取一次复用，保证 cc_version 与出站头版本严格一致），
// 其余情况使用账号指纹 UA。
func effectiveBillingUserAgent(mimicUserAgent, tokenType string, mimicClaudeCode bool, fingerprint *Fingerprint) string {
	if tokenType == "oauth" && mimicClaudeCode {
		return mimicUserAgent
	}
	if fingerprint == nil {
		return ""
	}
	return fingerprint.UserAgent
}

// syncOAuthBillingHeader aligns x-anthropic-billing-header in system blocks
// with the effective outbound User-Agent and normalizes third-party
// cc_entrypoint markers to cli on OAuth requests in a single pass.
func syncOAuthBillingHeader(body []byte, mimicUserAgent, tokenType string, mimicClaudeCode bool, fingerprint *Fingerprint, clientUA string) []byte {
	billingUA := effectiveBillingUserAgent(mimicUserAgent, tokenType, mimicClaudeCode, fingerprint)
	if billingUA == "" && tokenType == "oauth" && hasClaudeCLIThirdPartyMarker(clientUA) {
		if sanitized, usedFallback := sanitizeClaudeOAuthUserAgentWithFallback(clientUA, mimicUserAgent); usedFallback {
			billingUA = sanitized
		}
	}
	return rewriteBillingHeaderBlocks(body, ExtractCLIVersion(billingUA), tokenType == "oauth")
}

// syncBillingHeaderVersion rewrites cc_version in x-anthropic-billing-header
// system text blocks to match the version extracted from userAgent.
// Recompute any recognized fingerprint suffix because its input includes the version.
// Only touches system array blocks whose text starts with "x-anthropic-billing-header".

// effectiveRequestBillingUserAgent 选择写进 x-anthropic-billing-header 的
// User-Agent 版本来源。真实 Claude Code 请求用 OAuth 账号指纹 UA（上游账号
// 而非客户端订阅持有出站 billing attribution）；mimicry 用代理兼容 UA。
// 调用方必须在同一次请求内只取一次 mimic UA 并复用，保证 cc_version 与出站
// User-Agent 头严格一致。
func effectiveRequestBillingUserAgent(mimicUserAgent, clientUserAgent, tokenType string, mimicClaudeCode bool, fingerprint *Fingerprint) string {
	if tokenType != "oauth" {
		return ""
	}
	if mimicClaudeCode {
		return mimicUserAgent
	}
	if fingerprint != nil && ExtractCLIVersion(fingerprint.UserAgent) != "" {
		return fingerprint.UserAgent
	}
	if hasClaudeCLIThirdPartyMarker(clientUserAgent) {
		sanitized, _ := sanitizeClaudeOAuthUserAgentWithFallback(clientUserAgent, mimicUserAgent)
		return sanitized
	}
	if ExtractCLIVersion(clientUserAgent) != "" {
		return clientUserAgent
	}
	return ""
}

func syncBillingHeaderVersion(body []byte, userAgent string, ctx ...*gin.Context) []byte {
	return rewriteBillingHeaderBlocks(body, ExtractCLIVersion(userAgent), false, ctx...)
}

func rewriteBillingHeaderBlocks(body []byte, version string, sanitizeThirdPartyEntrypoint bool, ctx ...*gin.Context) []byte {
	var c *gin.Context
	if len(ctx) > 0 {
		c = ctx[0]
	}
	if len(body) == 0 || (version == "" && !sanitizeThirdPartyEntrypoint) {
		return body
	}

	systemResult := parseRawJSONView(body).Get("system")
	if !systemResult.IsArray() {
		return body
	}

	replacement := ""
	if version != "" {
		replacement = "cc_version=" + version
	}
	// The fingerprint depends only on the original messages and version, so it
	// is the same for every billing block. Compute it lazily, at most once.
	fingerprintedReplacement := ""
	var edits []jsonSpanEdit
	systemResult.ForEach(func(_, item gjson.Result) bool {
		text := item.Get("text")
		if !text.Exists() || text.Type != gjson.String {
			return true
		}
		rawText := text.String()
		if !strings.HasPrefix(rawText, "x-anthropic-billing-header") {
			return true
		}
		newText := rawText
		if version != "" {
			if fingerprintedReplacement == "" {
				fingerprintedReplacement = replacement + "." + computeClaudeCodeFingerprintFromText(billingSourceText(body, c), version)
			}
			newText = ccVersionWithFingerprintInBillingRe.ReplaceAllString(newText, fingerprintedReplacement)
			newText = ccVersionInBillingRe.ReplaceAllString(newText, replacement)
		}
		if sanitizeThirdPartyEntrypoint {
			newText = ccThirdPartyEntrypointInBillingRe.ReplaceAllString(newText, "cc_entrypoint=cli$1")
		}
		if newText != rawText {
			if edit, ok := newJSONSpanEdit(text, string(appendSJSONString(nil, newText))); ok {
				edits = append(edits, edit)
			}
		}
		return true
	})
	if out, ok := applyJSONSpanEdits(body, edits); ok {
		return out
	}
	return body
}

// billingSourceText 返回 billing 指纹采样文本：优先取 system 注入前保存的源文本。
func billingSourceText(body []byte, c *gin.Context) string {
	if c != nil {
		if saved, ok := c.Get(claudeBillingSourceTextKey); ok {
			if savedText, ok := saved.(string); ok {
				return savedText
			}
		}
	}
	return extractFirstUserText(body)
}

// ensureClaudeCodeBillingBlock supplies the upstream-account attribution when
// a real Claude Code client reached the gateway without its own block.
func ensureClaudeCodeBillingBlock(body []byte, userAgent string, c *gin.Context) []byte {
	version := ExtractCLIVersion(userAgent)
	if version == "" {
		return body
	}
	system := gjson.GetBytes(body, "system")
	if system.IsArray() {
		for _, item := range system.Array() {
			if strings.HasPrefix(item.Get("text").String(), "x-anthropic-billing-header") {
				return syncBillingHeaderVersion(body, userAgent, c)
			}
		}
	}
	text := fmt.Sprintf("x-anthropic-billing-header: cc_version=%s.%s; cc_entrypoint=cli; cch=00000;", version, computeClaudeCodeFingerprintFromText(billingSourceText(body, c), version))
	billingBlock, err := marshalAnthropicSystemTextBlockWithCacheControl(text, nil)
	if err != nil {
		return body
	}
	items := [][]byte{billingBlock}
	if system.IsArray() {
		for _, item := range system.Array() {
			items = append(items, []byte(item.Raw))
		}
	} else if system.Exists() && system.Type == gjson.String {
		if original, err := marshalAnthropicSystemTextBlockWithCacheControl(system.String(), nil); err == nil {
			items = append(items, original)
		}
	}
	updated, ok := setJSONRawBytes(body, "system", buildJSONArrayRaw(items))
	if !ok {
		return body
	}
	return updated
}
