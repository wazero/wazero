package wazevo

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"unsafe"

	"github.com/tetratelabs/wazero/experimental"
	"github.com/tetratelabs/wazero/internal/engine/wazevo/backend"
	"github.com/tetratelabs/wazero/internal/engine/wazevo/ssa"
	"github.com/tetratelabs/wazero/internal/engine/wazevo/wazevoapi"
	"github.com/tetratelabs/wazero/internal/filecache"
	"github.com/tetratelabs/wazero/internal/platform"
	"github.com/tetratelabs/wazero/internal/u32"
	"github.com/tetratelabs/wazero/internal/u64"
	"github.com/tetratelabs/wazero/internal/wasm"
)

var crc = crc32.MakeTable(crc32.Castagnoli)

// compiledModuleKey identifies a compiled module in the in-memory cache.
//
// The debug info setting is part of the key because it changes the compiled
// output (the source map) and the module the entry keeps (DWARFLines). Without
// it, runtimes sharing an engine through a wazero.CompilationCache would reuse
// a module compiled under the other setting and lose or misplace the source
// lines in traces.
type compiledModuleKey struct {
	id        wasm.ModuleID
	debugInfo bool
}

// hasDebugInfo reports whether m is compiled with source information. The
// decoder only reads DWARF when the runtime enables debug info, so
// DWARFLines is non-nil exactly when both the setting and the module call for
// it. A module without DWARF compiles identically either way.
func hasDebugInfo(m *wasm.Module) bool {
	return m.DWARFLines != nil
}

// needSourceMap reports whether compiling m records the source map from
// machine code to Wasm binary offsets. Only two readers use it: trap traces,
// which look the offsets up in DWARF line data, and listeners, which read them
// through experimental.InternalFunction.SourceOffsetForPC. A module without
// DWARF data compiled without listeners would keep a map nothing reads (about
// a megabyte for a large binary), so it skips the map. The result is fixed by
// the compiled module key: the module ID hashes whether listeners are
// attached, and the key's debug info bit decides whether DWARFLines exists.
func needSourceMap(m *wasm.Module, withListener bool) bool {
	return hasDebugInfo(m) && (withListener || m.DWARFLines.HasData())
}

func cacheKeyOf(m *wasm.Module) compiledModuleKey {
	return compiledModuleKey{id: m.ID, debugInfo: hasDebugInfo(m)}
}

// fileCacheKey returns a key for the file cache.
// In order to avoid collisions with the existing compiler, we do not use m.ID directly,
// but instead we rehash it with magic.
//
// Entries compiled with debug info carry a source map, so they get a key apart
// from entries compiled without it. The debug off key is unchanged, which keeps
// existing entries usable.
func fileCacheKey(m *wasm.Module) (ret filecache.Key) {
	s := sha256.New()
	s.Write(m.ID[:])
	s.Write(magic)
	// Write the CPU features so that we can cache the compiled module for the same CPU.
	// This prevents the incompatible CPU features from being used.
	cpu := platform.CpuFeatures.Raw()
	// Reuse the `ret` buffer to write the first 8 bytes of the CPU features so that we can avoid the allocation.
	binary.LittleEndian.PutUint64(ret[:8], cpu)
	s.Write(ret[:8])
	if hasDebugInfo(m) {
		s.Write(debugInfoKeyTag)
	}
	// Finally, write the hash to the ret buffer.
	s.Sum(ret[:0])
	return
}

// addCompiledModule adds a newly compiled module to the in-memory cache and,
// when configured, to the file cache.
//
// The file cache only saves later compilations, so failing to write it, for
// example on a full disk or a read-only directory, leaves the compilation
// successful.
func (e *engine) addCompiledModule(module *wasm.Module, cm *compiledModule) (c *compiledModule, err error) {
	c = e.addCompiledModuleToMemory(module, cm)
	if !module.IsHostModule && e.fileCache != nil {
		_ = e.addCompiledModuleToCache(module, c)
	}
	return
}

