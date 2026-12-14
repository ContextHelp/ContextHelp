//go:build !windows

package pidfile

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// Owner returns the uid owning port's pidfile in dir; ok is false when
// there is none.
func Owner(dir string, port int) (uid int, ok bool) {
	fi, err := os.Stat(filepath.Join(dir, fmt.Sprintf("%d.pid", port)))
	if err != nil {
		return 0, false
	}
	st, isUnix := fi.Sys().(*syscall.Stat_t)
	if !isUnix {
		return 0, false
	}
	return int(st.Uid), true // #nosec G115 -- uids fit in int
}
