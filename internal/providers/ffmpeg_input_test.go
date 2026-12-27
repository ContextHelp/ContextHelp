package providers

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// capturedInputs runs every ffmpeg-backed call over data, named name, and
// returns the command lines.
func capturedInputs(t *testing.T, name, data string) [][]string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, []byte(data), 0o600))
	var calls [][]string
	ctx := WithCommandRunner(context.Background(), func(_ context.Context, tool string, args ...string) (string, string, int, error) {
		calls = append(calls, append([]string{tool}, args...))
		return `{"streams":[],"format":{}}`, "", 0, nil
	})
	p := NewFFmpegVideoProvider()
	_, _ = p.ProbeMetadata(ctx, path)
	_, _ = p.ExtractAudio(ctx, path, t.TempDir())
	_, _ = probeVideoDurationMS(ctx, path)
	return calls
}

func TestFFmpegInputNamesItsDemuxer(t *testing.T) {
	for demuxer, data := range map[string]string{
		"mov":      "\x00\x00\x00\x0cftypisom",
		"wav":      "RIFF\x00\x00\x00\x00WAVEfmt ",
		"matroska": "\x1a\x45\xdf\xa3\x00\x00",
		"mp3":      "\xff\xfb\x90\x00\x00",
	} {
		t.Run(demuxer, func(t *testing.T) {
			// The name says playlist: the content decides.
			calls := capturedInputs(t, "x.m3u8", data)
			require.Len(t, calls, 3)
			for _, c := range calls {
				in := slices.Index(c, "-i")
				require.Positive(t, in, c)
				opts := strings.Join(c[:in], " ")
				assert.Contains(t, opts, "-protocol_whitelist file ")
				assert.Contains(t, opts, "-format_whitelist "+demuxer)
				assert.Contains(t, opts+" ", "-f "+demuxer+" ")
				if demuxer == "mov" {
					assert.Contains(t, opts, "-enable_drefs 0")
				}
			}
		})
	}
}

func TestFFmpegNeverRunsOnAReferenceFormat(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "marker.ts")
	require.NoError(t, os.WriteFile(marker, []byte("marker"), 0o600))
	for name, data := range map[string]string{
		"hls":            "#EXTM3U\n#EXTINF:1,\nfile://" + marker + "\n",
		"concat":         "ffconcat version 1.0\nfile '" + marker + "'\n",
		"dash":           `<!--free--><MPD><BaseURL>` + marker + `</BaseURL></MPD>`,
		"footer and hls": "ID3\x04\x00\x10\x00\x00\x00\x00\xff\xfb\x90\x00\x00\x00\x00\x00\x00\x00#EXTM3U\n" + marker,
	} {
		t.Run(name, func(t *testing.T) {
			assert.Empty(t, capturedInputs(t, "x.mp4", data))
		})
	}
}

// Every ffmpeg and ffprobe call takes its input from ffmpegInputArgs, which
// names the demuxer and the protocol: one that does not would let ffmpeg
// decide what a file is, and follow what it references.
func TestEveryFFmpegCallUsesInputArgs(t *testing.T) {
	// Records from a capture device; it is given no file.
	exempt := filepath.Join("adapter", "mic")
	fset := token.NewFileSet()
	found := 0
	for _, root := range []string{"../../internal", "../../cmd", "../../pkg"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") ||
				strings.Contains(path, exempt) {
				return err
			}
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				runs, inputs, dashI := ffmpegUse(fn)
				if runs {
					found++
					assert.True(t, inputs, "%s: %s runs ffmpeg without ffmpegInputArgs", path, fn.Name.Name)
				}
				// Here "-i" is ffmpeg's input; elsewhere other tools use the flag.
				if strings.Contains(path, filepath.Join("internal", "providers")) && fn.Name.Name != "ffmpegInputArgs" {
					assert.False(t, dashI, "%s: %s builds its own -i", path, fn.Name.Name)
				}
			}
			return nil
		})
		require.NoError(t, err)
	}
	assert.GreaterOrEqual(t, found, 5, "the calls this guards were not found")
}

// ffmpegUse reports whether fn runs ffmpeg or ffprobe, whether it takes
// input arguments from ffmpegInputArgs, and whether it writes "-i" itself.
func ffmpegUse(fn *ast.FuncDecl) (runs, inputs, dashI bool) {
	isTool := func(e ast.Expr) bool {
		switch v := e.(type) {
		case *ast.Ident:
			return v.Name == "toolFFmpeg" || v.Name == "toolFFprobe"
		case *ast.BasicLit:
			return v.Value == `"ffmpeg"` || v.Value == `"ffprobe"`
		}
		return false
	}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.BasicLit:
			dashI = dashI || v.Value == `"-i"`
		case *ast.CallExpr:
			var name string
			switch f := v.Fun.(type) {
			case *ast.Ident:
				name = f.Name
			case *ast.SelectorExpr:
				name = f.Sel.Name
			}
			switch name {
			case "ffmpegInputArgs":
				inputs = true
			case "RunCommand", "RunCommandRaw", "command", "Command", "CommandContext":
				runs = runs || slices.ContainsFunc(v.Args, isTool)
			}
		}
		return true
	})
	return runs, inputs, dashI
}
