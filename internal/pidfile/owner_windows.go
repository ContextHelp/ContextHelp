//go:build windows

package pidfile

// Owner reports no owner on Windows: file owners are not uids there.
func Owner(string, int) (uid int, ok bool) { return 0, false }
