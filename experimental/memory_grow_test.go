package experimental_test

import (
	"context"
	"testing"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
	"github.com/tetratelabs/wazero/internal/platform"
	"github.com/tetratelabs/wazero/internal/testing/binaryencoding"
	"github.com/tetratelabs/wazero/internal/testing/require"
	"github.com/tetratelabs/wazero/internal/wasm"
)

type growEvent struct {
	phase string
	delta uint32
	size  uint32
}

type recordingGrowListener struct {
	allow  func(mem api.Memory, delta uint32) bool
	events []growEvent
}

func (l *recordingGrowListener) MemoryGrowing(mem api.Memory, delta uint32) bool {
	l.events = append(l.events, growEvent{phase: "growing", delta: delta, size: mem.Size()})
	if l.allow != nil {
		return l.allow(mem, delta)
	}
	return true
}

func (l *recordingGrowListener) MemoryGrown(mem api.Memory, delta uint32) {
	l.events = append(l.events, growEvent{phase: "grown", delta: delta, size: mem.Size()})
}

func TestWithMemoryGrowListener(t *testing.T) {
	const pageSize = 65536

	for _, engine := range []struct {
		name string
		cfg  func() wazero.RuntimeConfig
	}{
		{"interpreter", wazero.NewRuntimeConfigInterpreter},
		{"compiler", wazero.NewRuntimeConfigCompiler},
	} {
		t.Run(engine.name, func(t *testing.T) {
			if engine.name == "compiler" && !platform.CompilerSupported() {
				t.Skip("compiler unsupported on this platform")
			}

			r := wazero.NewRuntimeWithConfig(context.Background(), engine.cfg())
			defer r.Close(context.Background())

			// Defining module exports its 1-page (max 4-page) memory and a guest grow(delta) helper.
			defBin := binaryencoding.EncodeModule(&wasm.Module{
				TypeSection:     []wasm.FunctionType{{Params: []wasm.ValueType{wasm.ValueTypeI32}, Results: []wasm.ValueType{wasm.ValueTypeI32}}},
				FunctionSection: []wasm.Index{0},
				MemorySection:   &wasm.Memory{Min: 1, Cap: 1, Max: 4, IsMaxEncoded: true},
				ExportSection: []wasm.Export{
					{Name: "mem", Type: wasm.ExternTypeMemory, Index: 0},
					{Name: "grow", Type: wasm.ExternTypeFunc, Index: 0},
				},
				CodeSection: []wasm.Code{{Body: []byte{
					wasm.OpcodeLocalGet, 0,
					wasm.OpcodeMemoryGrow, 0,
					wasm.OpcodeEnd,
				}}},
			})

			allow := true
			ownerListener := &recordingGrowListener{allow: func(api.Memory, uint32) bool { return allow }}
			ownerCtx := experimental.WithMemoryGrowListener(context.Background(), ownerListener)

			defMod, err := r.InstantiateWithConfig(ownerCtx, defBin, wazero.NewModuleConfig().WithName("def"))
			require.NoError(t, err)

			// 1. Guest memory.grow(delta=1) invokes MemoryGrowing before and MemoryGrown after with updated size.
			growFn := defMod.ExportedFunction("grow")
			res, err := growFn.Call(context.Background(), 1)
			require.NoError(t, err)
			require.Equal(t, uint64(1), res[0])
			require.Equal(t, uint32(2*pageSize), defMod.Memory().Size())

			// 2. Guest memory.grow(delta=0) still fires both hooks with current size.
			res, err = growFn.Call(context.Background(), 0)
			require.NoError(t, err)
			require.Equal(t, uint64(2), res[0])

			// 3. Rejection via MemoryGrowing returning false fails guest memory.grow with -1 and skips MemoryGrown.
			allow = false
			res, err = growFn.Call(context.Background(), 1)
			require.NoError(t, err)
			require.Equal(t, uint64(0xffffffff), res[0])
			require.Equal(t, uint32(2*pageSize), defMod.Memory().Size())

			// 4. Bounds failure (exceeding max=4) returns -1 before invoking MemoryGrowing.
			allow = true
			res, err = growFn.Call(context.Background(), 5)
			require.NoError(t, err)
			require.Equal(t, uint64(0xffffffff), res[0])

			// 5. Host api.Memory.Grow also goes through the same listener.
			prev, ok := defMod.Memory().Grow(1)
			require.True(t, ok)
			require.Equal(t, uint32(2), prev)
			require.Equal(t, uint32(3*pageSize), defMod.Memory().Size())

			require.Equal(t, []growEvent{
				{phase: "growing", delta: 1, size: 1 * pageSize},
				{phase: "grown", delta: 1, size: 2 * pageSize},
				{phase: "growing", delta: 0, size: 2 * pageSize},
				{phase: "grown", delta: 0, size: 2 * pageSize},
				{phase: "growing", delta: 1, size: 2 * pageSize},
				{phase: "growing", delta: 1, size: 2 * pageSize},
				{phase: "grown", delta: 1, size: 3 * pageSize},
			}, ownerListener.events)

			// 6. Importing module with a different listener must NOT overwrite the defining module's listener.
			impBin := binaryencoding.EncodeModule(&wasm.Module{
				TypeSection:     []wasm.FunctionType{{Params: []wasm.ValueType{wasm.ValueTypeI32}, Results: []wasm.ValueType{wasm.ValueTypeI32}}},
				ImportSection:   []wasm.Import{{Module: "def", Name: "mem", Type: wasm.ExternTypeMemory, DescMem: &wasm.Memory{Min: 1, Max: 4, IsMaxEncoded: true}}},
				FunctionSection: []wasm.Index{0},
				ExportSection:   []wasm.Export{{Name: "grow", Type: wasm.ExternTypeFunc, Index: 0}},
				CodeSection: []wasm.Code{{Body: []byte{
					wasm.OpcodeLocalGet, 0,
					wasm.OpcodeMemoryGrow, 0,
					wasm.OpcodeEnd,
				}}},
			})
			impListener := &recordingGrowListener{}
			impCtx := experimental.WithMemoryGrowListener(context.Background(), impListener)
			impMod, err := r.InstantiateWithConfig(impCtx, impBin, wazero.NewModuleConfig().WithName("imp"))
			require.NoError(t, err)

			beforeCount := len(ownerListener.events)
			res, err = impMod.ExportedFunction("grow").Call(context.Background(), 1)
			require.NoError(t, err)
			require.Equal(t, uint64(3), res[0])
			require.Equal(t, 0, len(impListener.events))
			require.Equal(t, beforeCount+2, len(ownerListener.events))

			// 7. Passing nil clears an inherited listener from ctx.
			clearedCtx := experimental.WithMemoryGrowListener(ownerCtx, nil)
			clearedMod, err := r.InstantiateWithConfig(clearedCtx, defBin, wazero.NewModuleConfig().WithName("cleared"))
			require.NoError(t, err)
			beforeCount = len(ownerListener.events)
			_, ok = clearedMod.Memory().Grow(1)
			require.True(t, ok)
			require.Equal(t, beforeCount, len(ownerListener.events))
		})
	}
}
