package wasm

import (
	"fmt"
	"io"

	"github.com/tetratelabs/wazero/internal/leb128"
)

// DecodeVecOpcode decodes the vector opcode that follows OpcodeVecPrefix at
// body[pc:]. The WebAssembly binary format encodes vector opcodes as a u32
// LEB128 value, which can take up to five bytes, so the encoded form is not
// necessarily a single byte.
//
// It returns the opcode and the number of bytes read. Opcodes that do not fit
// in OpcodeVec (above 0xff) are rejected rather than truncated.
func DecodeVecOpcode(body []byte, pc uint64) (OpcodeVec, uint64, error) {
	if pc >= uint64(len(body)) {
		return 0, 0, fmt.Errorf("read vector opcode: %w", io.EOF)
	}
	v, num, err := leb128.LoadUint32(body[pc:])
	if err != nil {
		return 0, 0, fmt.Errorf("read vector opcode: %w", err)
	}
	if v > 0xff {
		return 0, 0, fmt.Errorf("invalid vector opcode: %#x", v)
	}
	return OpcodeVec(v), num, nil
}
