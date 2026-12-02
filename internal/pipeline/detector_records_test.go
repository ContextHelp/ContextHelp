package pipeline

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func TestDetectorFromRecord(t *testing.T) {
	for _, tc := range []struct {
		name string
		rec  storage.DetectorRecord
		ok   bool
	}{
		{"extension", storage.DetectorRecord{Kind: storage.DetectorKindExtension, Pattern: ".pdf", PipelineName: "p"}, true},
		{"extension no pattern", storage.DetectorRecord{Kind: storage.DetectorKindExtension, PipelineName: "p"}, false},
		{"url", storage.DetectorRecord{Kind: storage.DetectorKindURLPattern, Pattern: `a\.b`, PipelineName: "p"}, true},
		{"bad regex", storage.DetectorRecord{Kind: storage.DetectorKindURLPattern, Pattern: "(", PipelineName: "p"}, false},
		{"content_test", storage.DetectorRecord{Kind: "content_test", Pattern: "x", PipelineName: "p"}, false},
		{"empty", storage.DetectorRecord{PipelineName: "p"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := DetectorFromRecord(&tc.rec)
			if (err == nil) != tc.ok || (tc.ok && d == nil) {
				t.Fatalf("d=%v err=%v, want ok=%v", d, err, tc.ok)
			}
		})
	}
}
