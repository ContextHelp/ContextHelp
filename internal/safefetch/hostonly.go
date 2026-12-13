package safefetch

import (
	"context"
	"errors"
	"net/url"
	"strings"
)

type hostOnlyKey struct{}

// WithHostOnlyLogs marks ctx so that fetches made under it log, and put
// in their errors, the host they reach only: no path, query or fragment.
// A capture preview runs under it, before the user has chosen to keep
// the page.
func WithHostOnlyLogs(ctx context.Context) context.Context {
	return context.WithValue(ctx, hostOnlyKey{}, true)
}

// HostOnlyLogs reports whether ctx carries WithHostOnlyLogs.
func HostOnlyLogs(ctx context.Context) bool {
	on, _ := ctx.Value(hostOnlyKey{}).(bool)
	return on
}

// LogURL is rawURL as a fetcher may log it, or put it in an error, under
// ctx: the host (with its port) under WithHostOnlyLogs, else rawURL.
func LogURL(ctx context.Context, rawURL string) string {
	if !HostOnlyLogs(ctx) {
		return rawURL
	}
	return hostOf(rawURL)
}

func hostOf(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return "[url]"
	}
	return strings.ToLower(u.Host)
}

// RedactURLError cuts the URL of a *url.Error in err's chain (what an
// http.Client returns) down to its host under WithHostOnlyLogs, so the
// error names no path, query or fragment. Call it on the client's error
// before wrapping it: a wrapper's message is fixed when it is made.
// It returns err.
func RedactURLError(ctx context.Context, err error) error {
	if err == nil || !HostOnlyLogs(ctx) {
		return err
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		ue.URL = hostOf(ue.URL)
	}
	return err
}
