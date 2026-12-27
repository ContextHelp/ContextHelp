package providers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// TesseractOCRProvider shells out to the tesseract CLI.
type TesseractOCRProvider struct {
	language string
}

func NewTesseractOCRProvider(language string) *TesseractOCRProvider {
	if language == "" {
		language = defaultOCRLanguage
	}
	return &TesseractOCRProvider{language: language}
}

func (p *TesseractOCRProvider) Name() string { return backendTesseract }

func (p *TesseractOCRProvider) Extract(ctx context.Context, imageData []byte, contentType string) (*OCRResult, error) {
	// tesseract takes a file it does not recognise as an image for a list
	// of image files to read: only images reach it.
	if !isImage(imageData) {
		return nil, fmt.Errorf("tesseract: %w", ErrNotAnImage)
	}

	// A folder of its own, holding only the input, and tesseract runs in
	// it: a broken image with a valid header still sends it into list mode,
	// where the names it reads are relative to the working folder.
	dir, err := os.MkdirTemp("", "ctxt-ocr-*")
	if err != nil {
		return nil, fmt.Errorf("tesseract: create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	input, err := filepath.Abs(filepath.Join(dir, "input"+extensionForContentType(contentType)))
	if err == nil {
		err = os.WriteFile(input, imageData, 0o600)
	}
	if err != nil {
		return nil, fmt.Errorf("tesseract: write temp file: %w", pathless(err, dir))
	}
	ctx = inInputDir(ctx, input)

	// Run tesseract to get plain text.
	result, err := RunCommand(ctx, toolTesseract, input, "stdout", "-l", p.language)
	if err != nil {
		return nil, fmt.Errorf("tesseract: %w", pathless(err, dir))
	}

	text := strings.TrimSpace(result.Stdout)

	// Run tesseract with HOCR to get confidence.
	confidence := estimateConfidence(ctx, input, p.language)

	return &OCRResult{
		Text:       text,
		Confidence: confidence,
	}, nil
}

// ErrNotAnImage marks OCR input that is not an image.
var ErrNotAnImage = errors.New("content is not a supported image")

// isImage reports whether data starts as an image leptonica recognises.
// The list is narrower than leptonica's on purpose: what it does not
// recognise it reads as file names. It needs 12 bytes to recognise any.
func isImage(data []byte) bool {
	if len(data) < 12 {
		return false
	}
	has := func(off int, magic ...string) bool {
		return slices.ContainsFunc(magic, func(m string) bool {
			return len(data) >= off+len(m) && string(data[off:off+len(m)]) == m
		})
	}
	return has(0, "\x89PNG\r\n\x1a\n", "\xff\xd8\xff", "GIF87a", "GIF89a",
		"II*\x00", "MM\x00*", "II+\x00", "MM\x00+") ||
		has(0, "RIFF") && has(8, "WEBP") ||
		// BMP: the two letters alone could start a file name, so the
		// reserved bytes of its header must be zero too.
		has(0, "BM") && has(6, "\x00\x00\x00\x00")
}

// estimateConfidence runs tesseract with tsv output to extract word confidences.
func estimateConfidence(ctx context.Context, imagePath, language string) float64 {
	result, err := RunCommand(ctx, toolTesseract, imagePath, "stdout", "-l", language, "tsv")
	if err != nil {
		return 0.0
	}

	return meanWordConfidence(result.Stdout)
}

// meanWordConfidence averages the confidence of the words in tesseract tsv
// output, as 0.0 to 1.0. Columns: level, page_num, block_num, par_num,
// line_num, word_num, left, top, width, height, conf, text. Only word rows
// (level 5, non-empty text, conf >= 0) count; structural rows report conf -1.
func meanWordConfidence(tsv string) float64 {
	var total, count float64
	for _, line := range strings.Split(tsv, "\n")[1:] { // skip header
		f := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(f) < 12 || f[0] != "5" || strings.TrimSpace(f[11]) == "" {
			continue
		}
		if c, err := strconv.ParseFloat(f[10], 64); err == nil && c >= 0 {
			total += c
			count++
		}
	}
	if count == 0 {
		return 0.0
	}
	return total / count / 100.0 // tesseract reports 0-100, we want 0.0-1.0
}

func extensionForContentType(ct string) string {
	switch {
	case strings.Contains(ct, "png"):
		return ".png"
	case strings.Contains(ct, "jpeg"), strings.Contains(ct, "jpg"):
		return ".jpg"
	case strings.Contains(ct, "tiff"), strings.Contains(ct, "tif"):
		return ".tiff"
	case strings.Contains(ct, "bmp"):
		return ".bmp"
	case strings.Contains(ct, "webp"):
		return ".webp"
	case strings.Contains(ct, "gif"):
		return ".gif"
	default:
		return ".png"
	}
}
