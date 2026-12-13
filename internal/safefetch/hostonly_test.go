package safefetch

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
)

func TestLogURL(t *testing.T) {
	raw := "https://Docs.Example:8443/private/path?token=s3cret#frag"
	if got := LogURL(context.Background(), raw); got != raw {
		t.Errorf("LogURL without the flag = %q, want it unchanged", got)
	}
	ctx := WithHostOnlyLogs(context.Background())
	if got := LogURL(ctx, raw); got != "docs.example:8443" {
		t.Errorf("LogURL = %q, want docs.example:8443", got)
	}
	if got := LogURL(ctx, "not a url"); got != "[url]" {
		t.Errorf("LogURL(no host) = %q, want [url]", got)
	}
}

func TestRedactURLError(t *testing.T) {
	mk := func() error {
		return &url.Error{Op: "Get", URL: "https://docs.example/private?token=s3cret", Err: errors.New("boom")}
	}
	if err := RedactURLError(context.Background(), mk()); !strings.Contains(err.Error(), "private") {
		t.Errorf("without the flag: %v, want it unchanged", err)
	}
	err := fmt.Errorf("fetch: %w", RedactURLError(WithHostOnlyLogs(context.Background()), mk()))
	if msg := err.Error(); strings.Contains(msg, "private") || strings.Contains(msg, "s3cret") || !strings.Contains(msg, "docs.example") {
		t.Errorf("redacted = %q, want the host only", msg)
	}
	if RedactURLError(WithHostOnlyLogs(context.Background()), nil) != nil {
		t.Error("nil error: want nil")
	}
}
