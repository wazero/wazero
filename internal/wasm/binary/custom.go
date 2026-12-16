package binary

import (
	"bytes"
	"io"

	"github.com/tetratelabs/wazero/internal/wasm"
)

// decodeCustomSection deserializes the data **not** associated with the "name" key in SectionIDCustom.
//
// See https://www.w3.org/TR/2019/REC-wasm-core-1-20191205/#custom-section%E2%91%A0
func decodeCustomSection(r *bytes.Reader, name string, limit uint64) (result *wasm.CustomSection, err error) {
	if limit == 0 {
		// An empty payload is valid, including at EOF where a zero-length
		// Read would report io.EOF.
		return &wasm.CustomSection{Name: name, Data: []byte{}}, nil
	}
	if limit > uint64(r.Len()) {
		return nil, io.ErrUnexpectedEOF
	}

	buf := make([]byte, limit)
	if _, err = io.ReadFull(r, buf); err != nil {
		return nil, err
	}

	result = &wasm.CustomSection{
		Name: name,
		Data: buf,
	}

	return
}
