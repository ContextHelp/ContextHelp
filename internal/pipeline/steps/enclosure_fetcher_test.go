package steps

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/safefetch"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob/local"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

func TestEnclosureFetcherStoresBlobAndReadsViaMediaPath(t *testing.T) {
	audioBytes := append([]byte("ID3\x03\x00\x00"), bytes.Repeat([]byte("podcast-frame"), 64)...)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect.mp3":
			http.Redirect(w, r, "/media/episode-42.mp3", http.StatusFound)
		case "/media/episode-42.mp3":
			w.Header().Set("Content-Type", "audio/mpeg; charset=binary")
			_, _ = w.Write(audioBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	blobs, err := local.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	step := NewEnclosureFetcher(
		WithEnclosureHTTPClient(srv.Client()),
		WithEnclosureMaxBytes(1024*1024),
	)

	draft := &storage.KnowledgeObject{
		ID:         "ep-001",
		Source:     "https://podcast.example/episodes/42",
		RawContent: srv.URL + "/redirect.mp3",
		Metadata: map[string]any{
			storageutil.MetadataDataKey: map[string]any{
				storageutil.FeedItemDataKey: map[string]any{
					"enclosure_url":  srv.URL + "/redirect.mp3",
					"enclosure_type": "audio/mpeg",
					"show_notes":     "<p>Episode 42 show notes</p>",
				},
			},
		},
	}

	ctx, scratch := pipeline.WithScratch(pipeline.WithBlobs(context.Background(), blobs))
	defer scratch.Cleanup(nil)

	got, err := step.Run(ctx, draft)
	if err != nil {
		t.Fatalf("enclosure_fetcher run: %v", err)
	}

	if got.ContentType != "audio/mpeg" {
		t.Errorf("ContentType = %q, want audio/mpeg", got.ContentType)
	}
	if got.RawContent != "" {
		t.Errorf("RawContent should be cleared after blob storage, got %d bytes", len(got.RawContent))
	}
	if got.TextContent != "" {
		t.Errorf("TextContent must not hold show notes, got %q", got.TextContent)
	}
	if got.Metadata["show_notes"] != "<p>Episode 42 show notes</p>" {
		t.Errorf("show_notes = %v, want preserved HTML show notes", got.Metadata["show_notes"])
	}

	orig, ok := blob.OriginalOf(got)
	if !ok {
		t.Fatal("expected blob.Original attached to draft")
	}
	sum := sha256.Sum256(audioBytes)
	wantHash := hex.EncodeToString(sum[:])
	if orig.Key != wantHash || orig.SHA256 != wantHash {
		t.Errorf("orig key/sha256 = %q/%q, want %q", orig.Key, orig.SHA256, wantHash)
	}
	if orig.Size != int64(len(audioBytes)) {
		t.Errorf("orig size = %d, want %d", orig.Size, len(audioBytes))
	}
	if orig.FileName != "episode-42.mp3" {
		t.Errorf("orig file_name = %q, want episode-42.mp3", orig.FileName)
	}

	// Verify downstream MediaPath materializes the exact audio bytes from BlobStore.
	mediaPath, err := pipeline.MediaPath(ctx, got)
	if err != nil {
		t.Fatalf("MediaPath: %v", err)
	}
	if filepath.Ext(mediaPath) != ".mp3" {
		t.Errorf("MediaPath ext = %q, want .mp3", filepath.Ext(mediaPath))
	}
	diskBytes, err := os.ReadFile(mediaPath)
	if err != nil {
		t.Fatalf("read MediaPath: %v", err)
	}
	if !bytes.Equal(diskBytes, audioBytes) {
		t.Errorf("MediaPath bytes mismatch: got %d bytes, want %d", len(diskBytes), len(audioBytes))
	}
}

func TestEnclosureFetcherContentTypeValidation(t *testing.T) {
	cases := []struct {
		name        string
		path        string
		contentType string
		wantOK      bool
		wantMIME    string
	}{
		{"audio mpeg", "/ep1.mp3", "audio/mpeg", true, "audio/mpeg"},
		{"octet stream with m4a", "/ep2.m4a", "application/octet-stream", true, "audio/mp4"},
		{"binary octet stream with opus", "/ep3.opus", "binary/octet-stream", true, "audio/opus"},
		{"octet stream without audio ext", "/ep4.bin", "application/octet-stream", false, ""},
		{"html page rejected", "/ep5.mp3", "text/html; charset=utf-8", false, ""},
		{"plain text rejected", "/ep6.mp3", "text/plain", false, ""},
		{"json rejected", "/ep7.json", "application/json", false, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				_, _ = w.Write([]byte("payload-bytes"))
			}))
			defer srv.Close()

			blobs, err := local.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			step := NewEnclosureFetcher(
				WithEnclosureHTTPClient(srv.Client()),
				WithEnclosureBlobStore(blobs),
			)
			draft := &storage.KnowledgeObject{
				ID:         "ep-ct",
				RawContent: srv.URL + tc.path,
			}
			ctx, scratch := pipeline.WithScratch(context.Background())
			defer scratch.Cleanup(nil)

			got, err := step.Run(ctx, draft)
			if tc.wantOK {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if got.ContentType != tc.wantMIME {
					t.Errorf("ContentType = %q, want %q", got.ContentType, tc.wantMIME)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error for content-type %q on %s", tc.contentType, tc.path)
			}
			var perm *pipeline.PermanentError
			if !errors.As(err, &perm) {
				t.Errorf("expected PermanentError, got %T: %v", err, err)
			}
			listed, lerr := blobs.List(context.Background(), "")
			if lerr != nil {
				t.Fatal(lerr)
			}
			if len(listed) != 0 {
				t.Errorf("rejected enclosure stored %d blobs, want 0", len(listed))
			}
		})
	}
}

