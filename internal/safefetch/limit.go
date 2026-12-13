package safefetch

import (
	"errors"
	"fmt"
	"io"
)

// ErrTooLarge marks a fetch whose body exceeds the cap. Match it with
// errors.Is; the concrete error is a *TooLargeError.
var ErrTooLarge = errors.New("response body exceeds the size cap")

// TooLargeError reports a body over Limit bytes.
type TooLargeError struct {
	Limit int64
}

func (e *TooLargeError) Error() string {
	return fmt.Sprintf("safefetch: response body exceeds %d bytes", e.Limit)
}

func (e *TooLargeError) Unwrap() error { return ErrTooLarge }

// ReadLimited reads r to the end, or fails with a *TooLargeError as soon
// as more than limit bytes have arrived: at most limit+1 bytes are read.
func ReadLimited(r io.Reader, limit int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, &TooLargeError{Limit: limit}
	}
	return body, nil
}
