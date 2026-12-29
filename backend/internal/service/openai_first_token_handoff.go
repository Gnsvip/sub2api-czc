package service

import (
	"context"
	"encoding/hex"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// The production store checks the current owner and lease together. A
// missing capability or unavailable cache always keeps normal scheduling.
type firstTokenHandoffCache interface {
	AcquireFirstTokenHandoff(ctx context.Context, groupID int64, sessionHash, scope, lease string, expected int64, ttl time.Duration) (bool, error)
	CommitFirstTokenHandoff(ctx context.Context, groupID int64, sessionHash, scope, lease string, expected, next int64, ttl, cooldown time.Duration) (bool, error)
	ReleaseFirstTokenHandoff(ctx context.Context, groupID int64, sessionHash, scope, lease string) error
}

const firstTokenHandoffCooldown = 5 * time.Minute

type firstTokenHandoff struct {
	cache             firstTokenHandoffCache
	group, owner      int64
	key, scope, lease string
	committed         bool
}

func (s *OpenAIGatewayService) reserveFirstTokenHandoff(ctx context.Context, c *gin.Context, a *firstTokenAffinity, body []byte) *firstTokenHandoff {
	cache, ok := s.cache.(firstTokenHandoffCache)
	if !ok || ctx.Err() != nil || strings.TrimSpace(c.GetHeader(openAICodexTurnStateHeader)) != "" {
		return nil
	}
	// The handler attaches the parent hint after FirstTokenSession. Review
	// turns must always keep their existing parent routing semantics.
	if t := tokenTurn(ctx); t != nil && (strings.EqualFold(strings.TrimSpace(t.requestedModel), codexAutoReviewModel) ||
		strings.EqualFold(strings.TrimSpace(t.model), codexAutoReviewModel)) {
		return nil
	}
	// Check the current sticky owner before inspecting a potentially large log.
	// Do not re-evaluate a previous account that is no longer bound.
	key := s.openAISessionCacheKey(a.session)
	read, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	owner, err := s.cache.GetSessionAccountID(read, a.group, key)
	cancel()
	if err != nil || owner <= 0 || !slices.Contains(a.avoid, owner) {
		return nil
	}
	a.original.CompareAndSwap(0, owner)
	h := &firstTokenHandoff{cache: cache, group: a.group, owner: owner, key: key, scope: hex.EncodeToString(a.sessionScope[:]), lease: uuid.NewString()}
	claim, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	// An expired lease may never change the binding, even if a long-running
	// response eventually completes. Early exits release in the turn finalizer.
	acquired, err := cache.AcquireFirstTokenHandoff(claim, h.group, h.key, h.scope, h.lease, owner, 15*time.Minute)
	cancel()
	if err != nil || !acquired {
		return nil
	}
	if !firstTokenHandoffMovable(body) || ctx.Err() != nil || !slices.Contains(firstTokenHistoryCache.snapshot(a.scope, time.Now()), owner) {
		h.release(ctx)
		return nil
	}
	slog.Debug("openai.first_token_handoff_ready", "group_id", a.group, "account_id", owner)
	return h
}

func (h *firstTokenHandoff) release(ctx context.Context) {
	if h == nil || h.committed {
		return
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 150*time.Millisecond)
	defer cancel()
	_ = h.cache.ReleaseFirstTokenHandoff(cleanup, h.group, h.key, h.scope, h.lease)
}

func (h *firstTokenHandoff) commit(ctx context.Context, bind *firstTokenStickyWrite) {
	if bind.account == h.owner || h.committed || ctx.Err() != nil {
		return
	}
	write, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	ok, err := h.cache.CommitFirstTokenHandoff(write, h.group, h.key, h.scope, h.lease, h.owner, bind.account, bind.ttl, firstTokenHandoffCooldown)
	if err != nil || !ok {
		return
	}
	h.committed = true
	slog.Info("openai.first_token_handoff_committed", "group_id", h.group, "previous_account_id", h.owner, "account_id", bind.account, "cooldown_seconds", int(firstTokenHandoffCooldown.Seconds()))
	// A legacy dual-write may not replace an unrelated, newer binding either.
	if cache, ok := h.cache.(GatewayStickySessionCompareCache); ok && bind.service.openAISessionHashDualWriteOldEnabled() {
		if legacy := openAILegacySessionHashFromContext(ctx); legacy != "" && "openai:"+legacy != h.key {
			_, _ = cache.CompareAndBindSessionAccountID(write, h.group, "openai:"+legacy, bind.account, []int64{h.owner}, bind.service.openAIStickyLegacyTTL(bind.ttl))
		}
	}
}
