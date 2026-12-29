package handler

import (
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

const ccSwitchOrigin = "https://dl.ccswitch.io"

type ccSwitchInstallers struct {
	Version   string            `json:"version"`
	Downloads map[string]string `json:"downloads"`
}

type ccSwitchInstallerCache struct {
	mu        sync.Mutex
	nextCheck time.Time
	lastGood  ccSwitchInstallers
	transport http.RoundTripper
}

// GetCCSwitchInstallers returns official download links. The browser downloads
// the installer directly, without passing user credentials through this server.
func (h *UserHandler) GetCCSwitchInstallers(c *gin.Context) {
	if _, ok := middleware.GetAuthSubjectFromContext(c); !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	response.Success(c, h.ccSwitchInstallers.get())
}

func (m *ccSwitchInstallerCache) get() ccSwitchInstallers {
	// Only this endpoint waits for a cold refresh. Never modify a published map.
	m.mu.Lock()
	defer m.mu.Unlock()
	if time.Now().Before(m.nextCheck) {
		return m.lastGood
	}
	if fresh := fetchCCSwitchInstallers(m.transport); len(fresh.Downloads) > 0 {
		m.lastGood = fresh
		m.nextCheck = time.Now().Add(30 * time.Minute)
	} else {
		m.nextCheck = time.Now().Add(time.Minute)
		if m.lastGood.Downloads == nil {
			m.lastGood.Downloads = map[string]string{}
		}
	}
	return m.lastGood
}

var ccSwitchVersion = regexp.MustCompile(`^[0-9]{1,9}\.[0-9]{1,9}\.[0-9]{1,9}$`)

func fetchCCSwitchInstallers(transport http.RoundTripper) ccSwitchInstallers {
	// The official manifest only permits the vendor site via CORS. Request it
	// independently of any incoming headers, parameters or credentials.
	client := &http.Client{
		Transport:     transport,
		Timeout:       3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Get(ccSwitchOrigin + "/manifest.json")
	if err != nil {
		return ccSwitchInstallers{}
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return ccSwitchInstallers{}
	}
	const maxBytes = 64 << 10
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBytes+1))
	var manifest struct {
		Version, Tag string
		Files        []struct{ Platform, Kind, Arch, Name, URL string }
	}
	if err != nil || len(body) > maxBytes || json.Unmarshal(body, &manifest) != nil ||
		!ccSwitchVersion.MatchString(manifest.Version) || manifest.Tag != "v"+manifest.Version {
		return ccSwitchInstallers{}
	}

	// Construct every allowed URL locally and require an exact manifest match.
	result := ccSwitchInstallers{Version: manifest.Version, Downloads: map[string]string{}}
	for _, pkg := range []struct{ key, platform, kind, arch, suffix string }{
		{"windows-x64", "windows", "msi", "x64", "Windows.msi"},
		{"windows-arm64", "windows", "msi", "arm64", "Windows-arm64.msi"},
		{"macos", "macos", "dmg", "universal", "macOS.dmg"},
		{"linux-x64", "linux", "appimage", "x64", "Linux-x86_64.AppImage"},
		{"linux-arm64", "linux", "appimage", "arm64", "Linux-arm64.AppImage"},
	} {
		name := "CC-Switch-" + manifest.Tag + "-" + pkg.suffix
		url := ccSwitchOrigin + "/" + manifest.Tag + "/" + name
		for _, f := range manifest.Files {
			if f.Platform == pkg.platform && f.Kind == pkg.kind && f.Arch == pkg.arch && f.Name == name && f.URL == url {
				result.Downloads[pkg.key] = url
				break
			}
		}
	}
	return result
}
