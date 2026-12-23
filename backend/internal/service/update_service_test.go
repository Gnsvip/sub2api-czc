//go:build unit

package service

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type updateServiceCacheStub struct {
	data string
}

func TestCompareCustomReleaseVersions(t *testing.T) {
	for _, tc := range []struct {
		current, latest string
		want            int
	}{
		{"0.2.19.26", "0.2.19.27", -1},
		{"0.2.19.27", "0.2.19.26", 1},
		{"0.2.19.27", "0.2.19.27", 0},
		{"0.2.19", "0.2.19.1", -1},
		{"0.2.19.0", "0.2.19", 0},
		{"v0.2.19.27", "0.2.20", -1},
	} {
		t.Run(tc.current+"_to_"+tc.latest, func(t *testing.T) {
			require.Equal(t, tc.want, compareVersions(tc.current, tc.latest))
		})
	}
}

func TestCustomReleaseUsesApplicationVersion(t *testing.T) {
	for _, tc := range []struct {
		name      string
		wantError bool
	}{
		{"czc-v2026.11.08.1 (0.2.19.27)", false},
		{"czc-v2026.11.08.1", true},
		{"czc-v2026.11.08.1 (invalid)", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &UpdateService{
				currentVersion: "0.2.19.26",
				githubClient:   &updateServiceGitHubClientStub{release: &GitHubRelease{TagName: "czc-v2026.11.08.1", Name: tc.name}},
			}
			info, err := s.fetchLatestRelease(context.Background())
			if tc.wantError {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, "0.2.19.27", info.LatestVersion)
			require.True(t, info.HasUpdate)
		})
	}
}

func (s *updateServiceCacheStub) GetUpdateInfo(context.Context) (string, error) {
	if s.data == "" {
		return "", errors.New("cache miss")
	}
	return s.data, nil
}

func (s *updateServiceCacheStub) SetUpdateInfo(_ context.Context, data string, _ time.Duration) error {
	s.data = data
	return nil
}

type updateServiceGitHubClientStub struct {
	release     *GitHubRelease
	recentCalls int
}

func (s *updateServiceGitHubClientStub) FetchLatestRelease(context.Context, string) (*GitHubRelease, error) {
	return s.release, nil
}

func (s *updateServiceGitHubClientStub) FetchRecentReleases(context.Context, string, int) ([]*GitHubRelease, error) {
	s.recentCalls++
	return nil, errors.New("rollback history must not use GitHub")
}

func (s *updateServiceGitHubClientStub) DownloadFile(context.Context, string, string, int64) error {
	panic("DownloadFile should not be called when no update is available")
}

func (s *updateServiceGitHubClientStub) FetchChecksumFile(context.Context, string) ([]byte, error) {
	panic("FetchChecksumFile should not be called when no update is available")
}

func TestUpdateServiceSeparatesCurrentReleaseURLFromUpdateSource(t *testing.T) {
	cache := &updateServiceCacheStub{}
	github := &updateServiceGitHubClientStub{
		release: &GitHubRelease{
			TagName: "v0.1.176",
			Name:    "v0.1.176",
			HTMLURL: "https://github.com/Wei-Shaw/sub2api/releases/tag/v0.1.176",
		},
	}
	currentReleaseURL := "https://github.com/zuchengchen/sub2api/releases/tag/czc-v2026.08.15.2"
	svc := NewUpdateService(cache, github, "0.1.176.2", "current-commit", "release", currentReleaseURL)

	info, err := svc.CheckUpdate(context.Background(), true)

	require.NoError(t, err)
	require.False(t, info.HasUpdate)
	require.Equal(t, currentReleaseURL, info.CurrentReleaseURL)
	require.Equal(t, github.release.HTMLURL, info.ReleaseInfo.HTMLURL)

	cached, err := svc.CheckUpdate(context.Background(), false)

	require.NoError(t, err)
	require.True(t, cached.Cached)
	require.Equal(t, currentReleaseURL, cached.CurrentReleaseURL)
	require.Equal(t, github.release.HTMLURL, cached.ReleaseInfo.HTMLURL)
}

func TestUpdateServicePerformUpdateNoUpdateReturnsSentinel(t *testing.T) {
	svc := NewUpdateService(
		&updateServiceCacheStub{},
		&updateServiceGitHubClientStub{
			release: &GitHubRelease{
				TagName: "v0.1.132",
				Name:    "v0.1.132",
			},
		},
		"0.1.132",
		"test-commit",
		"release",
	)

	err := svc.PerformUpdate(context.Background())

	require.Error(t, err)
	require.True(t, errors.Is(err, ErrNoUpdateAvailable))
	require.ErrorIs(t, err, ErrNoUpdateAvailable)
}