func (e *engine) getCompiledModule(module *wasm.Module, listeners []experimental.FunctionListener, ensureTermination bool) (cm *compiledModule, ok bool, err error) {
	cm, ok = e.getCompiledModuleFromMemory(module, true)
	if ok {
		return
	}
	cm, ok, err = e.getCompiledModuleFromCache(module)
	if ok {
		cm.parent = e
		cm.module = module
		cm.sharedFunctions = e.sharedFunctions
		cm.ensureTermination = ensureTermination
		cm.offsets = wazevoapi.NewModuleContextOffsetData(module, len(listeners) > 0)
		if len(listeners) > 0 {
			cm.listeners = listeners
			cm.listenerBeforeTrampolines = make([]*byte, len(module.TypeSection))
			cm.listenerAfterTrampolines = make([]*byte, len(module.TypeSection))
			for i := range module.TypeSection {
				typ := &module.TypeSection[i]
				before, after := e.getListenerTrampolineForType(typ)
				cm.listenerBeforeTrampolines[i] = before
				cm.listenerAfterTrampolines[i] = after
			}
		}
		e.addCompiledModuleToMemory(module, cm)
		ssaBuilder := ssa.NewBuilder()
		machine := newMachine()
		be := backend.NewCompiler(context.Background(), machine, ssaBuilder)
		cm.executables.compileEntryPreambles(module, machine, be)

		// Set the finalizer.
		e.setFinalizer(cm.executables, executablesFinalizer)
	}
	return
}

func (e *engine) addCompiledModuleToMemory(m *wasm.Module, cm *compiledModule) *compiledModule {
	e.mux.Lock()
	defer e.mux.Unlock()
	if c, ok := e.compiledModules[cacheKeyOf(m)]; ok {
		c.refCount++
		return c.compiledModule
	}
	e.compiledModules[cacheKeyOf(m)] = &compiledModuleWithCount{compiledModule: cm, refCount: 1}
	if len(cm.executable) > 0 {
		e.addCompiledModuleToSortedList(cm)
	}
	return cm
}

func (e *engine) getCompiledModuleFromMemory(module *wasm.Module, increaseRefCount bool) (cm *compiledModule, ok bool) {
	e.mux.Lock()
	defer e.mux.Unlock()

	cmWithCount, ok := e.compiledModules[cacheKeyOf(module)]
	if ok {
		cm = cmWithCount.compiledModule
		if increaseRefCount {
			cmWithCount.refCount++
		}
	}
	return
}

func (e *engine) addCompiledModuleToCache(module *wasm.Module, cm *compiledModule) (err error) {
	if e.fileCache == nil || module.IsHostModule {
		return
	}
	err = e.fileCache.Add(fileCacheKey(module), serializeCompiledModule(e.wazeroVersion, cm))
	return
}

// getCompiledModuleFromCache loads the module's native code from the file
// cache.
//
// Every failure reports a miss with a nil error so that the caller compiles
// the module: an unreadable entry, a truncated or corrupt one, one from
// another wazero version, or one whose functions do not match the module. A
// rejected entry is deleted so that the compilation can replace it. Entries
// are trusted as much as the directory holding them, because loaded code is
// executed; corruption detection here covers storage faults, not tampering.
func (e *engine) getCompiledModuleFromCache(module *wasm.Module) (cm *compiledModule, hit bool, err error) {
	if e.fileCache == nil || module.IsHostModule {
		return
	}

	// Check if the entries exist in the external cache.
	key := fileCacheKey(module)
	cached, hit, err := e.fileCache.Get(key)
	if !hit || err != nil {
		return nil, false, nil
	}

	// Otherwise, we hit the cache on external cache.
	// We retrieve *code structures from `cached`.
	// Note: cached.Close is ensured to be called in deserializeCodes.
	cm, staleCache, err := deserializeCompiledModule(e.wazeroVersion, cached)
	if err == nil && !staleCache {
		err = checkCompiledModule(module, cm)
		if err == nil {
			return cm, true, nil
		}
		cm.releaseExecutable()
	}
	_ = e.fileCache.Delete(key)
	return nil, false, nil
}