func TestEnclosureFetcherEnforcesMaxBytesWithoutPartialBlob(t *testing.T) {
	t.Run("streaming body over limit", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "audio/mpeg")
			// Flush to force chunked encoding (unknown Content-Length).
			if fl, ok := w.(http.Flusher); ok {
				_, _ = w.Write(bytes.Repeat([]byte("a"), 128))
				fl.Flush()
				_, _ = w.Write(bytes.Repeat([]byte("b"), 128))
				fl.Flush()
			}
		}))
		defer srv.Close()

		blobs, err := local.New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		step := NewEnclosureFetcher(
			WithEnclosureHTTPClient(srv.Client()),
			WithEnclosureBlobStore(blobs),
			WithEnclosureMaxBytes(100),
		)
		ctx, scratch := pipeline.WithScratch(context.Background())
		defer scratch.Cleanup(nil)

		_, err = step.Run(ctx, &storage.KnowledgeObject{
			ID:         "ep-big",
			RawContent: srv.URL + "/huge.mp3",
		})
		if err == nil {
			t.Fatal("expected size cap error")
		}
		if !strings.Contains(err.Error(), "enclosure_max_bytes") {
			t.Errorf("error = %q, want mention of enclosure_max_bytes", err.Error())
		}
		var perm *pipeline.PermanentError
		if !errors.As(err, &perm) {
			t.Errorf("expected PermanentError, got %T", err)
		}
		listed, lerr := blobs.List(context.Background(), "")
		if lerr != nil {
			t.Fatal(lerr)
		}
		if len(listed) != 0 {
			t.Errorf("oversized enclosure stored %d blobs, want 0", len(listed))
		}
	})

	t.Run("exact limit succeeds", func(t *testing.T) {
		payload := bytes.Repeat([]byte("x"), 100)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(payload)
		}))
		defer srv.Close()

		blobs, err := local.New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		step := NewEnclosureFetcher(
			WithEnclosureHTTPClient(srv.Client()),
			WithEnclosureBlobStore(blobs),
			WithEnclosureMaxBytes(100),
		)
		ctx, scratch := pipeline.WithScratch(context.Background())
		defer scratch.Cleanup(nil)

		got, err := step.Run(ctx, &storage.KnowledgeObject{
			ID:         "ep-exact",
			RawContent: srv.URL + "/exact.mp3",
		})
		if err != nil {
			t.Fatalf("unexpected error at exact limit: %v", err)
		}
		orig, ok := blob.OriginalOf(got)
		if !ok || orig.Size != 100 {
			t.Errorf("orig = %+v (ok=%v), want size 100", orig, ok)
		}
	})
}

func TestEnclosureFetcherRespectsSafeFetchGuard(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3audio"))
	}))
	defer srv.Close()

	// Default guard blocks loopback.
	step := NewEnclosureFetcher()
	_, err := step.Run(context.Background(), &storage.KnowledgeObject{
		ID:         "ep-ssrf",
		RawContent: srv.URL + "/ep.mp3",
	})
	if !errors.Is(err, safefetch.ErrBlocked) {
		t.Fatalf("err = %v, want safefetch.ErrBlocked", err)
	}
	var perm *pipeline.PermanentError
	if !errors.As(err, &perm) {
		t.Errorf("expected PermanentError for blocked address, got %T", err)
	}
}