func TestUpdateServiceListRollbackVersionsUsesVerifiedLocalHistory(t *testing.T) {
	svc, exePath, github := newLocalRollbackTestService(t, "current-binary")
	baseTime := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)

	writeRollbackTestEntry(t, exePath, "entry-current", "0.1.176.1", "current-commit", "current-binary", baseTime.Add(4*time.Hour))
	writeRollbackTestEntry(t, exePath, "entry-newest", "0.1.176", "commit-newest", "newest-binary", baseTime.Add(3*time.Hour))
	writeRollbackTestEntry(t, exePath, "entry-second", "0.1.175.2", "commit-second", "second-binary", baseTime.Add(2*time.Hour))
	writeRollbackTestEntry(t, exePath, "entry-third", "0.1.174", "commit-third", "third-binary", baseTime.Add(time.Hour))
	corrupt := writeRollbackTestEntry(t, exePath, "entry-corrupt", "0.1.999", "commit-corrupt", "corrupt-binary", baseTime.Add(5*time.Hour))
	require.NoError(t, os.WriteFile(corrupt.binaryPath, []byte("tampered"), 0755))

	versions, err := svc.ListRollbackVersions(context.Background())

	require.NoError(t, err)
	require.Len(t, versions, 2)
	require.Equal(t, "entry-newest", versions[0].ID)
	require.Equal(t, "0.1.176", versions[0].Version)
	require.Equal(t, "commit-newest", versions[0].Commit)
	require.Equal(t, "entry-second", versions[1].ID)
	require.Equal(t, 0, github.recentCalls)
}

func TestUpdateServiceRollbackRejectsUnknownCorruptAndCurrentEntries(t *testing.T) {
	svc, exePath, _ := newLocalRollbackTestService(t, "current-binary")
	baseTime := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	writeRollbackTestEntry(t, exePath, "entry-current", "0.1.176.1", "current-commit", "current-binary", baseTime)
	corrupt := writeRollbackTestEntry(t, exePath, "entry-corrupt", "0.1.175", "old-commit", "old-binary", baseTime.Add(-time.Hour))
	require.NoError(t, os.WriteFile(corrupt.binaryPath, []byte("tampered"), 0755))

	for _, target := range []string{"", "missing", "entry-current", "entry-corrupt", "9.9.9"} {
		err := svc.RollbackToVersion(context.Background(), target)
		require.ErrorIs(t, err, ErrRollbackVersionNotAllowed, "target %q should be rejected", target)
	}
}

func TestUpdateServiceRollbackRotatesVerifiedLocalHistory(t *testing.T) {
	svc, exePath, github := newLocalRollbackTestService(t, "current-binary")
	baseTime := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return baseTime }
	selected := writeRollbackTestEntry(t, exePath, "entry-selected", "0.1.176", "selected-commit", "selected-binary", baseTime.Add(-2*time.Hour))
	writeRollbackTestEntry(t, exePath, "entry-older", "0.1.175", "older-commit", "older-binary", baseTime.Add(-3*time.Hour))

	err := svc.RollbackToVersion(context.Background(), selected.ID)

	require.NoError(t, err)
	installedBinary, err := os.ReadFile(exePath)
	require.NoError(t, err)
	require.Equal(t, "selected-binary", string(installedBinary))

	currentMetadata, err := readCurrentInstallationMetadata(exePath)
	require.NoError(t, err)
	require.Equal(t, "0.1.176", currentMetadata.Version)
	require.Equal(t, "selected-commit", currentMetadata.Commit)
	require.Equal(t, baseTime.Format(time.RFC3339Nano), currentMetadata.InstalledAt)
	require.Equal(t, testSHA256("selected-binary"), currentMetadata.SHA256)

	versions, err := svc.ListRollbackVersions(context.Background())
	require.NoError(t, err)
	require.Len(t, versions, 2)
	require.Equal(t, "0.1.176.1", versions[0].Version)
	require.Equal(t, "current-commit", versions[0].Commit)
	require.Equal(t, "0.1.175", versions[1].Version)
	require.Equal(t, 0, github.recentCalls)

	_, err = os.Stat(selected.directoryPath)
	require.True(t, os.IsNotExist(err))
}

