package binary

import (
	"testing"

	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
	"github.com/tetratelabs/wazero/internal/leb128"
	"github.com/tetratelabs/wazero/internal/testing/binaryencoding"
	"github.com/tetratelabs/wazero/internal/testing/dwarftestdata"
	"github.com/tetratelabs/wazero/internal/testing/require"
	"github.com/tetratelabs/wazero/internal/wasm"
)

// TestDecodeModule relies on unit tests for Module.Encode, specifically that the encoding is both known and correct.
// This avoids having to copy/paste or share variables to assert against byte arrays.
func TestDecodeModule(t *testing.T) {
	i32, f32 := wasm.ValueTypeI32, wasm.ValueTypeF32
	zero := uint32(0)

	tests := []struct {
		name  string
		input *wasm.Module // round trip test!
	}{
		{
			name:  "empty",
			input: &wasm.Module{},
		},
		{
			name:  "only name section",
			input: &wasm.Module{NameSection: &wasm.NameSection{ModuleName: "simple"}},
		},
		{
			name: "type section",
			input: &wasm.Module{
				TypeSection: []wasm.FunctionType{
					{},
					{Params: []wasm.ValueType{i32, i32}, Results: []wasm.ValueType{i32}},
					{Params: []wasm.ValueType{i32, i32, i32, i32}, Results: []wasm.ValueType{i32}},
				},
			},
		},
		{
			name: "type and import section",
			input: &wasm.Module{
				ImportFunctionCount: 2,
				ImportTableCount:    1,
				ImportMemoryCount:   1,
				ImportGlobalCount:   3,
				TypeSection: []wasm.FunctionType{
					{Params: []wasm.ValueType{i32, i32}, Results: []wasm.ValueType{i32}},
					{Params: []wasm.ValueType{f32, f32}, Results: []wasm.ValueType{f32}},
				},
				ImportSection: []wasm.Import{
					{
						Module: "Math", Name: "Mul",
						Type:         wasm.ExternTypeFunc,
						DescFunc:     1,
						IndexPerType: 0,
					},
					{
						Module: "foo", Name: "bar",
						Type:         wasm.ExternTypeTable,
						DescTable:    wasm.Table{Type: wasm.ValueTypeFuncref},
						IndexPerType: 0,
					},
					{
						Module: "Math", Name: "Add",
						Type:         wasm.ExternTypeFunc,
						DescFunc:     0,
						IndexPerType: 1,
					},
					{
						Module: "bar", Name: "mem",
						Type:         wasm.ExternTypeMemory,
						DescMem:      &wasm.Memory{IsMaxEncoded: true},
						IndexPerType: 0,
					},
					{
						Module: "foo", Name: "bar2",
						Type:         wasm.ExternTypeGlobal,
						DescGlobal:   wasm.GlobalType{ValType: wasm.ValueTypeI32},
						IndexPerType: 0,
					},
					{
						Module: "foo", Name: "bar3",
						Type:         wasm.ExternTypeGlobal,
						DescGlobal:   wasm.GlobalType{ValType: wasm.ValueTypeI32},
						IndexPerType: 1,
					},
					{
						Module: "foo", Name: "bar4",
						Type:         wasm.ExternTypeGlobal,
						DescGlobal:   wasm.GlobalType{ValType: wasm.ValueTypeI32},
						IndexPerType: 2,
					},
				},
			},
		},
		{
			name: "table and memory section",
			input: &wasm.Module{
				TableSection:  []wasm.Table{{Min: 3, Type: wasm.RefTypeFuncref}},
				MemorySection: &wasm.Memory{Min: 1, Cap: 1, Max: 1, IsMaxEncoded: true},
			},
		},
		{
			name: "type function and start section",
			input: &wasm.Module{
				ImportFunctionCount: 1,
				TypeSection:         []wasm.FunctionType{{}},
				ImportSection: []wasm.Import{{
					Module: "", Name: "hello",
					Type:     wasm.ExternTypeFunc,
					DescFunc: 0,
				}},
				StartSection: &zero,
			},
		},
	}

	for _, tt := range tests {
		tc := tt

		t.Run(tc.name, func(t *testing.T) {
			m, e := DecodeModule(binaryencoding.EncodeModule(tc.input), api.CoreFeaturesV1, wasm.MemoryLimitPages, false, false, false)
			require.NoError(t, e)
			// Set the FunctionType keys on the input.
			for i := range tc.input.TypeSection {
				tp := &(tc.input.TypeSection)[i]
				_ = tp.String()
			}
			if len(tc.input.ImportSection) > 0 {
				expImportPerModule := make(map[string][]*wasm.Import)
				for i := range m.ImportSection {
					imp := &m.ImportSection[i]
					expImportPerModule[imp.Module] = append(expImportPerModule[imp.Module], imp)
				}
				tc.input.ImportPerModule = expImportPerModule
			}
			require.Equal(t, tc.input, m)
		})
	}

	t.Run("skips custom section", func(t *testing.T) {
		input := append(append(Magic, version...),
			wasm.SectionIDCustom, 0xf, // 15 bytes in this section
			0x04, 'm', 'e', 'm', 'e',
			1, 2, 3, 4, 5, 6, 7, 8, 9, 0)
		m, e := DecodeModule(input, api.CoreFeaturesV1, wasm.MemoryLimitPages, false, false, false)
		require.NoError(t, e)
		require.Equal(t, &wasm.Module{}, m)
	})

	t.Run("reads custom sections", func(t *testing.T) {
		input := append(append(Magic, version...),
			wasm.SectionIDCustom, 0xf, // 15 bytes in this section
			0x04, 'm', 'e', 'm', 'e',
			1, 2, 3, 4, 5, 6, 7, 8, 9, 0)
		m, e := DecodeModule(input, api.CoreFeaturesV2, wasm.MemoryLimitPages, false, false, true)
		require.NoError(t, e)
		require.Equal(t, &wasm.Module{
			CustomSections: []*wasm.CustomSection{
				{
					Name: "meme",
					Data: []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 0},
				},
			},
		}, m)
	})

	t.Run("skips custom section, but not name", func(t *testing.T) {
		input := append(append(Magic, version...),
			wasm.SectionIDCustom, 0xf, // 15 bytes in this section
			0x04, 'm', 'e', 'm', 'e',
			1, 2, 3, 4, 5, 6, 7, 8, 9, 0,
			wasm.SectionIDCustom, 0x0e, // 14 bytes in this section
			0x04, 'n', 'a', 'm', 'e',
			subsectionIDModuleName, 0x07, // 7 bytes in this subsection
			0x06, // the Module name simple is 6 bytes long
			's', 'i', 'm', 'p', 'l', 'e')
		m, e := DecodeModule(input, api.CoreFeaturesV1, wasm.MemoryLimitPages, false, false, false)
		require.NoError(t, e)
		require.Equal(t, &wasm.Module{NameSection: &wasm.NameSection{ModuleName: "simple"}}, m)
	})

	t.Run("read custom sections and name separately", func(t *testing.T) {
		input := append(append(Magic, version...),
			wasm.SectionIDCustom, 0xf, // 15 bytes in this section
			0x04, 'm', 'e', 'm', 'e',
			1, 2, 3, 4, 5, 6, 7, 8, 9, 0,
			wasm.SectionIDCustom, 0x0e, // 14 bytes in this section
			0x04, 'n', 'a', 'm', 'e',
			subsectionIDModuleName, 0x07, // 7 bytes in this subsection
			0x06, // the Module name simple is 6 bytes long
			's', 'i', 'm', 'p', 'l', 'e')
		m, e := DecodeModule(input, api.CoreFeaturesV2, wasm.MemoryLimitPages, false, false, true)
		require.NoError(t, e)
		require.Equal(t, &wasm.Module{
			NameSection: &wasm.NameSection{ModuleName: "simple"},
			CustomSections: []*wasm.CustomSection{
				{
					Name: "meme",
					Data: []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 0},
				},
			},
		}, m)
	})

	t.Run("empty custom sections", func(t *testing.T) {
		emptyNamedAtEOF := append(append(Magic, version...),
			wasm.SectionIDCustom, 0x04, // 4 bytes: name length + "bla", 0 payload bytes
			0x03, 'b', 'l', 'a')
		emptyNameAtEOF := append(append(Magic, version...),
			wasm.SectionIDCustom, 0x01, // 1 byte: empty name, 0 payload bytes
			0x00)
		emptyFollowedByCustom := append(append(Magic, version...),
			wasm.SectionIDCustom, 0x04,
			0x03, 'b', 'l', 'a',
			wasm.SectionIDCustom, 0x06,
			0x03, 'f', 'o', 'o', 0xaa, 0xbb)
		emptyFollowedByName := append(append(Magic, version...),
			wasm.SectionIDCustom, 0x04,
			0x03, 'b', 'l', 'a',
			wasm.SectionIDCustom, 0x0e,
			0x04, 'n', 'a', 'm', 'e',
			subsectionIDModuleName, 0x07,
			0x06, 's', 'i', 'm', 'p', 'l', 'e')

		customTests := []struct {
			name                string
			input               []byte
			dwarfEnabled        bool
			storeCustomSections bool
			expected            *wasm.Module
		}{
			{
				name:                "empty payload at EOF (storeCustomSections)",
				input:               emptyNamedAtEOF,
				storeCustomSections: true,
				expected: &wasm.Module{
					CustomSections: []*wasm.CustomSection{
						{Name: "bla", Data: []byte{}},
					},
				},
			},
			{
				name:         "empty payload at EOF (dwarfEnabled)",
				input:        emptyNamedAtEOF,
				dwarfEnabled: true,
				expected: &wasm.Module{
					CustomSections: []*wasm.CustomSection{
						{Name: "bla", Data: []byte{}},
					},
				},
			},
			{
				name:     "empty payload at EOF (skipped)",
				input:    emptyNamedAtEOF,
				expected: &wasm.Module{},
			},
			{
				name:                "empty name and payload at EOF",
				input:               emptyNameAtEOF,
				storeCustomSections: true,
				expected: &wasm.Module{
					CustomSections: []*wasm.CustomSection{
						{Name: "", Data: []byte{}},
					},
				},
			},
			{
				name:                "empty payload followed by another custom section",
				input:               emptyFollowedByCustom,
				storeCustomSections: true,
				expected: &wasm.Module{
					CustomSections: []*wasm.CustomSection{
						{Name: "bla", Data: []byte{}},
						{Name: "foo", Data: []byte{0xaa, 0xbb}},
					},
				},
			},
			{
				name:                "empty payload followed by name section",
				input:               emptyFollowedByName,
				storeCustomSections: true,
				expected: &wasm.Module{
					NameSection: &wasm.NameSection{ModuleName: "simple"},
					CustomSections: []*wasm.CustomSection{
						{Name: "bla", Data: []byte{}},
					},
				},
			},
		}

		for _, tc := range customTests {
			t.Run(tc.name, func(t *testing.T) {
				m, err := DecodeModule(tc.input, api.CoreFeaturesV2, wasm.MemoryLimitPages, false, tc.dwarfEnabled, tc.storeCustomSections)
				require.NoError(t, err)
				if tc.dwarfEnabled {
					require.NotNil(t, m.DWARFLines)
					m.DWARFLines = nil
				}
				require.Equal(t, tc.expected, m)
			})
		}
	})

	t.Run("DWARF enabled", func(t *testing.T) {
		m, err := DecodeModule(dwarftestdata.ZigWasm, api.CoreFeaturesV2, wasm.MemoryLimitPages, false, true, true)
		require.NoError(t, err)
		require.NotNil(t, m.DWARFLines)
	})

	t.Run("DWARF disabled", func(t *testing.T) {
		m, err := DecodeModule(dwarftestdata.ZigWasm, api.CoreFeaturesV2, wasm.MemoryLimitPages, false, false, true)
		require.NoError(t, err)
		require.Nil(t, m.DWARFLines)
	})

	t.Run("data count section disabled", func(t *testing.T) {
		input := append(append(Magic, version...),
			wasm.SectionIDDataCount, 1, 0)
		_, e := DecodeModule(input, api.CoreFeaturesV1, wasm.MemoryLimitPages, false, false, false)
		require.EqualError(t, e, `data count section not supported as feature "bulk-memory-operations" is disabled`)
	})
}

