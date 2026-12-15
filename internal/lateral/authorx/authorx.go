// Package authorx adapts the page-author extractor (internal/pagemeta/
// authors) to lateral: it returns lateral.Author, and HTTPResolver is the
// optional network fallback strategies use when a capture carried none.
package authorx

import (
	"github.com/ideacrafterslabs/ctxt/internal/lateral"
	"github.com/ideacrafterslabs/ctxt/internal/pagemeta/authors"
)

// Head is a page head as ibr returns it; see authors.Head.
type Head = authors.Head

// HeadJSONLD is one JSON-LD script body of a Head.
type HeadJSONLD = authors.HeadJSONLD

// Extract returns the authors of the page served at pageURL.
func Extract(pageURL string, body []byte) []lateral.Author {
	return convert(authors.Extract(pageURL, body))
}

// FromHead returns the authors of a page from its head alone.
func FromHead(pageURL string, h Head) []lateral.Author {
	return convert(authors.FromHead(pageURL, h))
}

func convert(in []authors.Author) []lateral.Author {
	if in == nil {
		return nil
	}
	out := make([]lateral.Author, len(in))
	for i, a := range in {
		out[i] = lateral.Author(a)
	}
	return out
}
