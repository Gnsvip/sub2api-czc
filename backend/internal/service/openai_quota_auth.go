package service

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/tidwall/gjson"
)

// OpenAIQuotaAuthFailureRepository preserves concurrent token rotations and
// reauthorization when an earlier quota request reports an authentication failure.
type OpenAIQuotaAuthFailureRepository interface {
	SetOpenAIOAuthErrorIfCredentialsUnchanged(context.Context, int64, map[string]any, *int64, string) (bool, error)
}

// Capture before sending the request. A reload after receiving its 401 could
// mistakenly associate that failure with newly authorized credentials.
func (s *OpenAIQuotaService) quotaOAuthAccount(ctx context.Context, id int64, expectedAccountID, expectedProxyURL string, fedRAMP bool) *Account {
	account, err := s.accountRepo.GetByID(ctx, id)
	if err != nil || account == nil || !account.IsActive() || !account.IsOpenAIOAuth() ||
		account.IsOpenAIPersonalAccessToken() || account.IsOpenAIAgentIdentity() ||
		strings.HasPrefix(strings.TrimSpace(account.GetOpenAIAccessToken()), "at-") {
		return nil
	}
	accountID := strings.TrimSpace(account.GetCredential("chatgpt_account_id"))
	if accountID == "" {
		accountID = strings.TrimSpace(account.GetCredential("organization_id"))
	}
	if accountID != expectedAccountID || account.IsChatGPTAccountFedRAMP() != fedRAMP {
		return nil
	}
	proxyURL := ""
	if account.ProxyID != nil {
		proxy := account.Proxy
		if proxy == nil && s.proxyRepo != nil {
			proxy, err = s.proxyRepo.GetByID(ctx, *account.ProxyID)
		}
		if err != nil || proxy == nil {
			return nil
		}
		proxyURL = proxy.URL()
	}
	if proxyURL != expectedProxyURL {
		return nil
	}
	return snapshotOAuthRefreshAccount(account)
}

// Only the read-only /wham/usage request may be replayed here. Reset-credit
// consumption and optional credit details keep their existing semantics.
func (s *OpenAIQuotaService) recoverQuotaUnauthorized(ctx context.Context, account *Account, rejectedToken string, body []byte, replayed bool) string {
	if account == nil || rejectedToken == "" {
		return ""
	}
	if account.GetOpenAIAccessToken() != rejectedToken {
		// The provider returned an older cache entry. Never mark the durable
		// replacement invalid based on a request made with the old token.
		if !replayed {
			return account.GetOpenAIAccessToken()
		}
		return ""
	}
	code := extractUpstreamErrorCode(body)
	switch code {
	case "account_deactivated", "account_deleted", "account_retired", "cyber_policy":
		return ""
	case "token_revoked", "token_invalidated":
		s.recordQuotaAuthFailure(ctx, account, "Token revoked (401): "+code)
		return ""
	}
	if gjson.GetBytes(body, "detail").String() == "Unauthorized" {
		s.recordQuotaAuthFailure(ctx, account, "Unauthorized (401): quota authentication rejected")
		return ""
	}
	if replayed || !canRecoverOpenAIOAuth(account) {
		s.recordQuotaAuthFailure(ctx, account, "Authentication failed (401): quota authentication rejected")
		return ""
	}
	token, err := s.tokenProvider.RefreshAfterUnauthorized(ctx, account, rejectedToken)
	if err != nil {
		var rejection *openai.RefreshTokenError
		if errors.As(err, &rejection) && rejection.Permanent &&
			rejection.Code != "invalid_client" && rejection.Code != "unauthorized_client" && rejection.Code != "invalid_scope" {
			s.recordQuotaAuthFailure(ctx, account, "Authentication failed (401): quota token refresh rejected")
		} else {
			slog.Warn("openai_quota_auth_recovery", "account_id", account.ID, "source", "wham_usage", "result", "refresh_unavailable")
		}
		return ""
	}
	return token
}

func (s *OpenAIQuotaService) recordQuotaAuthFailure(ctx context.Context, account *Account, reason string) {
	repo, ok := s.accountRepo.(OpenAIQuotaAuthFailureRepository)
	if !ok {
		slog.Warn("openai_quota_auth_recovery", "account_id", account.ID, "source", "wham_usage", "reason", reason, "result", "conditional_repository_unavailable")
		return
	}
	// The observed 401 remains authoritative if the caller has disconnected.
	// Persist it with a bounded context and an atomic credential comparison.
	stateCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	applied, err := repo.SetOpenAIOAuthErrorIfCredentialsUnchanged(stateCtx, account.ID, account.Credentials, account.ProxyID, reason)
	if err != nil {
		slog.Warn("openai_quota_auth_recovery", "account_id", account.ID, "source", "wham_usage", "reason", reason, "result", "state_write_failed")
		return
	}
	if !applied {
		slog.Info("openai_quota_auth_recovery", "account_id", account.ID, "source", "wham_usage", "reason", reason, "result", "account_changed")
		return
	}
	if s.tokenProvider != nil && s.tokenProvider.tokenCache != nil {
		if err := s.tokenProvider.tokenCache.DeleteAccessToken(stateCtx, OpenAITokenCacheKey(account)); err != nil {
			slog.Warn("openai_quota_auth_recovery", "account_id", account.ID, "source", "wham_usage", "reason", reason, "result", "cache_delete_failed")
		}
	}
	// The existing scanner owns enablement, expiry, deduplication and retry
	// budgets. Recording a recoverable error is sufficient to make it eligible.
	slog.Info("openai_quota_auth_recovery", "account_id", account.ID, "source", "wham_usage", "reason", reason, "result", "auth_error_recorded")
}
