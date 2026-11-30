package platform

import (
	"testing"

	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/internal/testing/require"
)

func Test_compilerPlatformSupportsTarget(t *testing.T) {
	tests := []struct {
		name     string
		goos     string
		goarch   string
		expected bool
	}{
		{
			name:     "android/arm64",
			goos:     "android",
			goarch:   "arm64",
			expected: true,
		},
		{
			name:     "android/amd64",
			goos:     "android",
			goarch:   "amd64",
			expected: CpuFeatures.Has(CpuFeatureAmd64SSE4_1),
		},
		{
			name:     "android/arm",
			goos:     "android",
			goarch:   "arm",
			expected: false,
		},
		{
			name:     "linux/arm64",
			goos:     "linux",
			goarch:   "arm64",
			expected: true,
		},
		{
			name:     "ios/arm64",
			goos:     "ios",
			goarch:   "arm64",
			expected: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.expected, compilerPlatformSupportsTarget(tc.goos, tc.goarch, api.CoreFeaturesV2))
		})
	}
}