func TestDecodeModule_Errors(t *testing.T) {
	tests := []struct {
		name        string
		input       []byte
		expectedErr string
	}{
		{
			name:        "wrong magic",
			input:       []byte("wasm\x01\x00\x00\x00"),
			expectedErr: "invalid magic number",
		},
		{
			name:        "wrong version",
			input:       []byte("\x00asm\x01\x00\x00\x01"),
			expectedErr: "invalid version header",
		},
		{
			name: "invalid section order",
			input: append(append(Magic, version...),
				wasm.SectionIDType, 4, 1, 0x60, 0, 0,
				wasm.SectionIDFunction, 2, 1, 0,
				wasm.SectionIDCode, 4, 1,
				2, 0, wasm.OpcodeEnd,
				wasm.SectionIDStart, 1, 0,
				wasm.SectionIDStart, 1, 0,
			),
			expectedErr: `invalid section order`,
		},
		{
			name: "redundant name section",
			input: append(append(Magic, version...),
				wasm.SectionIDCustom, 0x09, // 9 bytes in this section
				0x04, 'n', 'a', 'm', 'e',
				subsectionIDModuleName, 0x02, 0x01, 'x',
				wasm.SectionIDCustom, 0x09, // 9 bytes in this section
				0x04, 'n', 'a', 'm', 'e',
				subsectionIDModuleName, 0x02, 0x01, 'x'),
			expectedErr: "section custom: redundant custom section name",
		},
	}

	for _, tt := range tests {
		tc := tt

		t.Run(tc.name, func(t *testing.T) {
			_, e := DecodeModule(tc.input, api.CoreFeaturesV1, wasm.MemoryLimitPages, false, false, false)
			require.EqualError(t, e, tc.expectedErr)
		})
	}
}

