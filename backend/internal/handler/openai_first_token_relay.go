package handler

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

func (h *OpenAIGatewayHandler) FirstTokenRelayControl(c *gin.Context) {
	key, ok := middleware.GetAPIKeyFromContext(c)
	if !ok || key == nil || c.Request.ContentLength != 0 || len(c.Request.TransferEncoding) != 0 {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	receipt, err := h.gatewayService.FirstTokenRelayControl(c.Request.Context(), key, c.Request.Header)
	if err != nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "text/plain", []byte(receipt))
}
