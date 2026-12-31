package handler

import (
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const (
	ccSwitchOrigin         = "https://dl.ccswitch.io"
	ccSwitchGitHubLatest   = "https://api.github.com/repos/farion1231/cc-switch/releases/latest"
	ccSwitchGitHubDownload = "https://github.com/farion1231/cc-switch/releases/download/"
	ccSwitchCacheTTL       = 30 * time.Minute
)

type ccSwitchInstallerList struct {
	Version   string            `json:"version"`
	Downloads map[string]string `json:"downloads"`
	// Old manifests without checksums are still useful for browser links.
	// Only verified assets are eligible for a server-side copy.
	verified map[string]ccSwitchFile
}

// Keep the original fields for older clients. The two sources may publish at
// different times, so each list carries its own version.
type ccSwitchInstallers struct {
	ccSwitchInstallerList
	GitHub    *ccSwitchInstallerList  `json:"github,omitempty"`
	Disabled  bool                    `json:"disabled,omitempty"`
	CustomURL string                  `json:"custom_url,omitempty"`
	Local     map[string]ccSwitchFile `json:"local,omitempty"`
}

type ccSwitchInstallerCache struct {
	mu              sync.Mutex
	nextCheck       time.Time
	nextGitHubCheck time.Time
	lastGood        ccSwitchInstallers
	transport       http.RoundTripper
}

// GetCCSwitchInstallers checks site preferences before accessing cached release
// metadata. Custom downloads go directly from the browser to the configured URL.
func (h *UserHandler) GetCCSwitchInstallers(settings *service.SettingService) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		if _, ok := middleware.GetAuthSubjectFromContext(c); !ok {
			response.Unauthorized(c, "User not authenticated")
			return
		}
		enabled, customURL, err := settings.GetCCSwitchDownloadSettings(c.Request.Context())
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		if !enabled || customURL != "" {
			response.Success(c, ccSwitchInstallers{
				ccSwitchInstallerList: ccSwitchInstallerList{Downloads: map[string]string{}},
				Disabled:              !enabled,
				CustomURL:             customURL,
			})
			return
		}
		// A local hit must not wait for either external release API, even
		// immediately after a restart or during a background refresh.
		if m := h.ccSwitchMirror; m != nil {
			m.waitForDisk(c.Request.Context())
			if catalog := m.catalog(); len(catalog.Local) > 0 {
				response.Success(c, catalog)
				return
			}
		}
		catalog := h.ccSwitchInstallers.get()
		if m := h.ccSwitchMirror; m != nil {
			catalog.Local = m.catalog().Local
		}
		response.Success(c, catalog)
	}
}

func (m *ccSwitchInstallerCache) get() ccSwitchInstallers {
	// Only this endpoint waits for a cold refresh. Never modify a published map.
	m.mu.Lock()
	defer m.mu.Unlock()
	if time.Now().Before(m.nextCheck) {
		return m.lastGood
	}
	official := fetchCCSwitchInstallers(m.transport)
	if len(official.Downloads) == len(ccSwitchPackages) {
		m.lastGood = ccSwitchInstallers{ccSwitchInstallerList: official}
		m.nextCheck = time.Now().Add(ccSwitchCacheTTL)
		return m.lastGood
	}

	// Check the primary again soon, but avoid polling GitHub every minute
	// during a prolonged outage. Keep the last good response on dual failure.
	var freshGitHub *ccSwitchInstallerList
	if !time.Now().Before(m.nextGitHubCheck) {
		latest := fetchCCSwitchGitHubInstallers(m.transport)
		if len(latest.Downloads) > 0 {
			freshGitHub = &latest
			m.nextGitHubCheck = time.Now().Add(ccSwitchCacheTTL)
		} else {
			m.nextGitHubCheck = time.Now().Add(5 * time.Minute)
		}
	}
	if freshGitHub != nil {
		m.lastGood = ccSwitchInstallers{ccSwitchInstallerList: official, GitHub: freshGitHub}
	} else if len(official.Downloads) > 0 {
		m.lastGood.ccSwitchInstallerList = official
	}
	if m.lastGood.Downloads == nil {
		m.lastGood.Downloads = map[string]string{}
	}
	m.nextCheck = time.Now().Add(time.Minute)
	return m.lastGood
}