func TestDecodeModule_CustomSectionErrors(t *testing.T) {
	tests := []struct {
		name        string
		input       []byte
		expectedErr string
	}{
		{
			name: "truncated payload at EOF",
			input: append(append(Magic, version...),
				wasm.SectionIDCustom, 0x05, // declares 1 payload byte after "bla", none present
				0x03, 'b', 'l', 'a'),
			expectedErr: "failed to read custom section name[bla]: unexpected EOF",
		},
		{
			name: "partial payload shorter than declared size",
			input: append(append(Magic, version...),
				wasm.SectionIDCustom, 0x07, // declares 3 payload bytes after "bla", only 1 present
				0x03, 'b', 'l', 'a', 0xaa),
			expectedErr: "failed to read custom section name[bla]: unexpected EOF",
		},
		{
			name: "huge declared section size",
			input: append(append(append(Magic, version...),
				wasm.SectionIDCustom),
				append(leb128.EncodeUint32(0xffffffff), 0x03, 'b', 'l', 'a')...),
			expectedErr: "failed to read custom section name[bla]: unexpected EOF",
		},
		{
			name: "truncated mid-name",
			input: append(append(Magic, version...),
				wasm.SectionIDCustom, 0x04,
				0x03, 'b', 'l'),
			expectedErr: "section custom: failed to read custom section name: unexpected EOF",
		},
		{
			name: "truncated mid-LEB128 section size",
			input: append(append(Magic, version...),
				wasm.SectionIDCustom, 0x80),
			expectedErr: "get size of section custom: EOF",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeModule(tc.input, api.CoreFeaturesV2, wasm.MemoryLimitPages, false, false, true)
			require.EqualError(t, err, tc.expectedErr)
		})
	}
}

