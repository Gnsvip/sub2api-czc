package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

const ccSwitchMaxFileSize = 192 << 20

// Only the version and length are exposed to the browser. A committed file's
// name carries its expected digest, so a restart needs no network or database
// migration. The target is always taken from ccSwitchPackages.
type ccSwitchFile struct {
	Version string `json:"version"`
	Size    int64  `json:"size"`
	digest  string
}

func (f ccSwitchFile) valid() bool {
	if f.Size <= 0 || f.Size > ccSwitchMaxFileSize || !ccSwitchVersion.MatchString(f.Version) ||
		!semver.IsValid("v"+f.Version) || len(f.digest) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(f.digest)
	return err == nil
}

func (l *ccSwitchInstallerList) addVerified(target string, size int64, digest string) {
	f := ccSwitchFile{Version: l.Version, Size: size, digest: strings.ToLower(digest)}
	if !f.valid() {
		return
	}
	if l.verified == nil {
		l.verified = make(map[string]ccSwitchFile)
	}
	l.verified[target] = f
}

func ccSwitchSuffix(target string) string {
	for _, pkg := range ccSwitchPackages {
		if pkg.key == target {
			return pkg.suffix
		}
	}
	return ""
}

func (f ccSwitchFile) path(dir, target string) string {
	return filepath.Join(dir, target+"_"+f.Version+"_"+f.digest+".pkg")
}

// Verify the entire file on the same descriptor that will be served. This
// catches same-length corruption and avoids reopening a replaced path.
func (f ccSwitchFile) open(dir, target string) (*os.File, error) {
	if ccSwitchSuffix(target) == "" || !f.valid() {
		return nil, os.ErrInvalid
	}
	path := f.path(dir, target)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != f.Size {
		return nil, os.ErrInvalid
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(file, f.Size+1))
	if err != nil || n != f.Size || hex.EncodeToString(hash.Sum(nil)) != f.digest {
		_ = file.Close()
		return nil, errors.New("CC Switch installer checksum mismatch")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

// Keep only the latest two verified generations of each platform. Never prune
// by global version: platforms can finish publishing at different times.
func readCCSwitchFiles(dir string) (map[string][]ccSwitchFile, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return nil, os.ErrInvalid
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	files := make(map[string][]ccSwitchFile)
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, ".cc-switch-part-") {
			if stat, err := e.Info(); err == nil && time.Since(stat.ModTime()) > 24*time.Hour {
				_ = os.Remove(filepath.Join(dir, name))
			}
			continue
		}
		base, ok := strings.CutSuffix(name, ".pkg")
		parts := strings.Split(base, "_")
		if !ok || len(parts) != 3 || ccSwitchSuffix(parts[0]) == "" {
			continue
		}
		stat, err := e.Info()
		if err != nil {
			continue
		}
		target := parts[0]
		f := ccSwitchFile{Version: parts[1], Size: stat.Size(), digest: parts[2]}
		fd, err := f.open(dir, target)
		if err != nil {
			continue
		}
		_ = fd.Close()
		files[target] = append(files[target], f)
	}
	for target, list := range files {
		sort.Slice(list, func(i, j int) bool {
			return semver.Compare("v"+list[i].Version, "v"+list[j].Version) > 0
		})
		files[target] = pruneCCSwitchFiles(dir, target, list)
	}
	return files, nil
}

func pruneCCSwitchFiles(dir, target string, files []ccSwitchFile) []ccSwitchFile {
	for len(files) > 2 {
		last := len(files) - 1
		_ = os.Remove(files[last].path(dir, target))
		files = files[:last]
	}
	return files
}

// Never use an administrator-supplied URL, browser headers or updater
// credentials here. Only GitHub release assets need a CDN redirect.
func ccSwitchRedirect(req *http.Request, via []*http.Request) error {
	if len(via) == 1 && via[0].URL.Host == "github.com" && req.URL.Scheme == "https" && req.URL.User == nil &&
		(req.URL.Host == "release-assets.githubusercontent.com" || req.URL.Host == "objects.githubusercontent.com") {
		return nil
	}
	return http.ErrUseLastResponse
}

func (f ccSwitchFile) download(ctx context.Context, transport http.RoundTripper, dir, target, url string) error {
	suffix := ccSwitchSuffix(target)
	asset := "v" + f.Version + "/CC-Switch-v" + f.Version + "-" + suffix
	if suffix == "" || !f.valid() || (url != ccSwitchOrigin+"/"+asset && url != ccSwitchGitHubDownload+asset) {
		return os.ErrInvalid
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Sub2API-CCSwitch")
	req.Header.Set("Accept-Encoding", "identity")
	client := &http.Client{Transport: transport, Timeout: 3 * time.Minute, CheckRedirect: ccSwitchRedirect}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || (res.ContentLength >= 0 && res.ContentLength != f.Size) {
		return errors.New("unexpected CC Switch download status or length")
	}
	tmp, err := os.CreateTemp(dir, ".cc-switch-part-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(res.Body, f.Size+1))
	if err == nil && (n != f.Size || hex.EncodeToString(hash.Sum(nil)) != f.digest) {
		err = errors.New("invalid CC Switch asset")
	}
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), f.path(dir, target))
}
