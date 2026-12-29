package admin

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/gin-gonic/gin"
)

// GetFirstTokenMetrics is deliberately admin-only. Never expose API key IDs,
// request bodies, billing commands or ledger errors in the metrics response.
func (h *SettingHandler) GetFirstTokenMetrics(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	// Combine overlapping admin refreshes into one bounded, read-only scan.
	metrics, err, _ := h.firstTokenReads.Do("24h", func() (any, error) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
		defer cancel()
		return h.settingService.FirstTokenMetrics(ctx)
	})
	if err != nil {
		response.InternalError(c, "First-token metrics unavailable")
		return
	}
	response.Success(c, metrics)
}
