package handler

import (
	"net/http"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// DownloadCCSwitchInstaller is a JWT-protected file route, not a generic URL
// proxy. Re-read policy on every click, including old tabs and range requests.
func (h *UserHandler) DownloadCCSwitchInstaller(settings *service.SettingService) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		if _, ok := middleware.GetAuthSubjectFromContext(c); !ok {
			response.Unauthorized(c, "User not authenticated")
			return
		}
		enabled, custom, err := settings.GetCCSwitchDownloadSettings(c.Request.Context())
		if err != nil || !enabled || custom != "" {
			// Clients must not fall back to external links when policy is unknown.
			response.Error(c, http.StatusConflict, "Download settings changed or unavailable")
			return
		}
		target := c.Param("target")
		suffix := ccSwitchSuffix(target)
		m := h.ccSwitchMirror
		if m == nil || suffix == "" {
			response.NotFound(c, "Installer unavailable")
			return
		}
		version := c.Query("version")
		m.waitForDisk(c.Request.Context())
		m.mu.Lock()
		f, ok := m.local[target]
		if version != "" && version != f.Version {
			// A tab opened before a refresh still expects the previous file's
			// version, length and name.
			f, ok = m.previous[target]
		}
		m.mu.Unlock()
		if !ok || (version != "" && version != f.Version) {
			response.NotFound(c, "Installer version unavailable")
			return
		}
		fd, err := f.open(m.dir, target)
		if err != nil {
			m.mu.Lock()
			if m.local[target] == f {
				delete(m.local, target)
				if old, exists := m.previous[target]; exists {
					m.local[target] = old
					delete(m.previous, target)
				}
				m.failed = true
				m.next = time.Time{}
			} else if m.previous[target] == f {
				delete(m.previous, target)
			}
			m.mu.Unlock()
			response.NotFound(c, "Installer unavailable")
			return
		}
		defer fd.Close()
		name := "CC-Switch-v" + f.Version + "-" + suffix
		c.Header("Content-Type", "application/octet-stream")
		c.Header("Content-Disposition", `attachment; filename="`+name+`"`)
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("ETag", `"`+f.digest+`"`)
		http.ServeContent(c.Writer, c.Request, name, time.Time{}, fd)
	}
}

// Both endpoints are under /admin/settings with the standard admin guard,
// compliance checks, rate limiter and audit middleware.
func (h *UserHandler) CCSwitchCacheStatus(settings *service.SettingService) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		enabled, custom, err := settings.GetCCSwitchDownloadSettings(c.Request.Context())
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		if h == nil || h.ccSwitchMirror == nil {
			response.Error(c, http.StatusServiceUnavailable, "Installer storage unavailable")
			return
		}
		m := h.ccSwitchMirror
		automatic := enabled && custom == ""
		if c.Request.Method == http.MethodPost {
			if !automatic {
				response.Error(c, http.StatusConflict, "Automatic downloads are disabled")
				return
			}
			var req struct {
				Force bool `json:"force"`
			}
			if err := c.ShouldBindJSON(&req); err != nil {
				response.BadRequest(c, "Invalid refresh options")
				return
			}
			m.start(true, req.Force)
		}
		response.Success(c, m.status(automatic))
	}
}
