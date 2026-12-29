//go:build unit

package handler

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type ccSwitchRoundTripper func(*http.Request) (*http.Response, error)

func (f ccSwitchRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestCCSwitchInstallersValidatesAndCachesOfficialManifest(t *testing.T) {
	manifest := `{"version":"4.0.65","tag":"v4.0.65","files":[
		{"platform":"windows","kind":"msi","arch":"x64","name":"CC-Switch-v4.0.65-Windows.msi","url":"https://dl.ccswitch.io/v4.0.65/CC-Switch-v4.0.65-Windows.msi"},
		{"platform":"windows","kind":"msi","arch":"arm64","name":"CC-Switch-v4.0.65-Windows-arm64.msi","url":"https://dl.ccswitch.io/v4.0.65/CC-Switch-v4.0.65-Windows-arm64.msi"},
		{"platform":"macos","kind":"dmg","arch":"universal","name":"CC-Switch-v4.0.65-macOS.dmg","url":"https://dl.ccswitch.io/v4.0.65/CC-Switch-v4.0.65-macOS.dmg"},
		{"platform":"linux","kind":"appimage","arch":"x64","name":"CC-Switch-v4.0.65-Linux-x86_64.AppImage","url":"https://dl.ccswitch.io/v4.0.65/CC-Switch-v4.0.65-Linux-x86_64.AppImage"},
		{"platform":"linux","kind":"appimage","arch":"arm64","name":"CC-Switch-v4.0.65-Linux-arm64.AppImage","url":"https://dl.ccswitch.io/v4.0.65/CC-Switch-v4.0.65-Linux-arm64.AppImage"}
	]}`
	calls := 0
	cache := ccSwitchInstallerCache{transport: ccSwitchRoundTripper(func(r *http.Request) (*http.Response, error) {
		calls++
		require.Equal(t, "https://dl.ccswitch.io/manifest.json", r.URL.String())
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(manifest)), Header: make(http.Header)}, nil
	})}
	first := cache.get()
	require.Len(t, first.Downloads, 5)
	require.Equal(t, "4.0.65", first.Version)
	require.Equal(t, 1, calls)
	second := cache.get()
	require.Equal(t, first, second)
	require.Equal(t, 1, calls)
	cache.nextCheck = time.Time{}
	manifest = "invalid"
	require.Equal(t, first, cache.get())
	require.Equal(t, first, cache.get())
	require.Equal(t, 2, calls)
}

func TestCCSwitchInstallersRejectsUntrustedFiles(t *testing.T) {
	const src = `{"version":"4.0.65","tag":"v4.0.65","files":[
		{"platform":"windows","kind":"msi","arch":"x64","name":"CC-Switch-v4.0.65-Windows.msi","url":"https://dl.ccswitch.io/v4.0.65/CC-Switch-v4.0.65-Windows.msi"}
	]}`
	for name, body := range map[string]string{
		"host":     strings.Replace(src, "dl.ccswitch.io", "dl.ccswitch.io.example.org", 1),
		"version":  strings.ReplaceAll(src, "4.0.65", "../4.0.65"),
		"tag":      strings.Replace(src, "v4.0.65", "v5.0.0", 1),
		"package":  strings.Replace(src, "Windows.msi", "Windows.exe", 1),
		"arch":     strings.Replace(src, "x64", "arm64", 1),
		"kind":     strings.Replace(src, "msi", "portable", 1),
		"platform": strings.Replace(src, "windows", "linux", 1),
		"oversize": src + strings.Repeat(" ", 64<<10),
	} {
		t.Run(name, func(t *testing.T) {
			res := fetchCCSwitchInstallers(ccSwitchRoundTripper(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			}))
			require.Empty(t, res.Downloads)
		})
	}
}

func TestCCSwitchInstallersRequiresAuthentication(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/user/cc-switch/installers", nil)
	(&UserHandler{}).GetCCSwitchInstallers(c)
	require.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestCCSwitchInstallersResponseEnvelope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/user/cc-switch/installers", nil)
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 7})
	h := &UserHandler{}
	c.Request.Header.Set("Authorization", "Bearer synthetic")
	h.ccSwitchInstallers.transport = ccSwitchRoundTripper(func(r *http.Request) (*http.Response, error) {
		require.Equal(t, "https://dl.ccswitch.io/manifest.json", r.URL.String())
		require.Empty(t, r.Header.Get("Authorization"))
		return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {"https://example.invalid/file"}}, Body: http.NoBody}, nil
	})
	h.GetCCSwitchInstallers(c)
	var out struct {
		Code int                `json:"code"`
		Data ccSwitchInstallers `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	require.Equal(t, 0, out.Code)
	require.Empty(t, out.Data.Version)
	require.Equal(t, map[string]string{}, out.Data.Downloads)
}
