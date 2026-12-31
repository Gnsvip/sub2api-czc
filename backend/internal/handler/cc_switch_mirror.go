package handler

import (
	"context"
	"maps"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/sysutil"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"golang.org/x/mod/semver"
)

const ccSwitchRefreshInterval = 6 * time.Hour

type ccSwitchMirror struct {
	dir       string
	settings  *service.SettingService
	transport http.RoundTripper
	ctx       context.Context

	// Never hold the lock while reading settings, hashing, sending files or
	// waiting for either release source.
	mu         sync.Mutex
	links      ccSwitchInstallers
	local      map[string]ccSwitchFile
	previous   map[string]ccSwitchFile
	scanning   chan struct{}
	refreshing bool
	checkedAt  *time.Time
	failed     bool
	next       time.Time
}

type ccSwitchCacheStatus struct {
	Enabled    bool                    `json:"enabled"`
	Refreshing bool                    `json:"refreshing"`
	CheckedAt  *time.Time              `json:"checked_at,omitempty"`
	Failed     bool                    `json:"failed"`
	Local      map[string]ccSwitchFile `json:"local"`
}

func (m *ccSwitchMirror) status(enabled bool) ccSwitchCacheStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return ccSwitchCacheStatus{
		Enabled: enabled, Refreshing: m.refreshing, CheckedAt: m.checkedAt, Failed: m.failed,
		Local: maps.Clone(m.local),
	}
}

func (m *ccSwitchMirror) catalog() ccSwitchInstallers {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.links
	if out.Downloads == nil {
		out.Downloads = map[string]string{}
	}
	out.Local = maps.Clone(m.local)
	return out
}

// The first visit after startup can race the disk scan. Wait only for local
// discovery, never for upstream I/O. Leave time for the legacy 2 x 2s fallback.
func (m *ccSwitchMirror) waitForDisk(ctx context.Context) {
	m.mu.Lock()
	ready := m.scanning
	m.mu.Unlock()
	if ready != nil {
		select {
		case <-ready:
		case <-ctx.Done():
		case <-time.After(600 * time.Millisecond):
		}
	}
}

func (m *ccSwitchMirror) finishScanLocked() {
	if m.scanning != nil {
		close(m.scanning)
		m.scanning = nil
	}
}

// StartCCSwitchMirror runs once per serving instance. A disabled or custom
// download policy prevents any release lookups or background downloads.
func (h *UserHandler) StartCCSwitchMirror(settings *service.SettingService) {
	ctx, cancel := context.WithCancel(context.Background())
	m := &ccSwitchMirror{
		dir:       filepath.Join(sysutil.GetDataDir(), "cc-switch-installers"),
		settings:  settings,
		ctx:       ctx,
		transport: h.ccSwitchInstallers.transport,
		local:     make(map[string]ccSwitchFile),
	}
	h.ccSwitchMirror = m
	m.start(false, false)
	go func() {
		defer cancel()
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-service.GatewayDraining():
				return
			case <-ticker.C:
				m.start(false, false)
			}
		}
	}()
}

func (m *ccSwitchMirror) start(manual, force bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.refreshing || m.ctx.Err() != nil || (!manual && time.Now().Before(m.next)) {
		return
	}
	m.refreshing = true
	if len(m.local) == 0 {
		m.scanning = make(chan struct{})
	}
	go func() {
		enabled, err := m.automatic()
		ok := err == nil
		if enabled {
			ok = m.refresh(force)
		}
		now := time.Now().UTC()
		m.mu.Lock()
		defer m.mu.Unlock()
		m.finishScanLocked()
		if enabled && len(m.local) != len(ccSwitchPackages) {
			ok = false
		}
		m.refreshing = false
		m.failed = !ok
		switch {
		case !enabled:
			// Recheck local settings on the next tick after an admin opts in.
			m.next = time.Time{}
		case !ok:
			m.next = now.Add(15 * time.Minute)
		default:
			m.next = now.Add(ccSwitchRefreshInterval)
		}
		if enabled {
			m.checkedAt = &now
		}
	}()
}

func (m *ccSwitchMirror) automatic() (bool, error) {
	ctx, cancel := context.WithTimeout(m.ctx, 5*time.Second)
	defer cancel()
	enabled, custom, err := m.settings.GetCCSwitchDownloadSettings(ctx)
	return err == nil && enabled && custom == "", err
}

func (m *ccSwitchMirror) refresh(force bool) bool {
	files, err := readCCSwitchFiles(m.dir)
	if err != nil {
		return false
	}
	local, previous := make(map[string]ccSwitchFile), make(map[string]ccSwitchFile)
	for target, versions := range files {
		local[target] = versions[0]
		if len(versions) > 1 {
			previous[target] = versions[1]
		}
	}
	m.mu.Lock()
	m.local, m.previous = local, previous
	m.finishScanLocked()
	m.mu.Unlock()

	// Publish the verified on-disk copies before contacting either source.
	if enabled, err := m.automatic(); err != nil || !enabled {
		return false
	}
	official := fetchCCSwitchInstallers(m.transport)
	github := fetchCCSwitchGitHubInstallers(m.transport)
	m.mu.Lock()
	if len(official.Downloads) > 0 {
		m.links.ccSwitchInstallerList = official
	}
	if len(github.Downloads) > 0 {
		m.links.GitHub = &github
	}
	m.mu.Unlock()

	ok := true
	for _, pkg := range ccSwitchPackages {
		target := pkg.key
		candidate, urls := ccSwitchCandidate(target, official, github)
		if len(urls) == 0 {
			ok = false
			continue
		}
		prev := files[target]
		if len(prev) > 0 {
			cmp := semver.Compare("v"+candidate.Version, "v"+prev[0].Version)
			if cmp < 0 || (cmp == 0 && candidate != prev[0]) {
				// An older manifest or a replaced asset cannot silently roll back
				// a known good copy or rebind an already published version.
				ok = false
				continue
			}
			if cmp == 0 && !force {
				continue
			}
		}
		installed := false
		for _, url := range urls {
			if enabled, err := m.automatic(); err != nil || !enabled {
				return false
			}
			if candidate.download(m.ctx, m.transport, m.dir, target, url) == nil {
				installed = true
				break
			}
		}
		if !installed {
			ok = false
			continue
		}
		m.mu.Lock()
		if len(prev) > 0 && candidate != prev[0] {
			m.previous[target] = prev[0]
		}
		m.local[target] = candidate
		m.mu.Unlock()
		if len(prev) == 0 || candidate != prev[0] {
			pruneCCSwitchFiles(m.dir, target, append([]ccSwitchFile{candidate}, prev...))
		}
	}
	return ok
}

// Only try a second source for the exact same verified artifact. Neither a
// partially published release nor mismatched checksums can mix two versions.
func ccSwitchCandidate(target string, official, github ccSwitchInstallerList) (ccSwitchFile, []string) {
	a, b := official.verified[target], github.verified[target]
	switch {
	case !a.valid() && !b.valid():
		return ccSwitchFile{}, nil
	case !b.valid() || semver.Compare("v"+a.Version, "v"+b.Version) > 0:
		return a, []string{official.Downloads[target]}
	case !a.valid() || semver.Compare("v"+b.Version, "v"+a.Version) > 0:
		return b, []string{github.Downloads[target]}
	case a == b:
		return a, []string{official.Downloads[target], github.Downloads[target]}
	default:
		return ccSwitchFile{}, nil
	}
}
