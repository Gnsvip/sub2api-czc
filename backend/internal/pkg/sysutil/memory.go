package sysutil

import (
	"math"
	"os"
	"path"
	"path/filepath"
	"runtime/debug"
	"runtime/metrics"
	"slices"
	"strconv"
	"strings"

	"github.com/shirou/gopsutil/v4/mem"
)

const cgroupRoot = "/sys/fs/cgroup"

// MemoryLimitBytes returns the memory available to this process: the smallest
// of physical memory, the cgroup (container/systemd) limit and GOMEMLIMIT.
// It returns 0 when none of them can be determined.
func MemoryLimitBytes() uint64 {
	var physical uint64
	if vm, err := mem.VirtualMemory(); err == nil {
		physical = vm.Total
	}
	goLimit := debug.SetMemoryLimit(-1)
	return minPositive(physical, cgroupMemoryLimit(cgroupRoot, "/proc/self/cgroup"), goMemoryLimit(goLimit))
}

// MemoryHeadroomBytes returns the smallest remaining allocation observed on
// the host, in any enclosing cgroup, or under the Go runtime's soft limit.
// Zero with ok=true means exhausted. A missing measurement is skipped.
func MemoryHeadroomBytes() (bytes uint64, ok bool) {
	var available memoryHeadroom
	if vm, err := mem.VirtualMemory(); err == nil {
		available.include(vm.Available)
	}
	available.includeCgroups(cgroupRoot, "/proc/self/cgroup")
	if limit := debug.SetMemoryLimit(-1); limit >= 0 && limit != math.MaxInt64 {
		samples := []metrics.Sample{
			{Name: "/memory/classes/total:bytes"},
			{Name: "/memory/classes/heap/released:bytes"},
		}
		metrics.Read(samples)
		total, released := samples[0].Value, samples[1].Value
		if total.Kind() == metrics.KindUint64 && released.Kind() == metrics.KindUint64 {
			available.includeGo(limit, total.Uint64(), released.Uint64())
		}
	}
	return available.bytes, available.known
}

type memoryHeadroom struct {
	bytes uint64
	known bool
}

func (h *memoryHeadroom) include(n uint64) {
	if !h.known || n < h.bytes {
		h.bytes, h.known = n, true
	}
}

// Usage may exceed the limit after a limit change or during GC.
func (h *memoryHeadroom) includeRemaining(limit, used uint64) {
	h.include(limit - min(limit, used))
}

func (h *memoryHeadroom) includeGo(limit int64, total, released uint64) {
	if limit < 0 || limit == math.MaxInt64 || total < released {
		return
	}
	h.includeRemaining(uint64(limit), total-released)
}

func (h *memoryHeadroom) includeCgroups(root, selfCgroupFile string) {
	walkCgroupMemory(root, selfCgroupFile, func(limit uint64, mount *os.Root, usageFile string) {
		// Pair the limit and usage at the same level. The parent can have
		// less room than a child even if its configured limit is higher.
		if used, ok := readCgroupNumber(mount, usageFile); ok {
			h.includeRemaining(limit, used)
		}
	})
}

// cgroupMemoryLimit returns the tightest memory limit on this process's cgroup
// path, or 0 when unlimited or unavailable. A parent's limit applies to its
// children (e.g. a systemd slice), so every level up to the mount root is
// checked, for both the v2 unified hierarchy and the v1 memory controller.
func cgroupMemoryLimit(root, selfCgroupFile string) uint64 {
	var limit uint64
	walkCgroupMemory(root, selfCgroupFile, func(n uint64, _ *os.Root, _ string) {
		limit = minPositive(limit, n)
	})
	return limit
}

func walkCgroupMemory(root, selfCgroupFile string, visit func(uint64, *os.Root, string)) {
	walk := func(mount, cgroupPath, limitFile, usageFile string) {
		// Constrain both files to the mount, including symlinks.
		mountRoot, err := os.OpenRoot(mount)
		if err != nil {
			return
		}
		defer func() { _ = mountRoot.Close() }()
		for dir := path.Clean("/" + cgroupPath); ; dir = path.Dir(dir) {
			rel := filepath.FromSlash(strings.TrimPrefix(dir, "/"))
			// v2 uses "max" and v1 uses a page-rounded huge value for infinity.
			if n, ok := readCgroupNumber(mountRoot, filepath.Join(rel, limitFile)); ok && n < 1<<60 {
				visit(n, mountRoot, filepath.Join(rel, usageFile))
			}
			if dir == "/" {
				return
			}
		}
	}
	walkV1 := func(dir string) {
		walk(filepath.Join(root, "memory"), dir, "memory.limit_in_bytes", "memory.usage_in_bytes")
	}
	walkV2 := func(dir string) { walk(root, dir, "memory.max", "memory.current") }
	var foundV1, foundV2 bool
	if raw, err := os.ReadFile(selfCgroupFile); err == nil {
		// Each line is "hierarchy-ID:controller-list:cgroup-path".
		for _, line := range strings.Split(string(raw), "\n") {
			fields := strings.SplitN(strings.TrimSpace(line), ":", 3)
			if len(fields) != 3 {
				continue
			}
			switch {
			case fields[1] == "":
				walkV2(fields[2])
				foundV2 = true
			case slices.Contains(strings.Split(fields[1], ","), "memory"):
				walkV1(fields[2])
				foundV1 = true
			}
		}
	}
	// Mount roots cover missing hierarchy entries or an unreadable /proc/self/cgroup.
	if !foundV2 {
		walkV2("/")
	}
	if !foundV1 {
		walkV1("/")
	}
}

func readCgroupNumber(mountRoot *os.Root, name string) (uint64, bool) {
	raw, err := mountRoot.ReadFile(name)
	if err != nil {
		return 0, false
	}
	v, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
	return v, err == nil
}

func goMemoryLimit(limit int64) uint64 {
	if limit <= 0 || limit == math.MaxInt64 {
		return 0
	}
	return uint64(limit)
}

func minPositive(values ...uint64) uint64 {
	var out uint64
	for _, v := range values {
		if v > 0 && (out == 0 || v < out) {
			out = v
		}
	}
	return out
}