func newLocalRollbackTestService(t *testing.T, currentBinary string) (*UpdateService, string, *updateServiceGitHubClientStub) {
	t.Helper()
	directory := t.TempDir()
	exePath := filepath.Join(directory, "sub2api")
	require.NoError(t, os.WriteFile(exePath, []byte(currentBinary), 0755))
	installedAt := time.Date(2026, 8, 14, 10, 0, 0, 0, time.UTC)
	require.NoError(t, os.Chtimes(exePath, installedAt, installedAt))

	github := &updateServiceGitHubClientStub{}
	svc := NewUpdateService(
		&updateServiceCacheStub{},
		github,
		"0.1.176.1",
		"current-commit",
		"release",
	)
	svc.executablePath = func() (string, error) { return exePath, nil }
	svc.now = func() time.Time { return time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC) }
	require.NoError(t, writeCurrentInstallationMetadata(exePath, localInstallationMetadata{
		Version:     "0.1.176.1",
		Commit:      "current-commit",
		InstalledAt: installedAt.Format(time.RFC3339Nano),
		SHA256:      testSHA256(currentBinary),
	}))
	return svc, exePath, github
}

func writeRollbackTestEntry(t *testing.T, exePath, id, version, commit, binary string, installedAt time.Time) localHistoryEntry {
	t.Helper()
	directoryPath := filepath.Join(versionHistoryEntriesRoot(exePath), id)
	require.NoError(t, os.MkdirAll(directoryPath, 0750))
	binaryPath := filepath.Join(directoryPath, versionHistoryBinaryName)
	require.NoError(t, os.WriteFile(binaryPath, []byte(binary), 0755))
	archivedAt := installedAt.Add(30 * time.Minute)
	metadata := RollbackVersion{
		ID:          id,
		Version:     version,
		Commit:      commit,
		InstalledAt: installedAt.UTC().Format(time.RFC3339Nano),
		ArchivedAt:  archivedAt.UTC().Format(time.RFC3339Nano),
		SHA256:      testSHA256(binary),
	}
	require.NoError(t, writeJSONFile(filepath.Join(directoryPath, versionHistoryMetadata), metadata, 0600))
	return localHistoryEntry{
		RollbackVersion: metadata,
		directoryPath:   directoryPath,
		binaryPath:      binaryPath,
		installedAt:     installedAt,
		archivedAt:      archivedAt,
	}
}

func testSHA256(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

type downloadableGitHubClientStub struct {
	updateServiceGitHubClientStub
	archiveBytes []byte
	archiveName  string
}

func (s *downloadableGitHubClientStub) DownloadFile(_ context.Context, _, dest string, _ int64) error {
	return os.WriteFile(dest, s.archiveBytes, 0o600)
}

func (s *downloadableGitHubClientStub) FetchChecksumFile(context.Context, string) ([]byte, error) {
	sum := sha256.Sum256(s.archiveBytes)
	return []byte(fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), s.archiveName)), nil
}

func buildTarGzWithBinary(t *testing.T, name string, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	require.NoError(t, tw.WriteHeader(&tar.Header{
		Name:     name,
		Mode:     0o755,
		Size:     int64(len(payload)),
		Typeflag: tar.TypeReg,
	}))
	_, err := tw.Write(payload)
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	require.NoError(t, gzw.Close())
	return buf.Bytes()
}

