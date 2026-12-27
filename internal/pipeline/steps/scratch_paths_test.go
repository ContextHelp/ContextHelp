package steps

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// hookDoc runs do with the path it is handed, as a document provider.
type hookDoc struct {
	pathRecorder
	do func(ctx context.Context, path string) error
}

func (h *hookDoc) ExtractPDF(ctx context.Context, p string) (*providers.DocumentResult, error) {
	return nil, h.do(ctx, p)
}

var errTool = errors.New("tool failed")

// A step's error ends in the job record: it names no server folder.
func TestStepErrorsHideScratchPaths(t *testing.T) {
	var path string
	doc := &hookDoc{do: func(_ context.Context, p string) error {
		path = p
		return fmt.Errorf("pdftotext: open %s: %w", p, errTool)
	}}
	err := runOne(NewPDFExtractor(WithDocumentProvider(doc)), subtypePDF, "a.pdf", fakePDF("x"))
	require.ErrorIs(t, err, errTool)
	assert.NotContains(t, err.Error(), "ctxt-input-")
	assert.NotContains(t, err.Error(), path)

	// The real document provider, on a file that is no archive.
	err = runOne(NewOfficeExtractor(WithOfficeDocumentProvider(providers.NewGolibDocumentProvider())),
		"office", "a.docx", fakeDOCX("broken"))
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "ctxt-input-")
	assert.NotContains(t, err.Error(), string(os.PathSeparator)+"scratch")
}

type pathError struct{ pathRecorder }

func (p *pathError) Diarize(_ context.Context, path string, _ []providers.TranscriptSegment) (*providers.DiarizedResult, error) {
	return nil, fmt.Errorf("pyannote: cannot read %s", path)
}

func TestDiarizationErrorHidesScratchPaths(t *testing.T) {
	out, err := pipeline.RunSteps(context.Background(),
		&pipeline.Pipeline{Steps: []pipeline.PipelineStep{NewSpeakerDiarizer(true, WithDiarizationProvider(&pathError{}))}},
		&storage.KnowledgeObject{Source: "a", RawContent: fakeOgg("x")})
	require.NoError(t, err)
	msg, _ := out.Metadata["diarization_error"].(string)
	require.Contains(t, msg, "pyannote")
	assert.NotContains(t, msg, "ctxt-input-")
}

// The plaintext a step writes for a provider goes on every way out of the
// step: an error, a panic, a canceled or expired run.
func TestSubmittedFileRemovedOnEveryExit(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	expired, done := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer done()
	for name, tc := range map[string]struct {
		ctx context.Context
		do  func(context.Context) error
	}{
		"error":   {context.Background(), func(context.Context) error { return errTool }},
		"panic":   {context.Background(), func(context.Context) error { panic("provider panicked") }},
		"cancel":  {canceled, func(ctx context.Context) error { cancel(); <-ctx.Done(); return ctx.Err() }},
		"timeout": {expired, func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }},
	} {
		t.Run(name, func(t *testing.T) {
			var path string
			doc := &hookDoc{do: func(ctx context.Context, p string) error {
				path = p
				require.FileExists(t, p)
				return tc.do(ctx)
			}}
			func() {
				defer func() { _ = recover() }()
				_, _ = pipeline.RunSteps(tc.ctx,
					&pipeline.Pipeline{Steps: []pipeline.PipelineStep{NewPDFExtractor(WithDocumentProvider(doc))}},
					&storage.KnowledgeObject{RawContent: fakePDF("secret"), Subtype: subtypePDF})
			}()
			require.NotEmpty(t, path)
			assert.NoFileExists(t, path)
		})
	}
}
