package filecache

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/internal/platform"
	"github.com/tetratelabs/wazero/internal/testing/binaryencoding"
	"github.com/tetratelabs/wazero/internal/testing/require"
	"github.com/tetratelabs/wazero/internal/wasm"
)

// fallbackWasm exports add, which returns the sum of its two arguments.
var fallbackWasm = binaryencoding.EncodeModule(&wasm.Module{
	TypeSection: []wasm.FunctionType{{
		Params:            []wasm.ValueType{wasm.ValueTypeI32, wasm.ValueTypeI32},
		Results:           []wasm.ValueType{wasm.ValueTypeI32},
		ParamNumInUint64:  2,
		ResultNumInUint64: 1,
	}},
	FunctionSection: []wasm.Index{0},
	CodeSection: []wasm.Code{{Body: []byte{
		wasm.OpcodeLocalGet, 0,
		wasm.OpcodeLocalGet, 1,
		wasm.OpcodeI32Add,
		wasm.OpcodeEnd,
	}}},
	ExportSection: []wasm.Export{{Name: "add", Type: wasm.ExternTypeFunc, Index: 0}},
})

// compileAndRunWithCache compiles fallbackWasm with a file cache in dir, in a
// fresh runtime so that the in-memory cache cannot answer, and calls add.
func compileAndRunWithCache(t *testing.T, dir string) {
	t.Helper()
	ctx := context.Background()
	cc, err := wazero.NewCompilationCacheWithDir(dir)
	require.NoError(t, err)
	defer cc.Close(ctx)
	r := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigCompiler().WithCompilationCache(cc))
	defer r.Close(ctx)

	mod, err := r.Instantiate(ctx, fallbackWasm)
	require.NoError(t, err)
	res, err := mod.ExportedFunction("add").Call(ctx, 2, 3)
	require.NoError(t, err)
	require.Equal(t, []uint64{5}, res)
}

// versionDir returns the version-specific directory that holds the entries
// of the cache dir.
func versionDir(t *testing.T, dir string) string {
	t.Helper()
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Equal(t, 1, len(files))
	return filepath.Join(dir, files[0].Name())
}

// cacheEntry returns the path of the only entry in the cache dir.
func cacheEntry(t *testing.T, dir string) string {
	t.Helper()
	return versionDir(t, versionDir(t, dir))
}

// TestFileCache_fallback ensures that each rejected or unusable cache entry
// leads to compiling the module rather than to a compilation error, and that
// the compilation replaces a rejected entry.
func TestFileCache_fallback(t *testing.T) {
	if !platform.CompilerSupported() {
		t.Skip()
	}

	// An entry starts with the 6-byte magic, the version length, the
	// version, the 4-byte function count and the 8-byte function offsets.
	countAt := func(entry []byte) int { return 6 + 1 + int(entry[6]) }
	corruptions := []struct {
		name    string
		corrupt func(entry []byte) []byte
	}{
		{
			name:    "truncated",
			corrupt: func(entry []byte) []byte { return entry[:len(entry)/2] },
		},
		{
			name:    "garbage",
			corrupt: func([]byte) []byte { return []byte("not a compiled module") },
		},
		{
			// The checksum covers only the native code, so a function offset
			// pointing past it must be caught before the code runs.
			name: "function offset outside the executable",
			corrupt: func(entry []byte) []byte {
				binary.LittleEndian.PutUint64(entry[countAt(entry)+4:], 1<<20)
				return entry
			},
		},
		{
			name: "function count larger than the module",
			corrupt: func(entry []byte) []byte {
				binary.LittleEndian.PutUint32(entry[countAt(entry):], 0xffffffff)
				return entry
			},
		},
		{
			name: "other wazero version",
			corrupt: func(entry []byte) []byte {
				entry[6+1] ^= 0xff
				return entry
			},
		},
	}
	for _, tc := range corruptions {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			compileAndRunWithCache(t, dir)
			entry := cacheEntry(t, dir)
			good, err := os.ReadFile(entry)
			require.NoError(t, err)

			bad := tc.corrupt(append([]byte(nil), good...))
			require.NoError(t, os.WriteFile(entry, bad, 0o600))

			compileAndRunWithCache(t, dir)
			replaced, err := os.ReadFile(cacheEntry(t, dir))
			require.NoError(t, err)
			require.Equal(t, good, replaced)
		})
	}

	t.Run("unwritable directory", func(t *testing.T) {
		if os.Getuid() == 0 {
			t.Skip("root writes to read-only directories")
		}
		dir := t.TempDir()
		compileAndRunWithCache(t, dir)
		require.NoError(t, os.Remove(cacheEntry(t, dir)))
		entries := versionDir(t, dir)
		require.NoError(t, os.Chmod(entries, 0o500))
		t.Cleanup(func() { _ = os.Chmod(entries, 0o700) })
		compileAndRunWithCache(t, dir)
	})
}
