package providers

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writePNG writes a small readable image.
func writePNG(t *testing.T, path string) {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 40, 20))
	img.Set(1, 1, color.Black)
	f, err := os.Create(path)
	require.NoError(t, err)
	require.NoError(t, png.Encode(f, img))
	require.NoError(t, f.Close())
}

// A broken TIFF sends tesseract into list mode, where the first name it
// reads is the magic itself, relative to its working folder. It must not
// find a file of that name in the caller process's folder.
func TestTesseractRunsAwayFromTheCallersFolder(t *testing.T) {
	if _, err := exec.LookPath("tesseract"); err != nil {
		t.Skip("tesseract not installed")
	}
	cwd := t.TempDir()
	for _, name := range []string{"MM", "II*", "II+"} {
		writePNG(t, filepath.Join(cwd, name))
	}
	marker := filepath.Join(t.TempDir(), "marker.png")
	writePNG(t, marker)
	t.Chdir(cwd)

	for _, magic := range []string{"MM\x00*", "II*\x00", "II+\x00", "MM\x00+"} {
		_, err := NewTesseractOCRProvider("").Extract(context.Background(), []byte(magic+"\n"+marker+"\n"), "image/tiff")
		assert.Error(t, err, "%q: tesseract read the files the input lists", magic)
	}
}

// Every tool that reads a submitted file runs in the folder that holds it,
// which the server made, not in the server's working folder.
func TestToolsRunInTheInputFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture tools are sh scripts")
	}
	bin, log := t.TempDir(), filepath.Join(t.TempDir(), "pwd.log")
	for _, tool := range []string{"tesseract", "pdftotext", "pdfinfo", "ffprobe", "ffmpeg"} {
		script := "#!/bin/sh\necho \"" + tool + " $(pwd -P)\" >> " + log + "\n" +
			`case "` + tool + `" in ffprobe) echo '{"streams":[{"duration":"1"}],"format":{"duration":"1"}}';; esac` + "\n"
		require.NoError(t, os.WriteFile(filepath.Join(bin, tool), []byte(script), 0o700)) // #nosec G306 -- fixture must be executable
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	input := filepath.Join(dir, "input.mp4")
	require.NoError(t, os.WriteFile(input, []byte("\x00\x00\x00\x0cftypisom"), 0o600))
	ctx := context.Background()

	_, _ = NewPdftotextDocumentProvider().ExtractPDF(ctx, input)
	_, _ = NewFFmpegVideoProvider().ProbeMetadata(ctx, input)
	_, _ = NewFFmpegVideoProvider().ExtractAudio(ctx, input, t.TempDir())
	_ = NewFFmpegFrameProvider().ExtractFrames(ctx, FileSource(input),
		FrameOptions{MaxFPS: 1, SceneDetection: true}, func(Frame) error { return nil })

	raw, err := os.ReadFile(log)
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	require.GreaterOrEqual(t, len(lines), 6)
	for _, l := range lines {
		tool, pwd, _ := strings.Cut(l, " ")
		assert.Equal(t, dir, pwd, "%s ran elsewhere", tool)
	}

	// tesseract gets a folder of its own, holding only the input.
	require.NoError(t, os.Remove(log))
	require.NoError(t, os.WriteFile(filepath.Join(bin, "tesseract"),
		[]byte("#!/bin/sh\necho \"$(pwd -P) $(ls -A | tr '\\n' ' ')\" >> "+log+"\n"), 0o700)) // #nosec G306 -- fixture must be executable
	_, _ = NewTesseractOCRProvider("").Extract(ctx, []byte("GIF89a\x01\x00\x01\x00\x00\x00"), "image/gif")
	raw, err = os.ReadFile(log)
	require.NoError(t, err)
	first, _, _ := strings.Cut(string(raw), "\n")
	pwd, files, _ := strings.Cut(first, " ")
	assert.Equal(t, "input.gif", strings.TrimSpace(files))
	assert.NoDirExists(t, pwd, "temp folder left behind")
}
