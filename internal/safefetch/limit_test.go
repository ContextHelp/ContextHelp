package safefetch

import (
	"errors"
	"strings"
	"testing"
)

func TestMaxResponseBytes_DefaultAndOverride(t *testing.T) {
	if got := Default().MaxResponseBytes(); got != DefaultMaxResponseBytes {
		t.Errorf("default cap = %d, want %d", got, DefaultMaxResponseBytes)
	}
	if DefaultMaxResponseBytes != 10<<20 {
		t.Errorf("DefaultMaxResponseBytes = %d, want 10 MiB", DefaultMaxResponseBytes)
	}
	if got := New(Options{MaxResponseBytes: 42}).MaxResponseBytes(); got != 42 {
		t.Errorf("cap = %d, want 42", got)
	}
}

func TestReadLimited(t *testing.T) {
	body, err := ReadLimited(strings.NewReader("12345"), 5)
	if err != nil || string(body) != "12345" {
		t.Fatalf("at cap: %q %v, want the body", body, err)
	}
	_, err = ReadLimited(strings.NewReader("123456"), 5)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("over cap: %v, want ErrTooLarge", err)
	}
	var tl *TooLargeError
	if !errors.As(err, &tl) || tl.Limit != 5 {
		t.Errorf("error = %#v, want *TooLargeError{Limit: 5}", err)
	}
	if IsBlocked(err) {
		t.Error("a too-large body is not a blocked destination")
	}
}

// The reader stops one byte past the cap: an endless body is not drained.
func TestReadLimited_StopsReading(t *testing.T) {
	r := &countingReader{}
	if _, err := ReadLimited(r, 1024); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	if r.n > 1024+512 {
		t.Errorf("read %d bytes of an endless body, want about the cap", r.n)
	}
}

type countingReader struct{ n int }

func (c *countingReader) Read(p []byte) (int, error) {
	if len(p) > 256 {
		p = p[:256]
	}
	for i := range p {
		p[i] = 'x'
	}
	c.n += len(p)
	return len(p), nil
}