var ccSwitchVersion = regexp.MustCompile(`^[0-9]{1,9}\.[0-9]{1,9}\.[0-9]{1,9}$`)

var ccSwitchPackages = []struct{ key, platform, kind, arch, suffix string }{
	{"windows-x64", "windows", "msi", "x64", "Windows.msi"},
	{"windows-arm64", "windows", "msi", "arm64", "Windows-arm64.msi"},
	{"macos", "macos", "dmg", "universal", "macOS.dmg"},
	{"linux-x64", "linux", "appimage", "x64", "Linux-x86_64.AppImage"},
	{"linux-arm64", "linux", "appimage", "arm64", "Linux-arm64.AppImage"},
}

func readCCSwitchMetadata(transport http.RoundTripper, endpoint string, maxBytes int64, out any) bool {
	// Both attempts must fit the guide's five-second timeout. Use anonymous
	// requests to fixed endpoints, independent of site and updater credentials.
	client := &http.Client{
		Transport:     transport,
		Timeout:       2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", "Sub2API-CCSwitch")
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return false
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBytes+1))
	return err == nil && int64(len(body)) <= maxBytes && json.Unmarshal(body, out) == nil
}

func fetchCCSwitchInstallers(transport http.RoundTripper) ccSwitchInstallerList {
	var manifest struct {
		Version, Tag string
		Files        []struct {
			Platform, Kind, Arch, Name, URL, SHA256 string
			Size                                    int64
		}
	}
	if !readCCSwitchMetadata(transport, ccSwitchOrigin+"/manifest.json", 64<<10, &manifest) ||
		!ccSwitchVersion.MatchString(manifest.Version) || manifest.Tag != "v"+manifest.Version {
		return ccSwitchInstallerList{}
	}

	// Construct every allowed URL locally and require an exact manifest match.
	result := ccSwitchInstallerList{Version: manifest.Version, Downloads: map[string]string{}}
	for _, pkg := range ccSwitchPackages {
		name := "CC-Switch-" + manifest.Tag + "-" + pkg.suffix
		url := ccSwitchOrigin + "/" + manifest.Tag + "/" + name
		for _, f := range manifest.Files {
			if f.Platform == pkg.platform && f.Kind == pkg.kind && f.Arch == pkg.arch && f.Name == name && f.URL == url {
				result.Downloads[pkg.key] = url
				result.addVerified(pkg.key, f.Size, f.SHA256)
				break
			}
		}
	}
	return result
}

func fetchCCSwitchGitHubInstallers(transport http.RoundTripper) ccSwitchInstallerList {
	var release struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name   string `json:"name"`
			State  string `json:"state"`
			Size   int64  `json:"size"`
			Digest string `json:"digest"`
			URL    string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if !readCCSwitchMetadata(transport, ccSwitchGitHubLatest, 512<<10, &release) || release.Draft || release.Prerelease {
		return ccSwitchInstallerList{}
	}
	version, ok := strings.CutPrefix(release.Tag, "v")
	if !ok || !ccSwitchVersion.MatchString(version) {
		return ccSwitchInstallerList{}
	}
	result := ccSwitchInstallerList{Version: version, Downloads: map[string]string{}}
	for _, pkg := range ccSwitchPackages {
		name := "CC-Switch-" + release.Tag + "-" + pkg.suffix
		url := ccSwitchGitHubDownload + release.Tag + "/" + name
		for _, asset := range release.Assets {
			if asset.Name == name && asset.URL == url && asset.State == "uploaded" && asset.Size > 0 {
				result.Downloads[pkg.key] = url
				if digest, ok := strings.CutPrefix(asset.Digest, "sha256:"); ok {
					result.addVerified(pkg.key, asset.Size, digest)
				}
				break
			}
		}
	}
	return result
}
