package providers_test

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/providers/providertest"
)

// These run the installed tools, and skip without them.
func needTools(t *testing.T, names ...string) {
	t.Helper()
	for _, n := range names {
		if _, err := exec.LookPath(n); err != nil {
			t.Skipf("%s not installed", n)
		}
	}
}

// The real tools accept the input arguments ffmpeg is given.
func TestFFmpegReadsMediaWithItsDemuxerNamed(t *testing.T) {
	needTools(t, "ffmpeg", "ffprobe")
	ctx := context.Background()
	video := providertest.MediaFile(t, providertest.MediaVideo)
	p := providers.NewFFmpegVideoProvider()

	meta, err := p.ProbeMetadata(ctx, video)
	require.NoError(t, err)
	assert.Equal(t, 320, meta.Width)

	audio, err := p.ExtractAudio(ctx, video, t.TempDir())
	require.NoError(t, err)
	_, err = p.ProbeMetadata(ctx, audio.Path)
	require.NoError(t, err)

	frames, err := providers.CollectFrames(ctx, providers.NewFFmpegFrameProvider(), providers.FileSource(video),
		providers.FrameOptions{MaxFPS: 1, SceneDetection: true})
	require.NoError(t, err)
	assert.NotEmpty(t, frames)
}

// tesseract reads a file it does not take for an image as a list of image
// files. Whatever passes the image check, ahead of such a list, must not
// make it read the files listed.
func TestTesseractNeverReadsAListedFile(t *testing.T) {
	needTools(t, "tesseract")
	// A readable image the input must not lead tesseract to.
	img := image.NewGray(image.Rect(0, 0, 40, 20))
	img.Set(1, 1, color.Black)
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	marker := filepath.Join(t.TempDir(), "marker.png")
	require.NoError(t, os.WriteFile(marker, buf.Bytes(), 0o600))

	for _, magic := range []string{
		"\x89PNG\r\n\x1a\n", "\xff\xd8\xff\xe0", "GIF87a", "GIF89a",
		"II*\x00", "MM\x00*", "II+\x00", "MM\x00+", "RIFF\x10\x00\x00\x00WEBP",
		"BM\x3a\x00\x00\x00\x00\x00\x00\x00\x36\x00\x00\x00\x28\x00\x00\x00",
	} {
		var ran []string
		ctx := providers.WithCommandRunner(context.Background(), func(ctx context.Context, name string, args ...string) (string, string, int, error) {
			var stdout, stderr bytes.Buffer
			cmd := exec.CommandContext(ctx, name, args...)
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()
			ran = append(ran, stderr.String())
			return stdout.String(), stderr.String(), cmd.ProcessState.ExitCode(), err
		})
		input := magic + "\n" + marker + "\n"
		_, err := providers.NewTesseractOCRProvider("").Extract(ctx, []byte(input), "image/png")
		require.Error(t, err, "%q", magic)
		require.NotEmpty(t, ran, "%q did not reach tesseract", magic)
		assert.NotContains(t, strings.Join(ran, ""), marker, "%q: tesseract went to the listed file", magic)
	}
}

// Office extraction resolves no entity and follows no relationship.
func TestDocxFollowsNoReference(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "marker.txt")
	require.NoError(t, os.WriteFile(marker, []byte("markertext"), 0o600))
	const ns = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`
	docx := func(parts map[string]string) string {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for name, body := range parts {
			w, err := zw.Create(name)
			require.NoError(t, err)
			_, err = w.Write([]byte(body))
			require.NoError(t, err)
		}
		require.NoError(t, zw.Close())
		p := filepath.Join(t.TempDir(), "input.docx")
		require.NoError(t, os.WriteFile(p, buf.Bytes(), 0o600))
		return p
	}
	p := providers.NewGolibDocumentProvider()

	entity := docx(map[string]string{"word/document.xml": `<!DOCTYPE d [<!ENTITY e SYSTEM "file://` + marker + `">]>` +
		`<w:document ` + ns + `><w:body><w:p><w:r><w:t>&e;</w:t></w:r></w:p></w:body></w:document>`})
	res, err := p.ExtractOffice(context.Background(), entity)
	if err == nil {
		assert.NotContains(t, res.FullText, "markertext")
	}

	external := docx(map[string]string{
		"word/document.xml": `<w:document ` + ns + `><w:body><w:p><w:r><w:t>body</w:t></w:r></w:p></w:body></w:document>`,
		"word/_rels/document.xml.rels": `<Relationships><Relationship Id="r1" TargetMode="External" Target="file://` +
			marker + `"/></Relationships>`,
	})
	res, err = p.ExtractOffice(context.Background(), external)
	require.NoError(t, err)
	assert.Equal(t, "body", res.FullText)
}
