package adhoc

import (
	"context"
	"testing"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/internal/leb128"
	"github.com/tetratelabs/wazero/internal/platform"
	"github.com/tetratelabs/wazero/internal/testing/binaryencoding"
	"github.com/tetratelabs/wazero/internal/testing/require"
	"github.com/tetratelabs/wazero/internal/wasm"
)

// vecOpcodeMod returns a module with a single exported function that adds two
// v128 values and extracts lane 0 as an i32. The vector opcodes are supplied
// so that the test can use non-minimal u32 LEB128 encodings.
func vecOpcodeMod(t *testing.T, v128ConstOp, i32x4AddOp, extractLaneOp []byte) []byte {
	t.Helper()
	body := []byte{wasm.OpcodeVecPrefix}
	body = append(body, v128ConstOp...)
	body = append(body, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	body = append(body, wasm.OpcodeVecPrefix)
	body = append(body, v128ConstOp...)
	body = append(body, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	body = append(body, wasm.OpcodeVecPrefix)
	body = append(body, i32x4AddOp...)
	body = append(body, wasm.OpcodeVecPrefix)
	body = append(body, extractLaneOp...)
	body = append(body, 0, wasm.OpcodeEnd)

	return binaryencoding.EncodeModule(&wasm.Module{
		TypeSection:     []wasm.FunctionType{{Results: []wasm.ValueType{wasm.ValueTypeI32}}},
		FunctionSection: []wasm.Index{0},
		CodeSection:     []wasm.Code{{Body: body}},
		ExportSection:   []wasm.Export{{Name: "test", Type: wasm.ExternTypeFunc, Index: 0}},
	})
}

func TestVecOpcodeLEB128(t *testing.T) {
	configs := []struct {
		name   string
		config wazero.RuntimeConfig
	}{
		{"interpreter", wazero.NewRuntimeConfigInterpreter()},
	}
	if platform.CompilerSupported() {
		configs = append(configs, struct {
			name   string
			config wazero.RuntimeConfig
		}{"compiler", wazero.NewRuntimeConfigCompiler()})
	}

	padded := func(v byte, width int) []byte {
		out := leb128.EncodeUint32(uint32(v))
		for len(out) < width {
			last := out[len(out)-1]
			out[len(out)-1] = last | 0x80
			out = append(out, 0x00)
		}
		return out
	}

	for _, tc := range configs {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			r := wazero.NewRuntimeWithConfig(ctx, tc.config.WithCoreFeatures(api.CoreFeaturesV2))
			defer r.Close(ctx)

			for _, width := range []int{1, 2, 3, 5} {
				t.Run("v128 opcodes padded to "+string(rune('0'+width))+" bytes", func(t *testing.T) {
					bin := vecOpcodeMod(t,
						padded(byte(wasm.OpcodeVecV128Const), width),
						padded(byte(wasm.OpcodeVecI32x4Add), width),
						padded(byte(wasm.OpcodeVecI32x4ExtractLane), width),
					)
					mod, err := r.Instantiate(ctx, bin)
					require.NoError(t, err)
					defer mod.Close(ctx)

					res, err := mod.ExportedFunction("test").Call(ctx)
					require.NoError(t, err)
					require.Equal(t, uint64(3), res[0])
				})
			}

			t.Run("unknown vector opcode above 0xff", func(t *testing.T) {
				bin := vecOpcodeMod(t,
					[]byte{byte(wasm.OpcodeVecV128Const)},
					[]byte{0x8b, 0x02},
					[]byte{byte(wasm.OpcodeVecI32x4ExtractLane)},
				)
				_, err := r.Instantiate(ctx, bin)
				require.Error(t, err)
			})

			t.Run("v128.const global initializer with padded opcode", func(t *testing.T) {
				expr := append([]byte{wasm.OpcodeVecPrefix}, padded(byte(wasm.OpcodeVecV128Const), 3)...)
				expr = append(expr, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, wasm.OpcodeEnd)
				bin := binaryencoding.EncodeModule(&wasm.Module{
					TypeSection:     []wasm.FunctionType{{}},
					FunctionSection: []wasm.Index{0},
					GlobalSection:   []wasm.Global{{Type: wasm.GlobalType{ValType: wasm.ValueTypeV128}, Init: wasm.ConstantExpression{Data: expr}}},
					CodeSection:     []wasm.Code{{Body: []byte{wasm.OpcodeEnd}}},
					ExportSection: []wasm.Export{
						{Name: "test", Type: wasm.ExternTypeFunc, Index: 0},
						{Name: "g", Type: wasm.ExternTypeGlobal, Index: 0},
					},
				})
				mod, err := r.Instantiate(ctx, bin)
				require.NoError(t, err)
				defer mod.Close(ctx)
				require.NotNil(t, mod.ExportedGlobal("g"))
			})

			t.Run("vector opcode truncated", func(t *testing.T) {
				body := []byte{wasm.OpcodeVecPrefix, 0x80, wasm.OpcodeEnd}
				bin := binaryencoding.EncodeModule(&wasm.Module{
					TypeSection:     []wasm.FunctionType{{}},
					FunctionSection: []wasm.Index{0},
					CodeSection:     []wasm.Code{{Body: body}},
					ExportSection:   []wasm.Export{{Name: "test", Type: wasm.ExternTypeFunc, Index: 0}},
				})
				_, err := r.Instantiate(ctx, bin)
				require.Error(t, err)
			})
		})
	}
}
