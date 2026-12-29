package adhoc

import (
	"context"
	"fmt"
	"testing"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
	"github.com/tetratelabs/wazero/internal/engine/wazevo/testcases"
	"github.com/tetratelabs/wazero/internal/platform"
	"github.com/tetratelabs/wazero/internal/testing/binaryencoding"
	"github.com/tetratelabs/wazero/internal/testing/require"
	"github.com/tetratelabs/wazero/internal/wasm"
	"github.com/tetratelabs/wazero/internal/wasmruntime"
)

// TestE2E_tail_call_import implements a test case similar to testcases.TailCallManyParams,
// exercising the fall back to a traditional call in case of a large number of parameters,
// but the tail call invokes a host function.
func TestE2E_tail_call_import(t *testing.T) {
	ctx := context.Background()

	for _, tc := range []struct {
		name string
		cfg  wazero.RuntimeConfig
	}{
		{"interpreter", wazero.NewRuntimeConfigInterpreter()},
		{"default", wazero.NewRuntimeConfig()},
	} {

		config := tc.cfg.WithCoreFeatures(api.CoreFeaturesV2 | experimental.CoreFeaturesTailCall)

		t.Run(tc.name, func(t *testing.T) {
			r := wazero.NewRuntimeWithConfig(ctx, config)
			defer func() {
				require.NoError(t, r.Close(ctx))
			}()

			var expectedMod api.Module

			b := r.NewHostModuleBuilder("env")
			b.NewFunctionBuilder().WithFunc(func(ctx2 context.Context, mod api.Module, a, b, c, d, e, f, g, h int32) int32 {
				require.Equal(t, expectedMod, mod)
				require.Equal(t, ctx, ctx2)
				return a + b + c + d + e + f + g + h
			}).Export("imported_callee")

			_, err := b.Instantiate(ctx)
			require.NoError(t, err)

			m := &wasm.Module{
				TypeSection: []wasm.FunctionType{
					{Params: []wasm.ValueType{i32, i32, i32, i32, i32, i32, i32}, Results: []wasm.ValueType{i32}},      // type 0: (i32 x 7) -> i32
					{Params: []wasm.ValueType{i32, i32, i32, i32, i32, i32, i32, i32}, Results: []wasm.ValueType{i32}}, // type 1: (i32 x 8) -> i32 (for imported function)
				},
				ImportFunctionCount: 1,
				ImportSection: []wasm.Import{{
					Module:   "env",
					Name:     "imported_callee",
					Type:     wasm.ExternTypeFunc,
					DescFunc: 1, // Points to the type in TypeSection
				}},
				FunctionSection: []wasm.Index{0, 0}, // entry (type 0), caller (type 0)
				CodeSection: []wasm.Code{
					{ // entry(a,b,c,d,e,f,g) -> caller(a,b,c,d,e,f,g)
						Body: []byte{
							wasm.OpcodeLocalGet, 0, // a
							wasm.OpcodeLocalGet, 1, // b
							wasm.OpcodeLocalGet, 2, // c
							wasm.OpcodeLocalGet, 3, // d
							wasm.OpcodeLocalGet, 4, // e
							wasm.OpcodeLocalGet, 5, // f
							wasm.OpcodeLocalGet, 6, // g
							wasm.OpcodeCall, 2, // call caller(a,b,c,d,e,f,g)
							wasm.OpcodeEnd,
						},
					},
					// The following reproduces a similar case found in the SQLite codebase
					{ // caller(a,b,c,d,e,f,g) -> tail call imported_callee(a,b,c,d|128,0,e,f,g)
						Body: []byte{
							wasm.OpcodeLocalGet, 0, // a
							wasm.OpcodeLocalGet, 1, // b
							wasm.OpcodeLocalGet, 2, // c
							wasm.OpcodeLocalGet, 3, // d
							wasm.OpcodeI32Const, 31, // const 31 (like SQLite)
							wasm.OpcodeI32And,            // d & 31
							wasm.OpcodeI32Const, 0x80, 1, // const 128 (like SQLite)
							wasm.OpcodeI32Or,       // (d & 31) | 128
							wasm.OpcodeI32Const, 0, // const 0 (like SQLite)
							wasm.OpcodeLocalGet, 4, // e
							wasm.OpcodeLocalGet, 5, // f
							wasm.OpcodeLocalGet, 6, // g
							wasm.OpcodeTailCallReturnCall, 0, // tail call imported_callee (index 0 in imported functions)
							wasm.OpcodeEnd,
						},
					},
				},
				ExportSection: []wasm.Export{{
					Name:  testcases.ExportedFunctionName,
					Type:  wasm.ExternTypeFunc,
					Index: 1, // entry function (index 0 is imported function)
				}},
			}

			compiled, err := r.CompileModule(ctx, binaryencoding.EncodeModule(m))
			require.NoError(t, err)

			inst, err := r.InstantiateModule(ctx, compiled, wazero.NewModuleConfig())
			require.NoError(t, err)

			expectedMod = inst

			f := inst.ExportedFunction(testcases.ExportedFunctionName)
			require.NotNil(t, f)

			// entry(1,2,3,4,5,6,7) -> caller(1,2,3,4,5,6,7) -> imported_callee(1,2,3,132,0,5,6,7) = 1+2+3+132+0+5+6+7 = 156
			res, err := f.Call(ctx, 1, 2, 3, 4, 5, 6, 7)
			require.NoError(t, err)
			require.Equal(t, []uint64{156}, res)
		})
	}
}