// checkCompiledModule reports whether cm's function table fits module, so that
// every function offset points inside the loaded executable.
func checkCompiledModule(module *wasm.Module, cm *compiledModule) error {
	if len(cm.functionOffsets) != len(module.CodeSection) {
		return fmt.Errorf("compilationcache: %d functions cached for %d in the module",
			len(cm.functionOffsets), len(module.CodeSection))
	}
	for i, offset := range cm.functionOffsets {
		if offset < 0 || offset >= len(cm.executable) {
			return fmt.Errorf("compilationcache: func[%d] offset %d outside the executable (len=%d)",
				i, offset, len(cm.executable))
		}
	}
	return nil
}

// releaseExecutable unmaps the native code of a compiled module that was
// loaded but never used.
func (cm *compiledModule) releaseExecutable() {
	if len(cm.executable) > 0 {
		_ = platform.MunmapCodeSegment(cm.executable)
		cm.executable = nil
	}
}

// maxCachedExecutableLen bounds the executable length read from a cache entry,
// so that a corrupt length fails the read instead of mapping a huge segment.
const maxCachedExecutableLen = 1 << 32

var magic = []byte{'W', 'A', 'Z', 'E', 'V', 'O'}

// debugInfoKeyTag is hashed into the file cache key of a module compiled with
// debug info.
var debugInfoKeyTag = []byte("debuginfo")

func serializeCompiledModule(wazeroVersion string, cm *compiledModule) io.Reader {
	buf := bytes.NewBuffer(nil)
	// First 6 byte: WAZEVO header.
	buf.Write(magic)
	// Next 1 byte: length of version:
	buf.WriteByte(byte(len(wazeroVersion)))
	// Version of wazero.
	buf.WriteString(wazeroVersion)
	// Number of *code (== locally defined functions in the module): 4 bytes.
	buf.Write(u32.LeBytes(uint32(len(cm.functionOffsets))))
	for _, offset := range cm.functionOffsets {
		// The offset of this function in the executable (8 bytes).
		buf.Write(u64.LeBytes(uint64(offset)))
	}
	// The length of code segment (8 bytes).
	buf.Write(u64.LeBytes(uint64(len(cm.executable))))
	// Append the native code.
	buf.Write(cm.executable)
	// Append checksum.
	checksum := crc32.Checksum(cm.executable, crc)
	buf.Write(u32.LeBytes(checksum))
	if sm := cm.sourceMap; len(sm.executableOffsets) > 0 {
		buf.WriteByte(1) // indicates that source map is present.
		l := len(sm.wasmBinaryOffsets)
		buf.Write(u64.LeBytes(uint64(l)))
		executableAddr := uintptr(unsafe.Pointer(&cm.executable[0]))
		for i := 0; i < l; i++ {
			buf.Write(u64.LeBytes(sm.wasmBinaryOffsets[i]))
			// executableOffsets is absolute address, so we need to subtract executableAddr.
			buf.Write(u64.LeBytes(uint64(sm.executableOffsets[i] - executableAddr)))
		}
	} else {
		buf.WriteByte(0) // indicates that source map is not present.
	}
	// Try-table info: number of try_tables (4 bytes), then for each:
	// numLocals (4 bytes), reuseLocals (1 byte), clause count (4 bytes),
	// then for each clause: kind (1 byte) + tagIndex (4 bytes).
	buf.Write(u32.LeBytes(uint32(len(cm.tryTableInfo))))
	for _, info := range cm.tryTableInfo {
		buf.Write(u32.LeBytes(uint32(info.NumLocals)))
		b := byte(0)
		if info.ReuseLocals {
			b = 1
		}
		buf.WriteByte(b)
		buf.Write(u32.LeBytes(uint32(len(info.CatchClauses))))
		for _, c := range info.CatchClauses {
			buf.WriteByte(c.Kind)
			buf.Write(u32.LeBytes(c.TagIndex))
		}
	}
	return bytes.NewReader(buf.Bytes())
}

