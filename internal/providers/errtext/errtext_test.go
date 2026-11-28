package errtext_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/ideacrafterslabs/ctxt/internal/providers/errtext"
)

func TestExcerpt_CutsAtBytesWithoutBrokenRune(t *testing.T) {
	// A two-byte rune straddles byte 200: the cut must not leave half of it.
	got := errtext.Excerpt(strings.NewReader(strings.Repeat("a", 199) + "é" + "tail"))
	if got != strings.Repeat("a", 199) {
		t.Fatalf("got %d bytes %q", len(got), got)
	}
	if !utf8.ValidString(got) {
		t.Fatal("invalid UTF-8")
	}
}

func TestText_OneLineWithoutControlCharacters(t *testing.T) {
	got := errtext.Text("bad\x00 \x1b[31mred\x1b[0m\n  line\ttwo\r\n" + strings.Repeat("z", 500))
	if strings.ContainsAny(got, "\x00\x1b\n\r\t") {
		t.Fatalf("control characters kept: %q", got)
	}
	if !strings.HasPrefix(got, "bad [31mred [0m line two zzz") || len(got) > 200 {
		t.Fatalf("got %d bytes %q", len(got), got)
	}
}
