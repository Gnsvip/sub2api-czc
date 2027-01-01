package admin

import (
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type PersonalMenuHandler struct {
	menu *service.PersonalMenuService
}

func NewPersonalMenuHandler(menu *service.PersonalMenuService) *PersonalMenuHandler {
	return &PersonalMenuHandler{menu: menu}
}

func (h *PersonalMenuHandler) List(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	items, err := h.menu.List(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, items)
}

func parsePersonalMenuID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid menu item ID")
		return 0, false
	}
	return id, true
}

func (h *PersonalMenuHandler) GetByID(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	id, ok := parsePersonalMenuID(c)
	if !ok {
		return
	}
	item, err := h.menu.GetByID(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, item)
}

func bindPersonalMenuItem(c *gin.Context) (service.PersonalMenuItem, bool) {
	c.Header("Cache-Control", "private, no-store")
	// Allow room for a base64-encoded 1 MiB image and the Markdown text.
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20)
	var item service.PersonalMenuItem
	if err := c.ShouldBindJSON(&item); err != nil {
		response.ErrorFrom(c, service.ErrPersonalMenuInvalid)
		return service.PersonalMenuItem{}, false
	}
	return item, true
}

func (h *PersonalMenuHandler) Create(c *gin.Context) {
	input, ok := bindPersonalMenuItem(c)
	if !ok {
		return
	}
	item, err := h.menu.Create(c.Request.Context(), input)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, item)
}

func (h *PersonalMenuHandler) Update(c *gin.Context) {
	id, ok := parsePersonalMenuID(c)
	if !ok {
		return
	}
	input, ok := bindPersonalMenuItem(c)
	if !ok {
		return
	}
	item, err := h.menu.Update(c.Request.Context(), id, input)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, item)
}

func (h *PersonalMenuHandler) SetEnabled(c *gin.Context) {
	id, ok := parsePersonalMenuID(c)
	if !ok {
		return
	}
	var input struct {
		Enabled *bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || input.Enabled == nil {
		response.ErrorFrom(c, service.ErrPersonalMenuInvalid)
		return
	}
	if err := h.menu.SetEnabled(c.Request.Context(), id, *input.Enabled); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"message": "ok"})
}

func (h *PersonalMenuHandler) Delete(c *gin.Context) {
	id, ok := parsePersonalMenuID(c)
	if !ok {
		return
	}
	if err := h.menu.Delete(c.Request.Context(), id); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"message": "ok"})
}
