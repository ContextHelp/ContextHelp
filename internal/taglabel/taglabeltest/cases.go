// Package taglabeltest holds the hint inputs every entry point that takes
// tags from a user is tested against: the CLI flags (--hint, edit
// --tags), the REST hints array and PATCH tags over HTTP JSON, the
// service raw, inbox and pipeline paths, and the re-submission union.
package taglabeltest

import "strings"

// Case is one user input and the tags it must resolve to, in order and
// spelled as typed.
type Case struct {
	Name string
	In   string
	Want []string
}

// Cases is the shared table. Each In is one value as a user types it: one
// --hint value, one element of the REST hints array, one --tags value.
var Cases = []Case{
	{"commas", "inspiration,design", []string{"inspiration", "design"}},
	{"hashes and space", "#inspiration #design", []string{"inspiration", "design"}},
	{"space", "inspiration design", []string{"inspiration", "design"}},
	{"hashes and comma", "#inspiration,#design", []string{"inspiration", "design"}},
	{"space then hash", "inspiration #design", []string{"inspiration", "design"}},
	{"hash then comma", "#inspiration,design", []string{"inspiration", "design"}},
	{"case kept", "Inspiration,DESIGN", []string{"Inspiration", "DESIGN"}},
	{"case-insensitive duplicate, first wins", "#Design #design", []string{"Design"}},
	{"non-ASCII case fold", "Écriture écriture", []string{"Écriture"}},
	{"repeated and edge separators", " ,, inspiration ,,\t design\n,, ", []string{"inspiration", "design"}},
	{"lone hash", "#", nil},
	{"lone hash among tags", "inspiration # design", []string{"inspiration", "design"}},
	{"every leading hash dropped", "##design", []string{"design"}},
	{"lone plus", "inspiration + design", []string{"inspiration", "design"}},
	{"lone ampersand", "inspiration & design", []string{"inspiration", "design"}},
	{"duplicates in one input", "design,inspiration design #design", []string{"design", "inspiration"}},
	{"inner symbols kept", "c++ r&d", []string{"c++", "r&d"}},
	{"star import hints", "starred star-list:dev-tools", []string{"starred", "star-list:dev-tools"}},
	{"only separators", " , ,, ", nil},
}

// Invalid is one request the rule refuses whole, and words its error
// must hold (the problem and the position).
type Invalid struct {
	Name string
	In   string
	Want []string
}

// InvalidCases are refused by every entry point; none is dropped or
// repaired.
var InvalidCases = []Invalid{
	{"NUL", "ok bad\x00tag", []string{"tag 2", "control character U+0000", "byte 3"}},
	{"escape", "a\x1b[31m", []string{"tag 1", "control character U+001B", "byte 1"}},
	{"bell", "ding\x07", []string{"control character U+0007"}},
	{"C1 control", "x\u009by", []string{"control character U+009B"}},
	{"right-to-left override", "design\u202Etxt", []string{"bidirectional control U+202E", "byte 6"}},
	{"zero-width space duplicate", "design design\u200B", []string{"tag 2", "zero-width or invisible format character U+200B"}},
	{"invisible filler", "\u3164", []string{"zero-width or invisible format character U+3164"}},
	{"invalid UTF-8", "caf\xe9", []string{"invalid UTF-8", "byte 3"}},
	{"too long", strings.Repeat("a", 257), []string{"257 bytes; at most 256"}},
	{"too many", strings.Repeat("t ", 101), []string{"101 tags in one request; at most 100"}},
}
