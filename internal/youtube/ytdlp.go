package youtube

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/providers"
)

const (
	// YTDLPBinary is the executable name invoked for metadata-only listing.
	YTDLPBinary = "yt-dlp"
	// MinYTDLPVersion is the minimum supported yt-dlp release (YYYY.MM.DD).
	MinYTDLPVersion = "2026.11.01"

	jsonNull = "null"
)

var (
	// ErrYTDLPNotInstalled indicates yt-dlp is not available on PATH.
	ErrYTDLPNotInstalled = errors.New("yt-dlp not installed")
	// ErrYTDLPOutdated indicates the installed yt-dlp release is older than MinYTDLPVersion.
	ErrYTDLPOutdated = errors.New("yt-dlp version too old")
	// ErrNotFound indicates the target YouTube channel or playlist does not exist or is unavailable.
	ErrNotFound = errors.New("youtube channel or playlist not found")
	// ErrNetwork indicates a transient network, DNS, TLS, or proxy error reaching YouTube.
	ErrNetwork = errors.New("youtube network error")
	// ErrAuthRequired indicates the YouTube resource is private or requires authentication.
	ErrAuthRequired = errors.New("youtube authentication required")
	// ErrRateLimited indicates YouTube rejected the metadata request due to rate limiting.
	ErrRateLimited = errors.New("youtube rate limited")
	// ErrYTDLPFailed indicates yt-dlp exited with an unclassified non-zero status.
	ErrYTDLPFailed = errors.New("yt-dlp metadata command failed")
)

// ParseYTDLPVersion parses a yt-dlp calendar release string (YYYY.MM.DD or
// YYYY.MM.DD.N) into year, month, and day integers.
func ParseYTDLPVersion(raw string) (year, month, day int, ok bool) {
	line := strings.TrimSpace(raw)
	if idx := strings.IndexAny(line, "\r\n"); idx >= 0 {
		line = strings.TrimSpace(line[:idx])
	}
	parts := strings.Split(line, ".")
	if len(parts) < 3 {
		return 0, 0, 0, false
	}
	y, err := strconv.Atoi(parts[0])
	if err != nil || y < 2000 {
		return 0, 0, 0, false
	}
	m, err := strconv.Atoi(parts[1])
	if err != nil || m < 1 || m > 12 {
		return 0, 0, 0, false
	}
	d, err := strconv.Atoi(parts[2])
	if err != nil || d < 1 || d > 31 {
		return 0, 0, 0, false
	}
	return y, m, d, true
}

// VersionAtLeast reports whether found is a valid yt-dlp release greater than
// or equal to minimum.
func VersionAtLeast(found, minimum string) bool {
	fy, fm, fd, ok := ParseYTDLPVersion(found)
	if !ok {
		return false
	}
	my, mm, md, ok := ParseYTDLPVersion(minimum)
	if !ok {
		return false
	}
	if fy != my {
		return fy > my
	}
	if fm != mm {
		return fm > mm
	}
	return fd >= md
}

// CheckYTDLPVersion runs "yt-dlp --version" via providers.RunCommand and
// verifies the installed release is at least MinYTDLPVersion.
func CheckYTDLPVersion(ctx context.Context) (string, error) {
	res, err := providers.RunCommand(ctx, YTDLPBinary, "--version")
	if err != nil {
		var code int
		var stderr string
		if res != nil {
			code = res.ExitCode
			stderr = res.Stderr
		}
		if isMissingBinary(err, code) {
			return "", fmt.Errorf(
				"%w: requires yt-dlp >= %s (install: brew install yt-dlp or pip install -U yt-dlp)",
				ErrYTDLPNotInstalled, MinYTDLPVersion,
			)
		}
		return "", ClassifyYTDLPError(code, stderr, err)
	}
	ver := firstLine(res.Stdout)
	if !VersionAtLeast(ver, MinYTDLPVersion) {
		return ver, fmt.Errorf(
			"%w: found %q, requires yt-dlp >= %s (upgrade: yt-dlp -U or brew upgrade yt-dlp)",
			ErrYTDLPOutdated, ver, MinYTDLPVersion,
		)
	}
	return ver, nil
}

// runYTDLPMetadata verifies the yt-dlp version and executes a metadata-only
// command without downloading any media. Raw stderr is classified into a typed
// error and never logged or surfaced verbatim.
func runYTDLPMetadata(ctx context.Context, args ...string) (string, error) {
	if _, err := CheckYTDLPVersion(ctx); err != nil {
		return "", err
	}
	res, err := providers.RunCommand(ctx, YTDLPBinary, args...)
	if err != nil {
		var code int
		var stderr string
		if res != nil {
			code = res.ExitCode
			stderr = res.Stderr
		}
		return "", ClassifyYTDLPError(code, stderr, err)
	}
	return res.Stdout, nil
}

func isMissingBinary(err error, exitCode int) bool {
	if errors.Is(err, exec.ErrNotFound) {
		return true
	}
	if exitCode <= 0 && err != nil {
		lower := strings.ToLower(err.Error())
		return strings.Contains(lower, "executable file not found") ||
			strings.Contains(lower, "no such file or directory")
	}
	return false
}

// ClassifyYTDLPError maps yt-dlp exit failures into typed sentinel errors.
// It deliberately does not wrap runErr or include raw stderr in the returned
// error text so unfiltered tool output never leaks into logs or API responses.
func ClassifyYTDLPError(exitCode int, stderr string, runErr error) error {
	if errors.Is(runErr, context.Canceled) || errors.Is(runErr, context.DeadlineExceeded) {
		return runErr
	}
	if isMissingBinary(runErr, exitCode) {
		return fmt.Errorf(
			"%w: requires yt-dlp >= %s (install: brew install yt-dlp or pip install -U yt-dlp)",
			ErrYTDLPNotInstalled, MinYTDLPVersion,
		)
	}
	lower := strings.ToLower(stderr)
	switch {
	case containsAny(lower, "http error 429", "429", "too many requests", "rate limit", "rate-limit"):
		return fmt.Errorf("%w: retry later", ErrRateLimited)
	case containsAny(lower, "private", "sign in", "login required", "authentication", "members-only", "http error 401", "http error 403", "cookies"):
		return fmt.Errorf("%w: resource is private or requires authentication", ErrAuthRequired)
	case containsAny(lower, "http error 404", "404", "does not exist", "not found", "unavailable", "removed", "invalid url"):
		return fmt.Errorf("%w: verify the YouTube URL", ErrNotFound)
	case containsAny(lower, "unable to connect", "proxy", "connection refused", "connection reset", "timed out", "timeout", "temporary failure in name resolution", "nodename nor servname", "getaddrinfo", "network is unreachable", "urlopen error", "transport error", "ssl", "eof"):
		return fmt.Errorf("%w: check network connectivity and retry", ErrNetwork)
	default:
		return fmt.Errorf("%w (exit code %d)", ErrYTDLPFailed, exitCode)
	}
}

func containsAny(s string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexAny(s, "\r\n"); idx >= 0 {
		return strings.TrimSpace(s[:idx])
	}
	return s
}
