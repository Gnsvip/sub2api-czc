package service

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestContentModerationBudgetForMemory(t *testing.T) {
	for _, tc := range []struct {
		name        string
		memoryBytes uint64
		autoMiB     int64
		limitMiB    int64
	}{
		{"unknown", 0, 1024, 1024},
		{"nonzero below MiB", 1, 1, 1},
		{"small cgroup", 256 << 20, 32, 64},
		{"one GiB", 1 << 30, 128, 256},
		{"fractional MiB", (4 << 30) - 1, 512, 1023},
		{"no large rounding", 5 << 30, 640, 1280},
		{"below rounding threshold", 7679 << 20, 959, 1919},
		{"at rounding threshold", 7680 << 20, 1024, 1920},
		{"eight GiB", 8 << 30, 1024, 2048},
		{"nominal 32 GiB", 31702 << 20, 4096, 7925},
		{"32 GiB", 32 << 30, 4096, 8192},
		{"large host", 128 << 30, 4096, 8192},
		{"largest byte count", math.MaxUint64, 4096, 8192},
	} {
		t.Run(tc.name, func(t *testing.T) {
			autoMiB, limitMiB := contentModerationBudgetForMemory(tc.memoryBytes)
			require.Equal(t, tc.autoMiB, autoMiB)
			require.Equal(t, tc.limitMiB, limitMiB)
		})
	}
}

func TestEffectiveContentModerationBudgetMiB(t *testing.T) {
	for _, tc := range []struct {
		name        string
		memoryBytes uint64
		manualMiB   int64
		wantMiB     int64
	}{
		{"automatic", 8 << 30, 0, 1024},
		{"minimum", 8 << 30, 128, 128},
		{"non-multiple", 8 << 30, 1345, 1345},
		{"maximum", 32 << 30, 8192, 8192},
		{"cap on smaller node", 8 << 30, 8192, 2048},
		{"below manual minimum on tiny node", 256 << 20, 128, 64},
		{"unknown memory", 0, 8192, 1024},
		{"negative", 8 << 30, -1, 1024},
		{"invalid below minimum", 8 << 30, 127, 1024},
		{"invalid above maximum", 32 << 30, 8193, 4096},
	} {
		t.Run(tc.name, func(t *testing.T) {
			autoMiB, limitMiB := contentModerationBudgetForMemory(tc.memoryBytes)
			require.Equal(t, tc.wantMiB, effectiveContentModerationBudgetMiB(tc.manualMiB, autoMiB, limitMiB))
		})
	}
}
