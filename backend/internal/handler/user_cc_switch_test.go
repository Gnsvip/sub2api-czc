//go:build unit

package handler

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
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

func TestCCSwitchMirrorRefreshAndRestore(t *testing.T) {
	const body = "synthetic installer"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
	version := "5.2.8"
	offline, corrupt := false, false
	downloads := 0
	settings := service.NewSettingService(&staticHandlerSettingRepo{}, nil)
	dir := t.TempDir()
	transport := ccSwitchRoundTripper(func(r *http.Request) (*http.Response, error) {
		require.Empty(t, r.Header.Get("Authorization"))
		require.Empty(t, r.Header.Get("Cookie"))
		if offline || r.URL.String() == ccSwitchGitHubLatest {
			return &http.Response{StatusCode: 503, Body: http.NoBody}, nil
		}
		data := body
		if r.URL.String() == ccSwitchOrigin+"/manifest.json" {
			var files []map[string]any
			for _, pkg := range ccSwitchPackages {
				name := "CC-Switch-v" + version + "-" + pkg.suffix
				files = append(files, map[string]any{
					"platform": pkg.platform, "kind": pkg.kind, "arch": pkg.arch,
					"name": name, "url": ccSwitchOrigin + "/v" + version + "/" + name,
					"size": len(body), "sha256": digest,
				})
			}
			raw, err := json.Marshal(map[string]any{"version": version, "tag": "v" + version, "files": files})
			require.NoError(t, err)
			data = string(raw)
		} else {
			downloads++
			if corrupt && strings.HasSuffix(r.URL.Path, "-Windows.msi") {
				data = strings.Repeat("x", len(body))
			}
		}
		return &http.Response{StatusCode: 200, ContentLength: int64(len(data)), Body: io.NopCloser(strings.NewReader(data))}, nil
	})
	newMirror := func() *ccSwitchMirror {
		return &ccSwitchMirror{dir: dir, settings: settings, ctx: context.Background(), transport: transport}
	}
	m := newMirror()
	require.True(t, m.refresh(false))
	require.Equal(t, 5, downloads)
	require.True(t, m.refresh(false))
	require.Equal(t, 5, downloads, "an unchanged release must not be downloaded again")
	version = "5.2.9"
	require.True(t, m.refresh(false))
	version, corrupt = "5.2.10", true
	require.False(t, m.refresh(false))
	require.Equal(t, "5.2.9", m.catalog().Local["windows-x64"].Version)
	require.Equal(t, "5.2.10", m.catalog().Local["windows-arm64"].Version)
	corrupt = false
	require.True(t, m.refresh(false))
	require.Equal(t, 16, downloads)
	require.True(t, m.refresh(true))
	require.Equal(t, 21, downloads)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 10, "two versions per platform and no incomplete files")
	offline = true
	restored := newMirror()
	require.False(t, restored.refresh(false))
	require.Equal(t, m.catalog().Local, restored.catalog().Local)
	require.Equal(t, "5.2.10", restored.catalog().Local["windows-x64"].Version)
	require.Equal(t, "5.2.9", restored.previous["windows-x64"].Version)
}

func TestCCSwitchVerifiedDownloadHonorsLivePolicy(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const target, body = "windows-x64", "verified"
	values := map[string]string{}
	settings := service.NewSettingService(&staticHandlerSettingRepo{values: values}, nil)
	f := ccSwitchFile{Version: "5.2.3", Size: int64(len(body)), digest: fmt.Sprintf("%x", sha256.Sum256([]byte(body)))}
	m := &ccSwitchMirror{dir: t.TempDir(), local: map[string]ccSwitchFile{target: f}}
	h := &UserHandler{ccSwitchMirror: m}
	h.ccSwitchInstallers.transport = ccSwitchRoundTripper(func(*http.Request) (*http.Response, error) {
		t.Fatal("a local hit must not wait for the remote catalog")
		return nil, nil
	})
	path := f.path(m.dir, target)
	require.NoError(t, os.WriteFile(path, []byte(body), 0600))
	request := func(handler gin.HandlerFunc, name, version, part string, authenticated bool) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/?version="+version, nil)
		c.Params = gin.Params{{Key: "target", Value: name}}
		if part != "" {
			c.Request.Header.Set("Range", part)
		}
		if authenticated {
			c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 7})
		}
		handler(c)
		return rec
	}
	handle := h.DownloadCCSwitchInstaller(settings)
	manifest := request(h.GetCCSwitchInstallers(settings), target, "", "", true)
	require.Contains(t, manifest.Body.String(), `"local":{"windows-x64":{"version":"5.2.3","size":8}}`)
	require.NotContains(t, manifest.Body.String(), f.digest)
	require.Equal(t, 401, request(handle, target, "", "", false).Code)
	require.Equal(t, 404, request(handle, "../windows-x64", "", "", true).Code)
	require.Equal(t, 404, request(handle, target, "5.2.2", "", true).Code)
	old := f
	old.Version = "5.2.2"
	m.previous = map[string]ccSwitchFile{target: old}
	require.NoError(t, os.WriteFile(old.path(m.dir, target), []byte(body), 0600))
	staleTab := request(handle, target, old.Version, "", true)
	require.Equal(t, 200, staleTab.Code)
	require.Contains(t, staleTab.Header().Get("Content-Disposition"), "CC-Switch-v5.2.2-Windows.msi")
	full := request(handle, target, f.Version, "", true)
	require.Equal(t, 200, full.Code)
	require.Equal(t, "application/octet-stream", full.Header().Get("Content-Type"))
	require.Equal(t, "8", full.Header().Get("Content-Length"))
	require.Contains(t, full.Header().Get("Content-Disposition"), "CC-Switch-v5.2.3-Windows.msi")
	require.Equal(t, body, full.Body.String())
	part := request(handle, target, "", "bytes=1-3", true)
	require.Equal(t, 206, part.Code)
	require.Equal(t, "eri", part.Body.String())
	values[service.SettingKeyCCSwitchDownloadEnabled] = "false"
	require.Equal(t, 409, request(handle, target, "", "", true).Code)
	values[service.SettingKeyCCSwitchDownloadEnabled] = "true"
	values[service.SettingKeyCCSwitchDownloadURL] = "https://example.org/download"
	require.Equal(t, 409, request(handle, target, "", "", true).Code)
	values[service.SettingKeyCCSwitchDownloadURL] = ""
	require.NoError(t, os.WriteFile(path, []byte("tampered"), 0600))
	require.Equal(t, 404, request(handle, target, "", "", true).Code)
	require.Equal(t, old, m.catalog().Local[target])
	require.True(t, m.status(true).Failed)
}

