//go:build !unix

package config

// FileOwner reports no owner: the platform has no unix file owners, so
// a check built on it does not apply.
func FileOwner(string) (uid int, name string, ok bool, err error) {
	return 0, "", false, nil
}
