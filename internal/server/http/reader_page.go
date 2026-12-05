package http

import (
	"embed"
	"io/fs"
	"net/http"

	"github.com/go-chi/chi/v5"
)

//go:embed readerpage/reader.html readerpage/reader.js
var readerFS embed.FS

// ReaderPath is the minimal signed-in view of a subscriber (ADR-089):
// its topics, what they expose, and a button that mints a pull key. It
// is a static page; every read goes through the API as the signed-in
// reader, so it shows only what the share policies allow.
const ReaderPath = "/ui/reader"

func mountReaderPage(r chi.Router) {
	sub, err := fs.Sub(readerFS, "readerpage")
	if err != nil {
		panic("reader page: " + err.Error())
	}
	serve := func(name, contentType string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			b, err := fs.ReadFile(sub, name)
			if err != nil {
				WriteError(w, http.StatusNotFound, CodeNotFound, "resource not found")
				return
			}
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("Cache-Control", "no-cache")
			_, _ = w.Write(b)
		}
	}
	html := serve("reader.html", "text/html; charset=utf-8")
	js := serve("reader.js", "text/javascript; charset=utf-8")
	r.Get(ReaderPath, html)
	r.Head(ReaderPath, html)
	r.Get(ReaderPath+".js", js)
	r.Head(ReaderPath+".js", js)
}
