package providers

import "strings"

// pathlessError is an error whose message does not name a temp folder. An
// error ends in job records, which callers read.
type pathlessError struct {
	err error
	dir string
}

func (e pathlessError) Error() string { return strings.ReplaceAll(e.err.Error(), e.dir, "<temp>") }

func (e pathlessError) Unwrap() error { return e.err }

// pathless is err with dir left out of its message.
func pathless(err error, dir string) error { return pathlessError{err, dir} }