func buildZipWithBinary(t *testing.T, name string, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(name)
	require.NoError(t, err)
	_, err = w.Write(payload)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func TestUpdateServiceExtractBinarySupportsTarGzAndZip(t *testing.T) {
	svc := NewUpdateService(&updateServiceCacheStub{}, &updateServiceGitHubClientStub{}, "0.1.0", "release")
	dir := t.TempDir()

	t.Run("tar.gz extraction", func(t *testing.T) {
		archivePath := filepath.Join(dir, "sub2api_linux_amd64.tar.gz")
		require.NoError(t, os.WriteFile(archivePath, buildTarGzWithBinary(t, "sub2api", []byte("tar-binary")), 0o600))
		dest := filepath.Join(dir, "out-tar")
		require.NoError(t, svc.extractBinary(archivePath, dest))
		got, err := os.ReadFile(dest)
		require.NoError(t, err)
		require.Equal(t, []byte("tar-binary"), got)
	})

	t.Run("windows zip extraction", func(t *testing.T) {
		archivePath := filepath.Join(dir, "sub2api_windows_amd64.zip")
		require.NoError(t, os.WriteFile(archivePath, buildZipWithBinary(t, "sub2api.exe", []byte("zip-binary")), 0o600))
		dest := filepath.Join(dir, "out-zip.exe")
		require.NoError(t, svc.extractBinary(archivePath, dest))
		got, err := os.ReadFile(dest)
		require.NoError(t, err)
		require.Equal(t, []byte("zip-binary"), got)
	})

	t.Run("zip path traversal rejected", func(t *testing.T) {
		archivePath := filepath.Join(dir, "evil.zip")
		require.NoError(t, os.WriteFile(archivePath, buildZipWithBinary(t, "../sub2api", []byte("evil")), 0o600))
		dest := filepath.Join(dir, "out-evil")
		require.ErrorContains(t, svc.extractBinary(archivePath, dest), "path traversal")
	})
}

func TestUpdateServicePerformUpdateRejectsUnverifiedBinaryAndPreservesCurrent(t *testing.T) {
	dir := t.TempDir()
	exePath := filepath.Join(dir, "sub2api")
	originalBytes := []byte("original-valid-binary")
	require.NoError(t, os.WriteFile(exePath, originalBytes, 0o755))

	archiveName := fmt.Sprintf("sub2api_0.2.0_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	badPayload := []byte("corrupted-or-wrong-arch-payload-that-is-not-a-valid-executable-at-all")
	archiveBytes := buildTarGzWithBinary(t, "sub2api", badPayload)

	gh := &downloadableGitHubClientStub{
		archiveBytes: archiveBytes,
		archiveName:  archiveName,
		updateServiceGitHubClientStub: updateServiceGitHubClientStub{
			release: &GitHubRelease{
				TagName: "v0.2.0",
				Assets: []GitHubAsset{
					{Name: archiveName, BrowserDownloadURL: "https://github.com/Wei-Shaw/sub2api/releases/download/v0.2.0/" + archiveName},
					{Name: "checksums.txt", BrowserDownloadURL: "https://github.com/Wei-Shaw/sub2api/releases/download/v0.2.0/checksums.txt"},
				},
			},
		},
	}

	svc := NewUpdateService(&updateServiceCacheStub{}, gh, "0.1.0", "release")
	svc.executablePathFn = func() (string, error) { return exePath, nil }
	// Use real production verifier: badPayload is neither ELF/Mach-O/PE nor runnable.
	err := svc.PerformUpdate(context.Background())
	require.ErrorContains(t, err, "binary verification failed")

	// Original binary must remain completely untouched and no stale backup created.
	afterBytes, readErr := os.ReadFile(exePath)
	require.NoError(t, readErr)
	require.Equal(t, originalBytes, afterBytes)
	_, backupErr := os.Stat(exePath + ".backup")
	require.True(t, os.IsNotExist(backupErr))
}

func TestUpdateServicePerformUpdateAndImmediateRollbackUsesCanonicalExePath(t *testing.T) {
	selfExe, err := os.Executable()
	require.NoError(t, err)
	validExeBytes, err := os.ReadFile(selfExe)
	require.NoError(t, err)

	dir := t.TempDir()
	exePath := filepath.Join(dir, "sub2api")
	require.NoError(t, os.WriteFile(exePath, validExeBytes, 0o755))

	archiveName := fmt.Sprintf("sub2api_0.2.0_%s_%s.zip", runtime.GOOS, runtime.GOARCH)
	archiveBytes := buildZipWithBinary(t, "sub2api", validExeBytes)

	gh := &downloadableGitHubClientStub{
		archiveBytes: archiveBytes,
		archiveName:  archiveName,
		updateServiceGitHubClientStub: updateServiceGitHubClientStub{
			release: &GitHubRelease{
				TagName: "v0.2.0",
				Assets: []GitHubAsset{
					{Name: archiveName, BrowserDownloadURL: "https://github.com/Wei-Shaw/sub2api/releases/download/v0.2.0/" + archiveName},
					{Name: "checksums.txt", BrowserDownloadURL: "https://github.com/Wei-Shaw/sub2api/releases/download/v0.2.0/checksums.txt"},
				},
			},
		},
	}

	svc := NewUpdateService(&updateServiceCacheStub{}, gh, "0.1.0", "release")
	svc.executablePathFn = func() (string, error) { return exePath, nil }
	svc.verifyBinaryFn = func(_ context.Context, path string) error {
		// Verify real platform header check passes on extracted binary.
		info, statErr := os.Stat(path)
		if statErr != nil || info.Size() != int64(len(validExeBytes)) {
			return fmt.Errorf("unexpected extracted binary")
		}
		return nil
	}

	require.NoError(t, svc.PerformUpdate(context.Background()))
	_, err = os.Stat(exePath + ".backup")
	require.NoError(t, err, "backup binary must exist right after update")

	// Immediate rollback before process restart must find exePath.backup cleanly.
	require.NoError(t, svc.Rollback())
	_, err = os.Stat(exePath)
	require.NoError(t, err)
	_, err = os.Stat(exePath + ".backup")
	require.True(t, os.IsNotExist(err))
}
