package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *SettingHandler) GetCodexLongSession(c *gin.Context) {
	v, err := h.settingService.GetCodexLongSession(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, v)
}
func (h *SettingHandler) UpdateCodexLongSession(c *gin.Context) {
	var v service.CodexLongSessionSettings
	if c.ShouldBindJSON(&v) != nil {
		response.BadRequest(c, "Invalid Codex settings")
		return
	}
	if err := v.Validate(); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.settingService.SetCodexLongSession(c.Request.Context(), v); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, v)
}
func (h *SettingHandler) GetCodexLongSessionMetrics(c *gin.Context) {
	response.Success(c, service.CodexLongSessionMetrics())
}
