package wasmdebug

// Sections holds the raw DWARF custom sections of a Wasm binary. The slices
// alias the decoded module's custom section data.
type Sections struct {
	// Info is the .debug_info section.
	Info []byte
	// Line is the .debug_line section.
	Line []byte
	// Str is the .debug_str section.
	Str []byte
	// Abbrev is the .debug_abbrev section.
	Abbrev []byte
	// Ranges is the .debug_ranges section.
	Ranges []byte
}