// TestE2E_tail_call_import_indirect implements a test case similar to testcases.TailCallManyParams,
// exercising the fall back to a traditional call in case of a large number of parameters,
// but the tail call invokes a host function and it is an indirect call.
func TestE2E_tail_call_import_indirect(t *testing.T) {
	ctx := context.Background()

	for _, tc := range []struct {
		name string
		cfg  wazero.RuntimeConfig
	}{
		{"interpreter", wazero.NewRuntimeConfigInterpreter()},
		{"default", wazero.NewRuntimeConfig()},
	} {

		config := tc.cfg.WithCoreFeatures(api.CoreFeaturesV2 | experimental.CoreFeaturesTailCall)

		t.Run(tc.name, func(t *testing.T) {
			r := wazero.NewRuntimeWithConfig(ctx, config)
			defer func() {
				require.NoError(t, r.Close(ctx))
			}()

			var expectedMod api.Module

			b := r.NewHostModuleBuilder("env")
			b.NewFunctionBuilder().WithFunc(func(ctx2 context.Context, mod api.Module, a, b, c, d, e, f, g, h int32) int32 {
				require.Equal(t, expectedMod, mod)
				require.Equal(t, ctx, ctx2)
				return a + b + c + d + e + f + g + h
			}).Export("imported_callee")

			_, err := b.Instantiate(ctx)
			require.NoError(t, err)

			// Then define the main module
			m := &wasm.Module{
				TypeSection: []wasm.FunctionType{
					{Params: []wasm.ValueType{i32, i32, i32, i32, i32, i32, i32}, Results: []wasm.ValueType{i32}},      // type 0: (i32 x 7) -> i32
					{Params: []wasm.ValueType{i32, i32, i32, i32, i32, i32, i32, i32}, Results: []wasm.ValueType{i32}}, // type 1: (i32 x 8) -> i32 (for imported function)
				},
				ImportFunctionCount: 1,
				ImportSection: []wasm.Import{{
					Module:   "env",
					Name:     "imported_callee",
					Type:     wasm.ExternTypeFunc,
					DescFunc: 1, // Points to the type in TypeSection
				}},
				FunctionSection: []wasm.Index{0, 0}, // entry (type 0), caller (type 0)
				TableSection: []wasm.Table{{
					Type: wasm.RefTypeFuncref,
					Min:  1, Max: &[]uint32{1}[0], // Table with 1 element
				}},
				ElementSection: []wasm.ElementSegment{{
					OffsetExpr: wasm.NewConstantExpressionFromI32(0),
					Init: []wasm.ConstantExpression{
						wasm.NewConstantExpressionFromOpcode(wasm.OpcodeRefFunc, []byte{0}),
					},
					Mode: wasm.ElementModeActive,
				}},
				CodeSection: []wasm.Code{
					{ // entry(a,b,c,d,e,f,g) -> caller(a,b,c,d,e,f,g)
						Body: []byte{
							wasm.OpcodeLocalGet, 0, // a
							wasm.OpcodeLocalGet, 1, // b
							wasm.OpcodeLocalGet, 2, // c
							wasm.OpcodeLocalGet, 3, // d
							wasm.OpcodeLocalGet, 4, // e
							wasm.OpcodeLocalGet, 5, // f
							wasm.OpcodeLocalGet, 6, // g
							wasm.OpcodeCall, 2, // call caller(a,b,c,d,e,f,g)
							wasm.OpcodeEnd,
						},
					},
					// The following reproduces a similar case found in the SQLite codebase
					{ // caller(a,b,c,d,e,f,g) -> tail call indirect imported_callee(a,b,c,d|128,0,e,f,g)
						Body: []byte{
							wasm.OpcodeLocalGet, 0, // a
							wasm.OpcodeLocalGet, 1, // b
							wasm.OpcodeLocalGet, 2, // c
							wasm.OpcodeLocalGet, 3, // d
							wasm.OpcodeI32Const, 31, // const 31 (like SQLite)
							wasm.OpcodeI32And,            // d & 31
							wasm.OpcodeI32Const, 0x80, 1, // const 128 (like SQLite)
							wasm.OpcodeI32Or,       // (d & 31) | 128
							wasm.OpcodeI32Const, 0, // const 0 (like SQLite)
							wasm.OpcodeLocalGet, 4, // e
							wasm.OpcodeLocalGet, 5, // f
							wasm.OpcodeLocalGet, 6, // g
							wasm.OpcodeI32Const, 0, // table index 0
							wasm.OpcodeTailCallReturnCallIndirect, 1, 0, // tail call indirect type 1, table 0
							wasm.OpcodeEnd,
						},
					},
				},
				ExportSection: []wasm.Export{{
					Name:  testcases.ExportedFunctionName,
					Type:  wasm.ExternTypeFunc,
					Index: 1, // entry function (index 0 is imported function)
				}},
			}

			compiled, err := r.CompileModule(ctx, binaryencoding.EncodeModule(m))
			require.NoError(t, err)

			inst, err := r.InstantiateModule(ctx, compiled, wazero.NewModuleConfig())
			require.NoError(t, err)

			expectedMod = inst

			f := inst.ExportedFunction(testcases.ExportedFunctionName)
			require.NotNil(t, f)

			// Test with some sample values
			// entry(1,2,3,4,5,6,7) -> caller(1,2,3,4,5,6,7) -> imported_callee(1,2,3,132,0,5,6,7) = 1+2+3+132+0+5+6+7 = 156
			res, err := f.Call(ctx, 1, 2, 3, 4, 5, 6, 7)
			require.NoError(t, err)
			require.Equal(t, []uint64{156}, res)
		})
	}
}

