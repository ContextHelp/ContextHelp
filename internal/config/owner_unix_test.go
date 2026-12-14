//go:build unix

package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFileOwner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dpkms.yaml")
	if _, _, ok, err := FileOwner(path); ok || err != nil {
		t.Fatalf("missing file: ok=%v err=%v; want not ok, no error", ok, err)
	}
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	uid, name, ok, err := FileOwner(path)
	if err != nil || !ok || uid != os.Geteuid() || name == "" {
		t.Fatalf("FileOwner = %d %q %v %v; want the current user", uid, name, ok, err)
	}
}
