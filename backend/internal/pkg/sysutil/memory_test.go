package sysutil

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

func writeFile(t *testing.T, file, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o755))
	require.NoError(t, os.WriteFile(file, []byte(content), 0o600))
}

func TestCgroupMemoryLimit(t *testing.T) {
	t.Run("v2 namespaced root", func(t *testing.T) {
		root := t.TempDir()
		self := filepath.Join(t.TempDir(), "cgroup")
		writeFile(t, self, "0::/\n")
		writeFile(t, filepath.Join(root, "memory.max"), "4294967296\n")
		require.Equal(t, uint64(4<<30), cgroupMemoryLimit(root, self))
	})

	t.Run("v2 tightest limit along the path", func(t *testing.T) {
		root := t.TempDir()
		self := filepath.Join(t.TempDir(), "cgroup")
		writeFile(t, self, "0::/system.slice/sub2api.service\n")
		writeFile(t, filepath.Join(root, "memory.max"), "max\n")
		writeFile(t, filepath.Join(root, "system.slice", "memory.max"), "8589934592\n")
		writeFile(t, filepath.Join(root, "system.slice", "sub2api.service", "memory.max"), "max\n")
		require.Equal(t, uint64(8<<30), cgroupMemoryLimit(root, self))
	})

	t.Run("v2 unlimited", func(t *testing.T) {
		root := t.TempDir()
		self := filepath.Join(t.TempDir(), "cgroup")
		writeFile(t, self, "0::/\n")
		writeFile(t, filepath.Join(root, "memory.max"), "max\n")
		require.Zero(t, cgroupMemoryLimit(root, self))
	})

	t.Run("v1 limit and unlimited sentinel", func(t *testing.T) {
		root := t.TempDir()
		self := filepath.Join(t.TempDir(), "missing")
		writeFile(t, filepath.Join(root, "memory", "memory.limit_in_bytes"), "2147483648\n")
		require.Equal(t, uint64(2<<30), cgroupMemoryLimit(root, self))

		writeFile(t, filepath.Join(root, "memory", "memory.limit_in_bytes"), "9223372036854771712\n")
		require.Zero(t, cgroupMemoryLimit(root, self))
	})

	t.Run("v1 tightest limit along the memory controller path", func(t *testing.T) {
		root := t.TempDir()
		self := filepath.Join(t.TempDir(), "cgroup")
		writeFile(t, self, "12:pids:/system.slice/sub2api.service\n9:memory:/system.slice/sub2api.service\n1:name=systemd:/system.slice/sub2api.service\n0::/system.slice/sub2api.service\n")
		writeFile(t, filepath.Join(root, "memory", "memory.limit_in_bytes"), "9223372036854771712\n")
		writeFile(t, filepath.Join(root, "memory", "system.slice", "memory.limit_in_bytes"), "9223372036854771712\n")
		writeFile(t, filepath.Join(root, "memory", "system.slice", "sub2api.service", "memory.limit_in_bytes"), "4294967296\n")
		require.Equal(t, uint64(4<<30), cgroupMemoryLimit(root, self))
	})

	t.Run("v1 combined controller list", func(t *testing.T) {
		root := t.TempDir()
		self := filepath.Join(t.TempDir(), "cgroup")
		writeFile(t, self, "5:cpuset,memory:/app\n")
		writeFile(t, filepath.Join(root, "memory", "app", "memory.limit_in_bytes"), "3221225472\n")
		require.Equal(t, uint64(3<<30), cgroupMemoryLimit(root, self))
	})

	t.Run("host path not visible in container mount falls back to root", func(t *testing.T) {
		root := t.TempDir()
		self := filepath.Join(t.TempDir(), "cgroup")
		writeFile(t, self, "9:memory:/docker/abc\n")
		writeFile(t, filepath.Join(root, "memory", "memory.limit_in_bytes"), "2147483648\n")
		require.Equal(t, uint64(2<<30), cgroupMemoryLimit(root, self))
	})

	t.Run("cgroup path cannot escape the mount", func(t *testing.T) {
		parent := t.TempDir()
		root := filepath.Join(parent, "cgroup")
		self := filepath.Join(t.TempDir(), "cgroup")
		writeFile(t, filepath.Join(parent, "outside", "memory.max"), "1073741824\n")
		writeFile(t, filepath.Join(root, "memory.max"), "max\n")

		writeFile(t, self, "0::/../outside\n")
		require.Zero(t, cgroupMemoryLimit(root, self))

		t.Run("symlink", func(t *testing.T) {
			err := os.Symlink(filepath.Join(parent, "outside"), filepath.Join(root, "link"))
			const errorPrivilegeNotHeld syscall.Errno = 1314 // Windows ERROR_PRIVILEGE_NOT_HELD
			if runtime.GOOS == "windows" && errors.Is(err, errorPrivilegeNotHeld) {
				t.Skipf("symlink privilege unavailable: %v", err)
			}
			require.NoError(t, err)
			writeFile(t, self, "0::/link\n")
			require.Zero(t, cgroupMemoryLimit(root, self))
		})
	})

	t.Run("unavailable", func(t *testing.T) {
		require.Zero(t, cgroupMemoryLimit(t.TempDir(), filepath.Join(t.TempDir(), "missing")))
	})
}