// TestE2E_tail_call_listener ensures that the compiler calls After or Abort for each Before,
// also for functions that end in a tail call.
func TestE2E_tail_call_listener(t *testing.T) {
	if !platform.CompilerSupported() {
		t.Skip()
	}

	// Function indexes in the module under test.
	const (
		host = iota // imported from a host module
		inc         // imported from another Wasm module
		count
		trap
		sum
	)

	// Type 0 is used by all functions but sum, which has too many parameters to pass them all in registers.
	types := []wasm.FunctionType{
		{Params: []wasm.ValueType{i32}, Results: []wasm.ValueType{i32}},
		{Params: []wasm.ValueType{i32, i32, i32, i32, i32, i32, i32, i32, i32, i32}, Results: []wasm.ValueType{i32}},
	}

	for _, tc := range []struct {
		name string
		// tailCall returns the instructions for a tail call of the function fn of the type typ.
		tailCall func(fn, typ byte) []byte
	}{
		{"return_call", func(fn, _ byte) []byte {
			return []byte{wasm.OpcodeTailCallReturnCall, fn}
		}},
		{"return_call_indirect", func(fn, typ byte) []byte {
			return []byte{wasm.OpcodeI32Const, fn, wasm.OpcodeTailCallReturnCallIndirect, typ, 0}
		}},
		{"return_call_ref", func(fn, typ byte) []byte {
			return []byte{wasm.OpcodeRefFunc, fn, wasm.OpcodeReturnCallRef, typ}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// forward returns the body of a function which passes its parameter on in a tail call.
			forward := func(fn byte) wasm.Code {
				body := append([]byte{wasm.OpcodeLocalGet, 0}, tc.tailCall(fn, 0)...)
				return wasm.Code{Body: append(body, wasm.OpcodeEnd)}
			}

			countBody := []byte{
				wasm.OpcodeLocalGet, 0,
				wasm.OpcodeI32Eqz,
				wasm.OpcodeIf, 0x7f, // (result i32)
				wasm.OpcodeI32Const, 42,
				wasm.OpcodeElse,
				wasm.OpcodeLocalGet, 0,
				wasm.OpcodeI32Const, 1,
				wasm.OpcodeI32Sub,
			}
			countBody = append(countBody, tc.tailCall(count, 0)...)
			countBody = append(countBody, wasm.OpcodeEnd, wasm.OpcodeEnd)

			tailSumBody := []byte{wasm.OpcodeLocalGet, 0}
			for i := byte(1); i < 10; i++ {
				tailSumBody = append(tailSumBody, wasm.OpcodeI32Const, i)
			}
			tailSumBody = append(tailSumBody, tc.tailCall(sum, 1)...)
			tailSumBody = append(tailSumBody, wasm.OpcodeEnd)

			sumBody := []byte{wasm.OpcodeLocalGet, 0}
			for i := byte(1); i < 10; i++ {
				sumBody = append(sumBody, wasm.OpcodeLocalGet, i, wasm.OpcodeI32Add)
			}
			sumBody = append(sumBody, wasm.OpcodeEnd)

			names := []string{"host", "inc", "count", "trap", "sum", "tail_trap", "tail_host", "tail_inc", "tail_sum"}
			m := &wasm.Module{
				TypeSection:         types,
				ImportFunctionCount: 2,
				ImportSection: []wasm.Import{
					{Module: "env", Name: "host", Type: wasm.ExternTypeFunc, DescFunc: 0},
					{Module: "lib", Name: "inc", Type: wasm.ExternTypeFunc, DescFunc: 0},
				},
				FunctionSection: []wasm.Index{0, 0, 1, 0, 0, 0, 0},
				TableSection:    []wasm.Table{{Type: wasm.RefTypeFuncref, Min: uint32(len(names))}},
				CodeSection: []wasm.Code{
					{Body: countBody},
					{Body: []byte{wasm.OpcodeUnreachable, wasm.OpcodeEnd}},
					{Body: sumBody},
					forward(trap),
					forward(host),
					forward(inc),
					{Body: tailSumBody},
				},
				NameSection: &wasm.NameSection{},
			}
			elem := wasm.ElementSegment{OffsetExpr: wasm.NewConstantExpressionFromI32(0), Type: wasm.RefTypeFuncref, Mode: wasm.ElementModeActive}
			for i, name := range names {
				elem.Init = append(elem.Init, wasm.NewConstantExpressionFromOpcode(wasm.OpcodeRefFunc, []byte{byte(i)}))
				m.NameSection.FunctionNames = append(m.NameSection.FunctionNames, wasm.NameAssoc{Index: wasm.Index(i), Name: name})
				m.ExportSection = append(m.ExportSection, wasm.Export{Name: name, Type: wasm.ExternTypeFunc, Index: wasm.Index(i)})
			}
			m.ElementSection = []wasm.ElementSegment{elem}

			lib := &wasm.Module{
				TypeSection:     types,
				FunctionSection: []wasm.Index{0},
				CodeSection: []wasm.Code{{Body: []byte{
					wasm.OpcodeLocalGet, 0, wasm.OpcodeI32Const, 1, wasm.OpcodeI32Add, wasm.OpcodeEnd,
				}}},
				ExportSection: []wasm.Export{{Name: "inc", Type: wasm.ExternTypeFunc, Index: 0}},
				NameSection: &wasm.NameSection{
					ModuleName:    "lib",
					FunctionNames: wasm.NameMap{{Index: 0, Name: "inc"}},
				},
			}

			var events []string
			ctx := experimental.WithFunctionListenerFactory(context.Background(), &fnListener{
				beforeFn: func(_ context.Context, _ api.Module, def api.FunctionDefinition, _ []uint64, _ experimental.StackIterator) {
					events = append(events, "before "+def.Name())
				},
				afterFn: func(_ context.Context, _ api.Module, def api.FunctionDefinition, results []uint64) {
					events = append(events, fmt.Sprintf("after %s %v", def.Name(), results))
				},
				abortFn: func(_ context.Context, _ api.Module, def api.FunctionDefinition, _ any) {
					events = append(events, "abort "+def.Name())
				},
			})

			r := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigCompiler().WithCoreFeatures(
				api.CoreFeaturesV2|experimental.CoreFeaturesTailCall|experimental.CoreFeaturesTypedFunctionReferences))
			defer func() {
				require.NoError(t, r.Close(ctx))
			}()

			_, err := r.NewHostModuleBuilder("env").NewFunctionBuilder().
				WithFunc(func(n int32) int32 { return n + 100 }).Export("host").Instantiate(ctx)
			require.NoError(t, err)
			_, err = r.Instantiate(ctx, binaryencoding.EncodeModule(lib))
			require.NoError(t, err)
			inst, err := r.Instantiate(ctx, binaryencoding.EncodeModule(m))
			require.NoError(t, err)

			// countCalls are the calls of count(1000).
			countCalls := make([]string, 1001)
			for i := range countCalls {
				countCalls[i] = "count"
			}

			for _, call := range []struct {
				fn     string
				param  uint64
				calls  []string // expected calls, from the outermost to the innermost
				result uint64
				err    error
			}{
				{fn: "count", param: 1000, calls: countCalls, result: 42},
				{fn: "tail_host", param: 5, calls: []string{"tail_host", "host"}, result: 105},
				{fn: "tail_inc", param: 5, calls: []string{"tail_inc", "inc"}, result: 6},
				{fn: "tail_sum", param: 5, calls: []string{"tail_sum", "sum"}, result: 50},
				{fn: "tail_trap", param: 5, calls: []string{"tail_trap", "trap"}, err: wasmruntime.ErrRuntimeUnreachable},
			} {
				t.Run(call.fn, func(t *testing.T) {
					events = nil
					res, err := inst.ExportedFunction(call.fn).Call(ctx, call.param)

					var expected []string
					for _, name := range call.calls {
						expected = append(expected, "before "+name)
					}
					for i := len(call.calls) - 1; i >= 0; i-- {
						if call.err != nil {
							expected = append(expected, "abort "+call.calls[i])
						} else {
							expected = append(expected, fmt.Sprintf("after %s [%d]", call.calls[i], call.result))
						}
					}

					if call.err != nil {
						require.ErrorIs(t, err, call.err)
					} else {
						require.NoError(t, err)
						require.Equal(t, []uint64{call.result}, res)
					}
					require.Equal(t, expected, events)
				})
			}
		})
	}
}
