package adhoc

import (
	"context"
	"strings"
	"testing"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/internal/testing/dwarftestdata"
	"github.com/tetratelabs/wazero/internal/testing/require"
)

// TestEngineInterpreter_DWARF_sharedCache verifies that interpreter runtimes
// with different debug info settings can share one wazero.CompilationCache, in
// either order, and that each gets the trace that matches its own setting.
func TestEngineInterpreter_DWARF_sharedCache(t *testing.T) {
	ctx := context.Background()
	for _, first := range []bool{false, true} {
		cc := wazero.NewCompilationCache()

		// Keep every compiled module open, so that they coexist in the cache.
		var codes []wazero.CompiledModule
		var runtimes []wazero.Runtime
		for _, debugInfo := range []bool{first, !first, first} {
			r := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigInterpreter().
				WithCompilationCache(cc).
				WithDebugInfoEnabled(debugInfo))
			code, err := r.CompileModule(ctx, dwarftestdata.ZigWasm)
			require.NoError(t, err)
			_, err = r.InstantiateModule(ctx, code, wazero.NewModuleConfig())
			require.Error(t, err)
			require.Contains(t, err.Error(), "wasm error: unreachable")
			require.Equal(t, debugInfo, strings.Contains(err.Error(), "/main.zig:10:5"), err.Error())
			codes, runtimes = append(codes, code), append(runtimes, r)
		}
		for i := range codes {
			require.NoError(t, codes[i].Close(ctx))
			require.NoError(t, runtimes[i].Close(ctx))
		}
		require.NoError(t, cc.Close(ctx))
	}
}