func TestGoMemoryLimit(t *testing.T) {
	require.Zero(t, goMemoryLimit(math.MaxInt64))
	require.Equal(t, uint64(1<<30), goMemoryLimit(1<<30))
}

func TestMinPositive(t *testing.T) {
	require.Zero(t, minPositive(0, 0))
	require.Equal(t, uint64(3), minPositive(0, 5, 3, 0))
}

func TestMemoryHeadroomCgroups(t *testing.T) {
	root := t.TempDir()
	self := filepath.Join(t.TempDir(), "cgroup")
	read := func() memoryHeadroom {
		var h memoryHeadroom
		h.includeCgroups(root, self)
		return h
	}
	writeFile(t, self, "0::/slice/app\n5:cpu,memory:/slice/app\n")
	writeFile(t, filepath.Join(root, "memory.max"), "max\n")
	writeFile(t, filepath.Join(root, "memory.current"), "900\n")
	writeFile(t, filepath.Join(root, "memory", "memory.limit_in_bytes"), "9223372036854771712\n")
	writeFile(t, filepath.Join(root, "memory", "memory.usage_in_bytes"), "800\n")
	require.False(t, read().known)

	// A higher parent limit still constrains the app when siblings are busy.
	writeFile(t, filepath.Join(root, "slice", "memory.max"), "1000\n")
	writeFile(t, filepath.Join(root, "slice", "memory.current"), "950\n")
	writeFile(t, filepath.Join(root, "slice", "app", "memory.max"), "400\n")
	writeFile(t, filepath.Join(root, "slice", "app", "memory.current"), "150\n")
	require.Equal(t, memoryHeadroom{50, true}, read())
	require.Equal(t, uint64(400), cgroupMemoryLimit(root, self))

	v1 := filepath.Join(root, "memory", "slice")
	writeFile(t, filepath.Join(v1, "memory.limit_in_bytes"), "500\n")
	require.Equal(t, memoryHeadroom{50, true}, read())
	writeFile(t, filepath.Join(v1, "memory.usage_in_bytes"), "480\n")
	require.Equal(t, memoryHeadroom{20, true}, read())
	writeFile(t, filepath.Join(v1, "memory.usage_in_bytes"), "501\n")
	require.Equal(t, memoryHeadroom{0, true}, read())
}

func TestMemoryHeadroomMissingOrExhausted(t *testing.T) {
	root := t.TempDir()
	self := filepath.Join(t.TempDir(), "missing")
	writeFile(t, filepath.Join(root, "memory.max"), "100\n")
	var h memoryHeadroom
	h.includeCgroups(root, self)
	require.False(t, h.known)
	for _, invalid := range []string{"-1", "18446744073709551616", "invalid"} {
		writeFile(t, filepath.Join(root, "memory.current"), invalid)
		h.includeCgroups(root, self)
		require.False(t, h.known)
	}
	writeFile(t, filepath.Join(root, "memory.current"), "0")
	h.includeCgroups(root, self)
	require.Equal(t, memoryHeadroom{100, true}, h)
	writeFile(t, filepath.Join(root, "memory.current"), "100")
	h.includeCgroups(root, self)
	h.include(800)
	require.Equal(t, memoryHeadroom{0, true}, h)
}

func TestMemoryHeadroomGo(t *testing.T) {
	var h memoryHeadroom
	h.includeGo(math.MaxInt64, 500, 10)
	h.includeGo(-1, 500, 10)
	h.includeGo(600, 100, 101)
	require.False(t, h.known)
	h.include(400)
	h.includeGo(1000, 800, 100)
	require.Equal(t, memoryHeadroom{300, true}, h)
	h.includeGo(1000, math.MaxUint64, 0)
	require.Equal(t, memoryHeadroom{0, true}, h)
}