// TestDecodeModule_VecSizeTooLarge ensures declared sizes larger than the
// remaining input are rejected before allocating, e.g. a 15-byte module
// declaring 2^32-1 imports must not allocate hundreds of GB.
func TestDecodeModule_VecSizeTooLarge(t *testing.T) {
	// Large enough to exceed the input, small enough to allocate safely.
	size := leb128.EncodeUint32(100000)

	// section builds a module containing a single section.
	section := func(id wasm.SectionID, body ...byte) []byte {
		ret := append(append(Magic, version...), id)
		ret = append(ret, leb128.EncodeUint32(uint32(len(body)))...)
		return append(ret, body...)
	}

	offset := []byte{wasm.OpcodeI32Const, 0, wasm.OpcodeEnd}

	tests := []struct {
		name  string
		input []byte
	}{
		{name: "import", input: section(wasm.SectionIDImport, size...)},
		{name: "function", input: section(wasm.SectionIDFunction, size...)},
		{name: "table", input: section(wasm.SectionIDTable, size...)},
		{name: "global", input: section(wasm.SectionIDGlobal, size...)},
		{name: "export", input: section(wasm.SectionIDExport, size...)},
		{name: "element", input: section(wasm.SectionIDElement, size...)},
		{name: "code", input: section(wasm.SectionIDCode, size...)},
		{name: "data", input: section(wasm.SectionIDData, size...)},
		{name: "tag", input: section(wasm.SectionIDTag, size...)},
		{
			name:  "element init",
			input: section(wasm.SectionIDElement, append(append([]byte{1, 0}, offset...), size...)...),
		},
		{
			name:  "element const expr",
			input: section(wasm.SectionIDElement, append(append([]byte{1, 4}, offset...), size...)...),
		},
		{
			name:  "code body",
			input: section(wasm.SectionIDCode, append([]byte{1}, size...)...),
		},
		{
			name:  "data init",
			input: section(wasm.SectionIDData, append([]byte{1, byte(dataSegmentPrefixPassive)}, size...)...),
		},
	}

	features := api.CoreFeaturesV2 | experimental.CoreFeaturesExceptionHandling
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeModule(tc.input, features, wasm.MemoryLimitPages, false, false, false)
			require.Error(t, err)
			require.Contains(t, err.Error(), "exceeds remaining")
		})
	}
}
