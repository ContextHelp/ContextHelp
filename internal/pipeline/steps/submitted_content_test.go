package steps

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Fake media: the leading bytes of each container, then a tag.
func fakeOgg(tag string) string { return "OggS" + tag }
func fakeWAV(tag string) string { return "RIFF\x00\x00\x00\x00WAVEfmt " + tag }
func fakeMP4(tag string) string {
	return string([]byte{0, 0, 0, byte(12 + len(tag))}) + "ftypisom" + tag
}
func fakePDF(tag string) string  { return "%PDF-1.4\n" + tag }
func fakeDOCX(tag string) string { return "PK\x03\x04" + tag }

// pathRecorder is every file-reading provider: it keeps what it was
// handed, as the real backends would read it.
type pathRecorder struct {
	mu    sync.Mutex
	fail  error
	paths []string
	read  []string
	modes []fs.FileMode
}

func (r *pathRecorder) Name() string { return "recorder" }

func (r *pathRecorder) take(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.paths = append(r.paths, path)
	r.read = append(r.read, string(data))
	r.modes = append(r.modes, info.Mode().Perm())
	return string(data), r.fail
}

func (r *pathRecorder) document(path string) (*providers.DocumentResult, error) {
	text, err := r.take(path)
	if err != nil {
		return nil, err
	}
	return &providers.DocumentResult{FullText: text, PageCount: 1}, nil
}

func (r *pathRecorder) ExtractPDF(_ context.Context, p string) (*providers.DocumentResult, error) {
	return r.document(p)
}

func (r *pathRecorder) ExtractOffice(_ context.Context, p string) (*providers.DocumentResult, error) {
	return r.document(p)
}

func (r *pathRecorder) ParseMarkdown(context.Context, string) (*providers.DocumentResult, error) {
	return &providers.DocumentResult{}, nil
}

func (r *pathRecorder) Transcribe(_ context.Context, p string, _ providers.TranscribeOptions) (*providers.TranscriptResult, error) {
	if _, err := r.take(p); err != nil {
		return nil, err
	}
	return &providers.TranscriptResult{FullText: "spoken words"}, nil
}

func (r *pathRecorder) Diarize(_ context.Context, p string, s []providers.TranscriptSegment) (*providers.DiarizedResult, error) {
	if _, err := r.take(p); err != nil {
		return nil, err
	}
	return &providers.DiarizedResult{Segments: s}, nil
}

func (r *pathRecorder) ProbeMetadata(context.Context, string) (*providers.VideoMetadata, error) {
	return &providers.VideoMetadata{}, nil
}

func (r *pathRecorder) ExtractAudio(_ context.Context, p, dir string) (*providers.ExtractedAudio, error) {
	if _, err := r.take(p); err != nil {
		return nil, err
	}
	return &providers.ExtractedAudio{Path: filepath.Join(dir, "a.wav")}, nil
}

