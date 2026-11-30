package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// A raw submission stores its object before POST /analyze answers: no job
// exists. `--raw --wait` must report the stored object, not poll the jobs
// endpoint for it and claim the work was dropped.
func TestAnalyzeRawWaitReportsStoredObject(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  string
	}{
		{"with source key", "notes:raw-wait"},
		{"without source key", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupTestDB(t)
			file := filepath.Join(t.TempDir(), "x.md")
			if err := os.WriteFile(file, []byte("raw body for the wait test"), 0o600); err != nil {
				t.Fatal(err)
			}
			args := []string{"analyze", "--file", file, "--type", "text", "--raw", "--wait"}
			if tc.key != "" {
				args = append(args, "--source-key", tc.key)
			}
			out, err := db.exec(args...)
			if err != nil {
				t.Fatalf("analyze --raw --wait: %v\n%s", err, out)
			}
			if strings.Contains(out, "Job ID:") {
				t.Errorf("a raw submission has no job; output %q", out)
			}

			objs, _, err := db.Driver.Objects().List(context.Background(), storage.ObjectFilter{Status: "raw", Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
			if len(objs) != 1 {
				t.Fatalf("raw objects stored: %d, want 1", len(objs))
			}
			obj := objs[0]
			if obj.RawContent != "raw body for the wait test" || obj.SourceKey != tc.key {
				t.Errorf("stored object: raw=%q key=%q", obj.RawContent, obj.SourceKey)
			}
			if !strings.Contains(out, "Object ID: "+obj.ID) {
				t.Errorf("output does not name the stored object %s: %q", obj.ID, out)
			}
			if !strings.Contains(out, rawListHint) {
				t.Errorf("output lacks the raw list hint: %q", out)
			}
		})
	}
}

// `ctxt capture --raw --wait` takes the same answer: the stored object,
// with no job to poll.
func TestCaptureRawWaitReportsStoredObject(t *testing.T) {
	db := setupTestDB(t)
	out, err := db.exec("capture", "raw capture body for the wait test", "--raw", "--wait")
	if err != nil {
		t.Fatalf("capture --raw --wait: %v\n%s", err, out)
	}
	objs, _, err := db.Driver.Objects().List(context.Background(), storage.ObjectFilter{Status: "raw", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 1 {
		t.Fatalf("raw objects stored: %d, want 1", len(objs))
	}
	if !strings.Contains(out, "Object ID: "+objs[0].ID) || strings.Contains(out, "Job ID:") {
		t.Errorf("output %q, want the stored object %s and no job", out, objs[0].ID)
	}
	if !strings.Contains(out, rawListHint) {
		t.Errorf("output lacks the raw list hint: %q", out)
	}
}

// The hint names the listing that shows raw objects, which a plain
// `ctxt list` (active only) does not.
const rawListHint = "ctxt list --status raw"
