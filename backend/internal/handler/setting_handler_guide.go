package handler

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"

	"github.com/gin-gonic/gin"
)

// GetPublicGuide returns only the currently published guide. Revision content
// remains available exclusively through the authenticated admin API.
func (h *SettingHandler) GetPublicGuide(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	settings, err := h.settingService.GetPublicGuideSettings(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, settings)
}