func (r *pathRecorder) ExtractFrames(ctx context.Context, src providers.MediaSource, _ providers.FrameOptions, _ providers.FrameYield) error {
	if local, ok := src.(providers.LocalFileSource); ok {
		_, err := r.take(local.LocalPath())
		return err
	}
	rc, err := src.Open(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	data, err := io.ReadAll(rc)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.read = append(r.read, string(data))
	return errors.Join(err, r.fail)
}

// fileSteps is every step that hands a file to a provider, with content of
// the kind it reads.
func fileSteps(r *pathRecorder) map[string]struct {
	step    pipeline.PipelineStep
	content func(string) string
	subtype string
} {
	type fileStep = struct {
		step    pipeline.PipelineStep
		content func(string) string
		subtype string
	}
	return map[string]fileStep{
		"pdf":        {NewPDFExtractor(WithDocumentProvider(r)), fakePDF, subtypePDF},
		"office":     {NewOfficeExtractor(WithOfficeDocumentProvider(r)), fakeDOCX, "office"},
		"transcribe": {NewAudioTranscriber(WithTranscriptionProvider(r)), fakeWAV, ""},
		// Diarization is text-step: it runs once the content is text.
		"diarize": {NewSpeakerDiarizer(true, WithDiarizationProvider(r)), fakeOgg, ""},
		"audio":   {NewAudioExtractor(WithVideoProvider(r)), fakeMP4, ""},
		"frames":  {NewFrameSampler(WithFrameProvider(r)), fakeMP4, ""},
	}
}

func runOne(step pipeline.PipelineStep, subtype, source, content string) error {
	_, err := pipeline.RunSteps(context.Background(), &pipeline.Pipeline{Steps: []pipeline.PipelineStep{step}},
		&storage.KnowledgeObject{Source: source, RawContent: content, Subtype: subtype})
	return err
}

func TestFileStepsReadSubmittedBytesNotSource(t *testing.T) {
	source := filepath.Join(t.TempDir(), "server-only")
	require.NoError(t, os.WriteFile(source, []byte("server secret"), 0o600))
	for _, providerErr := range []error{nil, errors.New("provider broke")} {
		r := &pathRecorder{fail: providerErr}
		for name, fs := range fileSteps(r) {
			t.Run(name, func(t *testing.T) {
				r.paths, r.read, r.modes = nil, nil, nil
				content := fs.content("submitted")
				err := runOne(fs.step, fs.subtype, source, content)
				if providerErr == nil {
					require.NoError(t, err)
				}
				require.Equal(t, []string{content}, r.read, "the provider reads what was submitted")
				for i, p := range r.paths {
					assert.NotEqual(t, source, p)
					assert.Equal(t, os.FileMode(0o600), r.modes[i])
					assert.NoFileExists(t, p, "temp file left behind")
					assert.NoDirExists(t, filepath.Dir(p), "temp dir left behind")
				}
			})
		}
	}
}

// A submission without the bytes fails the same way whether or not its
// source names a file.
func TestFileStepsWithoutContentNeverOpenSource(t *testing.T) {
	present := filepath.Join(t.TempDir(), "present.wav")
	require.NoError(t, os.WriteFile(present, []byte(fakeWAV("server secret")), 0o600))
	r := &pathRecorder{}
	steps := fileSteps(r)
	steps["filereader"] = struct {
		step    pipeline.PipelineStep
		content func(string) string
		subtype string
	}{step: NewFileReader()}
	for name, fs := range steps {
		t.Run(name, func(t *testing.T) {
			r.read = nil
			a := runOne(fs.step, fs.subtype, present, "")
			b := runOne(fs.step, fs.subtype, present+".absent", "")
			assert.Empty(t, r.read, "a provider was handed something")
			if name == "diarize" {
				return // optional enrichment: recorded, not failed
			}
			require.Error(t, a)
			require.Error(t, b)
			assert.Equal(t, a.Error(), b.Error())
			assert.NotContains(t, a.Error(), present)
		})
	}
}

// ffmpeg and speech tools follow references a playlist or script holds:
// only media containers reach them.
func TestMediaStepsRefuseReferenceFormats(t *testing.T) {
	for name, content := range map[string]string{
		"hls":              "#EXTM3U\n#EXTINF:10,\nfile:///etc/hosts\n",
		"concat":           "ffconcat version 1.0\nfile '/etc/hosts'\n",
		"sdp":              "v=0\nc=IN IP4 127.0.0.1\n",
		"id3-then-hls":     "ID3\x04\x00\x00\x00\x00\x00\x00#EXTM3U\n",
		"plain path":       "/etc/hosts\n",
		"truncated header": "RIFF",
	} {
		for stepName, fs := range fileSteps(&pathRecorder{}) {
			if fs.subtype != "" || stepName == "diarize" {
				continue
			}
			t.Run(name+"/"+stepName, func(t *testing.T) {
				r := &pathRecorder{}
				err := runOne(fileSteps(r)[stepName].step, "", "clip.mp4", content)
				require.Error(t, err)
				assert.True(t, pipeline.IsPermanent(err), "retrying cannot make it media: %v", err)
				assert.Empty(t, r.read)
			})
		}
	}
}

// A step that runs after another replaced the content with text still
// reads the captured media.
func TestFramesReadTheMediaAfterTranscription(t *testing.T) {
	r := &pathRecorder{}
	media := fakeMP4("video")
	_, err := pipeline.RunSteps(context.Background(), &pipeline.Pipeline{Steps: []pipeline.PipelineStep{
		NewAudioTranscriber(WithTranscriptionProvider(r)),
		NewFrameSampler(WithFrameProvider(r)),
	}}, &storage.KnowledgeObject{Source: "clip.mp4", RawContent: media})
	require.NoError(t, err)
	assert.Equal(t, []string{media, media}, r.read)
}

func TestConcurrentRunsWithOneSourceNameKeepTheirOwnBytes(t *testing.T) {
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			content := fakePDF(strings.Repeat("x", i+1))
			r := &pathRecorder{}
			assert.NoError(t, runOne(NewPDFExtractor(WithDocumentProvider(r)), subtypePDF, "same.pdf", content))
			assert.Equal(t, []string{content}, r.read)
		})
	}
	wg.Wait()
}
