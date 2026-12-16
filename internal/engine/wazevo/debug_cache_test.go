package wazevo_test

import (
	"context"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/internal/platform"
	"github.com/tetratelabs/wazero/internal/testing/dwarftestdata"
	"github.com/tetratelabs/wazero/internal/testing/require"
)

// zigTraceLine is a source location in the trace of dwarftestdata.ZigWasm that
// is only present when debug info is on.
const zigTraceLine = "/main.zig:10:5"

// compileZig compiles the Zig module, whose start function traps, in a new
// runtime sharing cc. The compiled module stays open, so the caller decides
// when it is released from the cache.
func compileZig(t *testing.T, cc wazero.CompilationCache, debugInfo bool) (wazero.Runtime, wazero.CompiledModule) {
	t.Helper()
	ctx := context.Background()
	r := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigCompiler().
		WithCompilationCache(cc).
		WithDebugInfoEnabled(debugInfo))
	code, err := r.CompileModule(ctx, dwarftestdata.ZigWasm)
	require.NoError(t, err)
	return r, code
}

// trapTrace runs the start function of code and returns the trap message.
func trapTrace(t *testing.T, r wazero.Runtime, code wazero.CompiledModule) string {
	t.Helper()
	_, err := r.InstantiateModule(context.Background(), code, wazero.NewModuleConfig())
	require.Error(t, err)
	return err.Error()
}

// countFiles returns the number of regular files under dir.
func countFiles(t *testing.T, dir string) (n int) {
	t.Helper()
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			n++
		}
		return err
	})
	require.NoError(t, err)
	return n
}

func requireTrace(t *testing.T, msg string, debugInfo bool) {
	t.Helper()
	require.Contains(t, msg, "wasm error: unreachable")
	if debugInfo {
		require.Contains(t, msg, zigTraceLine)
		require.Contains(t, msg, "/start.zig:199:5")
	} else {
		require.False(t, strings.Contains(msg, ".zig:"), msg)
	}
}

// TestCompilationCache_debugInfo verifies that runtimes with different debug
// info settings can share one wazero.CompilationCache, in either order, and
// that each gets the trace that matches its own setting.
func TestCompilationCache_debugInfo(t *testing.T) {
	if !platform.CompilerSupported() {
		t.Skip()
	}

	type cacheKind struct {
		name string
		// new returns a new cache. For directory caches, calls on the same
		// test share the directory.
		new func(t *testing.T, dir string) wazero.CompilationCache
	}
	kinds := []cacheKind{
		{"memory", func(t *testing.T, _ string) wazero.CompilationCache { return wazero.NewCompilationCache() }},
		{"dir", func(t *testing.T, dir string) wazero.CompilationCache {
			cc, err := wazero.NewCompilationCacheWithDir(dir)
			require.NoError(t, err)
			return cc
		}},
	}

	for _, kind := range kinds {
		for _, first := range []bool{false, true} {
			name := kind.name + "/debug_off_then_on"
			if first {
				name = kind.name + "/debug_on_then_off"
			}
			t.Run(name, func(t *testing.T) {
				ctx := context.Background()
				dir := t.TempDir()
				cc := kind.new(t, dir)
				defer cc.Close(ctx)

				// Both compiled modules stay open at once, so that they coexist
				// in the shared cache.
				r1, code1 := compileZig(t, cc, first)
				requireTrace(t, trapTrace(t, r1, code1), first)
				r2, code2 := compileZig(t, cc, !first)
				requireTrace(t, trapTrace(t, r2, code2), !first)
				// Running the first again must still see its own compilation.
				requireTrace(t, trapTrace(t, r1, code1), first)

				// Releasing one compiled module must not evict the other.
				require.NoError(t, code1.Close(ctx))
				requireTrace(t, trapTrace(t, r2, code2), !first)
				require.NoError(t, code2.Close(ctx))
				require.NoError(t, r1.Close(ctx))
				require.NoError(t, r2.Close(ctx))

				// The same settings again after everything was released.
				for _, debugInfo := range []bool{first, !first} {
					r, code := compileZig(t, cc, debugInfo)
					requireTrace(t, trapTrace(t, r, code), debugInfo)
					require.NoError(t, code.Close(ctx))
					require.NoError(t, r.Close(ctx))
				}

				if kind.name != "dir" {
					return
				}

				// A directory cache keeps one entry per setting.
				require.Equal(t, 2, countFiles(t, dir))

				// A new cache on the same directory has nothing in memory, so
				// the traces come from the file entries alone.
				for _, debugInfo := range []bool{first, !first} {
					cc2 := kind.new(t, dir)
					r, code := compileZig(t, cc2, debugInfo)
					requireTrace(t, trapTrace(t, r, code), debugInfo)
					require.NoError(t, code.Close(ctx))
					require.NoError(t, r.Close(ctx))
					require.NoError(t, cc2.Close(ctx))
				}
				require.Equal(t, 2, countFiles(t, dir))
			})
		}
	}
}
