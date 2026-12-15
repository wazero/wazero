package version

import (
	"runtime/debug"
	"testing"

	"github.com/tetratelabs/wazero/internal/testing/require"
)

func TestVersionFromBuildInfo(t *testing.T) {
	const required = "v1.12.1-0.20261019203559-ef2dd2f85376"
	tests := []struct {
		name string
		dep  *debug.Module
		exp  string
	}{
		{
			name: "required",
			dep:  &debug.Module{Path: "github.com/tetratelabs/wazero", Version: required},
			exp:  required,
		},
		{
			name: "fork replacement",
			dep: &debug.Module{
				Path:    "github.com/tetratelabs/wazero",
				Version: required,
				Replace: &debug.Module{
					Path:    "github.com/aperturerobotics/wazero",
					Version: "v0.0.0-20261212052554-6f79578b41ce",
				},
			},
			exp: "v0.0.0-20261212052554-6f79578b41ce",
		},
		{
			name: "local directory replacement",
			dep: &debug.Module{
				Path:    "github.com/tetratelabs/wazero",
				Version: required,
				Replace: &debug.Module{Path: "../wazero"},
			},
			exp: required,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			info := &debug.BuildInfo{Deps: []*debug.Module{tc.dep}}
			require.Equal(t, tc.exp, versionFromBuildInfo(info))
		})
	}
}
