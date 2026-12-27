package providers

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tesseract takes a file it does not recognise as an image for a list of
// image files to read: only images reach it.
func TestTesseractRefusesWhatIsNotAnImage(t *testing.T) {
	for name, content := range map[string]string{
		"path list":       "/srv/private/scan.png\n",
		"url":             "http://127.0.0.1/x.png\n",
		"pnm-like":        "P3\n/srv/private/scan.png\n",
		"bmp-like":        "BM/srv/private/scan.png\nmore text here\n",
		"truncated png":   "\x89PNG",
		"riff, not image": "RIFF\x00\x00\x00\x00WAVEfmt ",
		"empty":           "",
	} {
		t.Run(name, func(t *testing.T) {
			ran := false
			ctx := WithCommandRunner(context.Background(), func(context.Context, string, ...string) (string, string, int, error) {
				ran = true
				return "", "", 0, nil
			})
			_, err := NewTesseractOCRProvider("").Extract(ctx, []byte(content), "image/png")
			require.Error(t, err)
			assert.False(t, ran, "tesseract was run")
		})
	}
}

func TestTesseractAcceptsImages(t *testing.T) {
	for name, content := range map[string]string{
		"png":     "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR",
		"jpeg":    "\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01",
		"gif":     "GIF89a\x01\x00\x01\x00\x00\x00",
		"tiff-le": "II*\x00\x08\x00\x00\x00\x00\x00\x00\x00",
		"tiff-be": "MM\x00*\x00\x00\x00\x08\x00\x00\x00\x00",
		"webp":    "RIFF\x00\x00\x00\x00WEBPVP8 ",
		"bmp":     "BM\x3a\x00\x00\x00\x00\x00\x00\x00\x36\x00\x00\x00\x28\x00\x00\x00",
	} {
		t.Run(name, func(t *testing.T) {
			ran := false
			ctx := WithCommandRunner(context.Background(), func(context.Context, string, ...string) (string, string, int, error) {
				ran = true
				return "text", "", 0, nil
			})
			_, err := NewTesseractOCRProvider("").Extract(ctx, []byte(content), "image/"+name)
			require.NoError(t, err)
			assert.True(t, ran)
		})
	}
}
