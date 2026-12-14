//go:build unix

package config

import (
	"errors"
	"io/fs"
	"os"
	"os/user"
	"strconv"
	"syscall"
)

// FileOwner reports the owner of the file at path: its uid and the user
// name (the uid as text when the name is unknown). ok is false when the
// file does not exist, or the platform has no file owners.
func FileOwner(path string) (uid int, name string, ok bool, err error) {
	fi, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, "", false, nil
	}
	if err != nil {
		return 0, "", false, err
	}
	st, isStat := fi.Sys().(*syscall.Stat_t)
	if !isStat {
		return 0, "", false, nil
	}
	uid = int(st.Uid)
	name = strconv.Itoa(uid)
	if u, err := user.LookupId(name); err == nil && u.Username != "" {
		name = u.Username
	}
	return uid, name, true, nil
}