func TestCCSwitchMirrorRejectsMismatchedOrUntrustedAssets(t *testing.T) {
	const target = "windows-arm64"
	official := ccSwitchInstallerList{Version: "5.2.4", Downloads: map[string]string{target: "official"}}
	official.addVerified(target, 123, "invalid")
	official.addVerified(target, ccSwitchMaxFileSize+1, strings.Repeat("a", 64))
	require.Empty(t, official.verified)
	src := strings.Replace(ccSwitchTestRelease, `"size":123`, `"size":123,"digest":"sha256:`+strings.Repeat("a", 64)+`"`, 1)
	github := fetchCCSwitchGitHubInstallers(ccSwitchRoundTripper(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(src))}, nil
	}))
	f, urls := ccSwitchCandidate(target, official, github)
	require.Len(t, urls, 1)
	require.True(t, f.valid())
	official.addVerified(target, 123, strings.Repeat("b", 64))
	_, urls = ccSwitchCandidate(target, official, github)
	require.Empty(t, urls)
	require.ErrorIs(t, f.download(context.Background(), nil, t.TempDir(), target, "https://example.org/bad"), os.ErrInvalid)
	origin := httptest.NewRequest("GET", github.Downloads[target], nil)
	evil := httptest.NewRequest("GET", "https://release-assets.githubusercontent.com.example.org/bad", nil)
	require.ErrorIs(t, ccSwitchRedirect(evil, []*http.Request{origin}), http.ErrUseLastResponse)
}

func TestCCSwitchAdminRefreshUsesSavedPolicyAndCoalescesRequests(t *testing.T) {
	gin.SetMode(gin.TestMode)
	values := map[string]string{service.SettingKeyCCSwitchDownloadURL: "https://example.org/custom"}
	settings := service.NewSettingService(&staticHandlerSettingRepo{values: values}, nil)
	started := make(chan struct{}, 2)
	unblock := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := &ccSwitchMirror{
		ctx: ctx, settings: settings, dir: t.TempDir(), local: map[string]ccSwitchFile{},
		transport: ccSwitchRoundTripper(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host == "dl.ccswitch.io" {
				started <- struct{}{}
				select {
				case <-unblock:
				case <-ctx.Done():
				}
			}
			return &http.Response{StatusCode: 503, Body: http.NoBody}, nil
		}),
	}
	handler := (&UserHandler{ccSwitchMirror: m}).CCSwitchCacheStatus(settings)
	call := func(method string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(method, "/", strings.NewReader(`{"force":true}`))
		handler(c)
		return rec
	}
	require.Contains(t, call("GET").Body.String(), `"enabled":false`)
	require.Equal(t, http.StatusConflict, call("POST").Code)
	values[service.SettingKeyCCSwitchDownloadURL] = ""
	require.Contains(t, call("GET").Body.String(), `"refreshing":false`)
	require.Contains(t, call("POST").Body.String(), `"refreshing":true`)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("background check did not start")
	}
	require.Contains(t, call("POST").Body.String(), `"refreshing":true`)
	close(unblock)
	require.Eventually(t, func() bool { return !m.status(true).Refreshing }, 2*time.Second, 10*time.Millisecond)
	require.Empty(t, started)
	status := m.status(true)
	require.True(t, status.Failed)
	require.NotNil(t, status.CheckedAt)
}