func deserializeCompiledModule(wazeroVersion string, rc io.ReadCloser) (cm *compiledModule, staleCache bool, err error) {
	defer rc.Close()
	// The entry is decoded in many small fields, so buffer it rather than
	// issuing one read per field against the underlying cache file.
	reader := bufio.NewReader(rc)
	cacheHeaderSize := len(magic) + 1 /* version size */ + len(wazeroVersion) + 4 /* number of functions */

	// Read the header before the native code.
	header := make([]byte, cacheHeaderSize)
	n, err := io.ReadFull(reader, header)
	if err != nil && err != io.ErrUnexpectedEOF {
		return nil, false, fmt.Errorf("compilationcache: error reading header: %v", err)
	}

	if n != cacheHeaderSize {
		return nil, false, fmt.Errorf("compilationcache: invalid header length: %d", n)
	}

	if !bytes.Equal(header[:len(magic)], magic) {
		return nil, false, fmt.Errorf(
			"compilationcache: invalid magic number: got %s but want %s", magic, header[:len(magic)])
	}

	// Check the version compatibility.
	versionSize := int(header[len(magic)])

	cachedVersionBegin, cachedVersionEnd := len(magic)+1, len(magic)+1+versionSize
	if cachedVersionEnd >= len(header) {
		staleCache = true
		return
	} else if cachedVersion := string(header[cachedVersionBegin:cachedVersionEnd]); cachedVersion != wazeroVersion {
		staleCache = true
		return
	}

	// Grow the offsets as they are read rather than trusting the count, so
	// that a corrupt count fails at the end of the entry instead of
	// allocating for it.
	functionsNum := binary.LittleEndian.Uint32(header[len(header)-4:])
	cm = &compiledModule{functionOffsets: make([]int, 0, min(functionsNum, 1<<16)), executables: &executables{}}

	var eightBytes [8]byte
	for i := uint32(0); i < functionsNum; i++ {
		// Read the offset of each function in the executable.
		var offset uint64
		if offset, err = readUint64(reader, &eightBytes); err != nil {
			err = fmt.Errorf("compilationcache: error reading func[%d] executable offset: %v", i, err)
			return nil, false, err
		}
		if offset >= maxCachedExecutableLen {
			return nil, false, fmt.Errorf("compilationcache: func[%d] executable offset too large: %d", i, offset)
		}
		cm.functionOffsets = append(cm.functionOffsets, int(offset))
	}

	executableLen, err := readUint64(reader, &eightBytes)
	if err != nil {
		err = fmt.Errorf("compilationcache: error reading executable size: %v", err)
		return nil, false, err
	}
	if executableLen > maxCachedExecutableLen {
		return nil, false, fmt.Errorf("compilationcache: executable size too large: %d", executableLen)
	}

	// Unmap the executable when any later field fails to decode. Returns
	// clear cm, so release through a separate reference.
	loaded := cm
	defer func() {
		if err != nil || staleCache {
			loaded.releaseExecutable()
			cm = nil
		}
	}()

	if executableLen > 0 {
		executable, err := platform.MmapCodeSegment(int(executableLen))
		if err != nil {
			err = fmt.Errorf("compilationcache: error mmapping executable (len=%d): %v", executableLen, err)
			return nil, false, err
		}
		cm.executable = executable

		_, err = io.ReadFull(reader, executable)
		if err != nil {
			err = fmt.Errorf("compilationcache: error reading executable (len=%d): %v", executableLen, err)
			return nil, false, err
		}

		expected := crc32.Checksum(executable, crc)
		if _, err = io.ReadFull(reader, eightBytes[:4]); err != nil {
			return nil, false, fmt.Errorf("compilationcache: could not read checksum: %v", err)
		} else if checksum := binary.LittleEndian.Uint32(eightBytes[:4]); expected != checksum {
			return nil, false, fmt.Errorf("compilationcache: checksum mismatch (expected %d, got %d)", expected, checksum)
		}

		if err = platform.MprotectCodeSegment(executable); err != nil {
			return nil, false, err
		}
	}

	if _, err := io.ReadFull(reader, eightBytes[:1]); err != nil {
		return nil, false, fmt.Errorf("compilationcache: error reading source map presence: %v", err)
	}

	if eightBytes[0] == 1 {
		sm := &cm.sourceMap
		sourceMapLen, err := readUint64(reader, &eightBytes)
		if err != nil {
			err = fmt.Errorf("compilationcache: error reading source map length: %v", err)
			return nil, false, err
		}
		executableOffset := uintptr(unsafe.Pointer(&cm.executable[0]))
		for i := uint64(0); i < sourceMapLen; i++ {
			wasmBinaryOffset, err := readUint64(reader, &eightBytes)
			if err != nil {
				err = fmt.Errorf("compilationcache: error reading source map[%d] wasm binary offset: %v", i, err)
				return nil, false, err
			}
			executableRelativeOffset, err := readUint64(reader, &eightBytes)
			if err != nil {
				err = fmt.Errorf("compilationcache: error reading source map[%d] executable offset: %v", i, err)
				return nil, false, err
			}
			sm.wasmBinaryOffsets = append(sm.wasmBinaryOffsets, wasmBinaryOffset)
			// executableOffsets is absolute address, so we need to add executableOffset.
			sm.executableOffsets = append(sm.executableOffsets, uintptr(executableRelativeOffset)+executableOffset)
		}
	}
	// Try-table info.
	if _, err = io.ReadFull(reader, eightBytes[:4]); err != nil {
		// Treat old cache entries without try-table data as stale (trigger recompile).
		return nil, true, nil
	}
	// As with the function offsets, grow the try-table and clause slices as
	// they are read so that a corrupt count cannot force a large allocation.
	tableLen := binary.LittleEndian.Uint32(eightBytes[:4])
	if tableLen > 0 {
		cm.tryTableInfo = make([]wazevoapi.TryTableInfo, 0, min(tableLen, 1<<10))
		for i := uint32(0); i < tableLen; i++ {
			if _, err = io.ReadFull(reader, eightBytes[:5]); err != nil {
				return nil, false, fmt.Errorf("compilationcache: error reading try_table[%d] header: %v", i, err)
			}
			numLocals := int(binary.LittleEndian.Uint32(eightBytes[:4]))
			reuseLocals := eightBytes[4] != 0
			if _, err = io.ReadFull(reader, eightBytes[:4]); err != nil {
				return nil, false, fmt.Errorf("compilationcache: error reading catch clause count for try_table[%d]: %v", i, err)
			}
			clauseCount := binary.LittleEndian.Uint32(eightBytes[:4])
			clauses := make([]wazevoapi.CatchClauseInstance, 0, min(clauseCount, 1<<10))
			for j := uint32(0); j < clauseCount; j++ {
				if _, err = io.ReadFull(reader, eightBytes[:5]); err != nil {
					return nil, false, fmt.Errorf("compilationcache: error reading catch clause[%d][%d]: %v", i, j, err)
				}
				clauses = append(clauses, wazevoapi.CatchClauseInstance{
					Kind:     eightBytes[0],
					TagIndex: binary.LittleEndian.Uint32(eightBytes[1:5]),
				})
			}
			cm.tryTableInfo = append(cm.tryTableInfo, wazevoapi.TryTableInfo{
				CatchClauses: clauses,
				NumLocals:    numLocals,
				ReuseLocals:  reuseLocals,
			})
		}
	}
	return
}

// readUint64 strictly reads an uint64 in little-endian byte order, using the
// given array as a buffer. This returns io.EOF if less than 8 bytes were read.
func readUint64(reader io.Reader, b *[8]byte) (uint64, error) {
	s := b[0:8]
	if _, err := io.ReadFull(reader, s); err == io.ErrUnexpectedEOF {
		return 0, io.EOF
	} else if err != nil {
		return 0, err
	}

	// Read the u64 from the underlying buffer.
	ret := binary.LittleEndian.Uint64(s)
	return ret, nil
}
