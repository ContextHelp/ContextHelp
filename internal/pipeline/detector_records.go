package pipeline

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"sort"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// LoadDetectors registers the enabled stored detectors (dpkms detector
// add) with r, lowest priority number first. A detector that cannot be
// built, or whose target pipeline r does not know, is skipped with a
// line on warn; it never stops the rest. The daemon and every CLI call
// it, so a stored detector routes the same everywhere.
func LoadDetectors(ctx context.Context, store storage.DetectorStore, r Registry, warn io.Writer) error {
	enabled := true
	records, _, err := store.List(ctx, storage.DetectorFilter{Enabled: &enabled})
	if err != nil {
		return err
	}
	sort.SliceStable(records, func(i, j int) bool { return records[i].Priority < records[j].Priority })
	for _, rec := range records {
		d, err := DetectorFromRecord(rec)
		if err != nil {
			fmt.Fprintf(warn, "Warning: detector %s skipped: %v\n", rec.ID, err)
			continue
		}
		if _, err := r.Get(rec.PipelineName); err != nil {
			fmt.Fprintf(warn, "Warning: detector %s skipped: pipeline %q does not resolve\n", rec.ID, rec.PipelineName)
			continue
		}
		r.RegisterDetector(d)
	}
	return nil
}

// DetectorFromRecord builds the detector a stored record describes. A
// kind other than extension and url_pattern, and a pattern that does not
// compile, are errors.
func DetectorFromRecord(rec *storage.DetectorRecord) (Detector, error) {
	switch rec.Kind {
	case storage.DetectorKindExtension:
		if rec.Pattern == "" {
			return nil, fmt.Errorf("extension detector has no pattern")
		}
		return NewExtensionDetector(map[string]string{rec.Pattern: rec.PipelineName}), nil
	case storage.DetectorKindURLPattern:
		pat, err := regexp.Compile(rec.Pattern)
		if err != nil {
			return nil, fmt.Errorf("invalid pattern %q: %w", rec.Pattern, err)
		}
		return NewURLPatternDetector(rec.PipelineName, pat), nil
	}
	return nil, fmt.Errorf("unknown kind %q (want %s or %s)", rec.Kind, storage.DetectorKindExtension, storage.DetectorKindURLPattern)
}
