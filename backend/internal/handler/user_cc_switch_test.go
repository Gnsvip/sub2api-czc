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
	"github.com/Wei-Shaw/sub2api/internal/service"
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
		if r.URL.String() == ccSwitchGitHubLatest {
			return &http.Response{StatusCode: http.StatusTooManyRequests, Body: http.NoBody}, nil
		}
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
	require.Equal(t, 3, calls)
	cache.nextCheck = time.Time{}
	require.Equal(t, first, cache.get())
	require.Equal(t, 4, calls, "rate-limited GitHub checks must back off independently")
}

const ccSwitchTestRelease = `{"tag_name":"v5.2.4","draft":false,"prerelease":false,"assets":[
	{"name":"CC-Switch-v5.2.4-Windows-arm64.msi","state":"uploaded","size":123,
	"browser_download_url":"https://github.com/farion1231/cc-switch/releases/download/v5.2.4/CC-Switch-v5.2.4-Windows-arm64.msi"}
]}`

func TestCCSwitchInstallersGitHubFallbackTracksStableRelease(t *testing.T) {
	manifest, release := "invalid", ccSwitchTestRelease
	githubCalls := 0
	cache := ccSwitchInstallerCache{transport: ccSwitchRoundTripper(func(r *http.Request) (*http.Response, error) {
		body := manifest
		switch r.URL.String() {
		case "https://dl.ccswitch.io/manifest.json":
		case "https://api.github.com/repos/farion1231/cc-switch/releases/latest":
			githubCalls++
			body = release
		default:
			t.Fatalf("unexpected metadata request %s", r.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	first := cache.get()
	require.Empty(t, first.Downloads)
	require.NotNil(t, first.GitHub)
	require.Equal(t, "5.2.4", first.GitHub.Version)
	require.Equal(t, map[string]string{
		"windows-arm64": "https://github.com/farion1231/cc-switch/releases/download/v5.2.4/CC-Switch-v5.2.4-Windows-arm64.msi",
	}, first.GitHub.Downloads)
	payload, err := json.Marshal(first)
	require.NoError(t, err)
	require.JSONEq(t, `{"version":"","downloads":{},"github":{"version":"5.2.4","downloads":{
		"windows-arm64":"https://github.com/farion1231/cc-switch/releases/download/v5.2.4/CC-Switch-v5.2.4-Windows-arm64.msi"
	}}}`, string(payload))
	require.Equal(t, first, cache.get())

	// The primary recovers partially before the GitHub entry expires.
	cache.nextCheck = time.Time{}
	manifest = `{"version":"5.2.3","tag":"v5.2.3","files":[
		{"platform":"macos","kind":"dmg","arch":"universal","name":"CC-Switch-v5.2.3-macOS.dmg","url":"https://dl.ccswitch.io/v5.2.3/CC-Switch-v5.2.3-macOS.dmg"}
	]}`
	mixed := cache.get()
	require.Equal(t, "5.2.3", mixed.Version)
	require.Len(t, mixed.Downloads, 1)
	require.Equal(t, first.GitHub, mixed.GitHub)
	require.Equal(t, 1, githubCalls)

	cache.nextCheck, cache.nextGitHubCheck = time.Time{}, time.Time{}
	release = strings.ReplaceAll(ccSwitchTestRelease, "5.2.4", "5.2.5")
	updated := cache.get()
	require.Equal(t, 2, githubCalls)
	require.NotNil(t, updated.GitHub)
	require.Equal(t, "5.2.5", updated.GitHub.Version)
	require.Contains(t, updated.GitHub.Downloads["windows-arm64"], "/v5.2.5/CC-Switch-v5.2.5-")
	require.Equal(t, "5.2.4", first.GitHub.Version)

	cache.nextCheck, cache.nextGitHubCheck = time.Time{}, time.Time{}
	manifest, release = "invalid", "invalid"
	require.Equal(t, updated, cache.get())
}

func TestCCSwitchInstallersRejectsInvalidGitHubAssets(t *testing.T) {
	const src = ccSwitchTestRelease
	for name, body := range map[string]string{
		"draft":      strings.Replace(src, `"draft":false`, `"draft":true`, 1),
		"prerelease": strings.Replace(src, `"prerelease":false`, `"prerelease":true`, 1),
		"tag":        strings.ReplaceAll(src, "5.2.4", "5.2.4-rc1"),
		"mismatch":   strings.Replace(src, "v5.2.4", "v5.2.5", 1),
		"host":       strings.Replace(src, "github.com", "github.com.invalid", 1),
		"repo":       strings.Replace(src, "/farion1231/", "/other/", 1),
		"arch":       strings.Replace(src, "-arm64", "", 1),
		"upload":     strings.Replace(src, "uploaded", "starter", 1),
		"empty":      strings.Replace(src, `"size":123`, `"size":0`, 1),
		"oversize":   src + strings.Repeat(" ", 512<<10),
	} {
		t.Run(name, func(t *testing.T) {
			res := fetchCCSwitchGitHubInstallers(ccSwitchRoundTripper(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			}))
			require.Empty(t, res.Downloads)
		})
	}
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
	(&UserHandler{}).GetCCSwitchInstallers(nil)(c)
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
	c.Request.Header.Set("Cookie", "test=synthetic")
	var requests []string
	h.ccSwitchInstallers.transport = ccSwitchRoundTripper(func(r *http.Request) (*http.Response, error) {
		requests = append(requests, r.URL.String())
		require.Empty(t, r.Header.Get("Authorization"))
		require.Empty(t, r.Header.Get("Cookie"))
		return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {"https://example.invalid/file"}}, Body: http.NoBody}, nil
	})
	h.GetCCSwitchInstallers(service.NewSettingService(&staticHandlerSettingRepo{}, nil))(c)
	require.Equal(t, []string{ccSwitchOrigin + "/manifest.json", ccSwitchGitHubLatest}, requests)
	var out struct {
		Code int                `json:"code"`
		Data ccSwitchInstallers `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	require.Equal(t, 0, out.Code)
	require.Empty(t, out.Data.Version)
	require.Equal(t, map[string]string{}, out.Data.Downloads)
	require.Nil(t, out.Data.GitHub)
}

func TestCCSwitchInstallersHonorsLiveSettingsBeforeReleaseCache(t *testing.T) {
	const direct = "https://download.example.org/cc-switch?os=auto"
	values := map[string]string{
		service.SettingKeyHideCcsImportButton: "true",
		service.SettingKeyCCSwitchDownloadURL: direct,
	}
	settings := service.NewSettingService(&staticHandlerSettingRepo{values: values}, nil)
	h := &UserHandler{}
	h.ccSwitchInstallers.transport = ccSwitchRoundTripper(func(*http.Request) (*http.Response, error) {
		t.Fatal("no metadata or custom URL should be requested")
		return nil, nil
	})
	handle := h.GetCCSwitchInstallers(settings)
	get := func() ccSwitchInstallers {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/user/cc-switch/installers", nil)
		c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 7})
		handle(c)
		require.Equal(t, http.StatusOK, w.Code)
		require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
		var out struct {
			Data ccSwitchInstallers `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		return out.Data
	}
	// Legacy installations that hide import must not gain a new link on upgrade.
	require.True(t, get().Disabled)
	values[service.SettingKeyCCSwitchDownloadEnabled] = "true"
	custom := get()
	require.Equal(t, direct, custom.CustomURL)
	require.False(t, custom.Disabled)
	require.Empty(t, custom.Downloads)
	require.Nil(t, custom.GitHub)

	h.ccSwitchInstallers.nextCheck = time.Now().Add(time.Hour)
	h.ccSwitchInstallers.lastGood.Version = "5.2.3"
	values[service.SettingKeyCCSwitchDownloadEnabled] = "false"
	hidden := get()
	require.True(t, hidden.Disabled)
	require.Empty(t, hidden.CustomURL)
	require.Empty(t, hidden.Version)
	values[service.SettingKeyCCSwitchDownloadEnabled] = "true"
	require.Equal(t, direct, get().CustomURL)
	values[service.SettingKeyCCSwitchDownloadURL] = ""
	require.Equal(t, "5.2.3", get().Version)
}
