package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	cons "github.com/ideacrafterslabs/ctxt/internal/eval/consolidation"
)

const (
	licenseWiki = "CC BY-SA 4.0 (Wikipedia text)"
	licenseHand = "CC0 1.0 (handwritten test note, fictional)"
)

// storedDoc is one corpus document as fetched into the work dir.
type storedDoc struct {
	cons.Doc
	URL    string `json:"url"`
	RevID  int64  `json:"revid"`
	Text   string `json:"excerpt"`
	SHA256 string `json:"sha256"`
}

// lockEntry is the committed provenance of one document.
type lockEntry struct {
	ID      string `json:"id"`
	Lang    string `json:"lang"`
	Title   string `json:"title"`
	Source  string `json:"source"`
	URL     string `json:"url,omitempty"`
	RevID   int64  `json:"revid,omitempty"`
	Chars   int    `json:"chars"`
	SHA256  string `json:"sha256"`
	License string `json:"license"`
}

func (c config) fixDir() string {
	if c.fixtures != "" {
		return c.fixtures
	}
	return cons.FixturesDir()
}

func (c config) docPath(id string) string  { return filepath.Join(c.work, "docs", id+".json") }
func (c config) textPath(id string) string { return filepath.Join(c.work, "text", id+".txt") }

func fetch(c config) error {
	fx, err := cons.Load(c.fixDir())
	if err != nil {
		return err
	}
	for _, d := range []string{"docs", "text"} {
		if err := os.MkdirAll(filepath.Join(c.work, d), 0o750); err != nil {
			return err
		}
	}
	cl := &http.Client{Timeout: 30 * time.Second}
	var lock []lockEntry
	for _, d := range fx.Docs {
		sd, err := loadDoc(c, d.ID)
		if err != nil || sd.Text == "" || sd.Title != d.Title {
			sd, err = fetchDoc(cl, d)
			if err != nil {
				return fmt.Errorf("%s (%s): %w", d.ID, d.Title, err)
			}
			b, _ := json.MarshalIndent(sd, "", " ")
			if err := os.WriteFile(c.docPath(d.ID), b, 0o600); err != nil {
				return err
			}
			if d.Source == cons.SourceWikipedia {
				fmt.Printf("fetched %s %s (%d chars)\n", d.ID, d.Title, len([]rune(sd.Text)))
				time.Sleep(1200 * time.Millisecond)
			}
		}
		if err := os.WriteFile(c.textPath(d.ID), []byte(sd.Text), 0o600); err != nil {
			return err
		}
		lock = append(lock, entryOf(sd))
	}
	sort.Slice(lock, func(i, j int) bool { return lock[i].ID < lock[j].ID })
	if c.lock {
		b, _ := json.MarshalIndent(lock, "", " ")
		return os.WriteFile(filepath.Join(c.fixDir(), "corpus.lock.json"), append(b, '\n'), 0o600)
	}
	return nil
}

func entryOf(sd storedDoc) lockEntry {
	l := lockEntry{ID: sd.ID, Lang: sd.Lang, Title: sd.Title, Source: sd.Source, URL: sd.URL, RevID: sd.RevID,
		Chars: len([]rune(sd.Text)), SHA256: sd.SHA256, License: licenseWiki}
	if sd.Source == cons.SourceHandwritten {
		l.License = licenseHand
	}
	return l
}

func loadDoc(c config, id string) (storedDoc, error) {
	var sd storedDoc
	b, err := os.ReadFile(c.docPath(id)) // #nosec G304 -- work dir path
	if err != nil {
		return sd, err
	}
	err = json.Unmarshal(b, &sd)
	return sd, err
}

func fetchDoc(cl *http.Client, d cons.Doc) (storedDoc, error) {
	if d.Source == cons.SourceHandwritten {
		text := strings.TrimSpace(d.Text)
		sum := sha256.Sum256([]byte(text))
		return storedDoc{Doc: d, Text: text, SHA256: hex.EncodeToString(sum[:])}, nil
	}
	q := url.Values{
		"action": {"query"}, "format": {"json"}, "formatversion": {"2"}, "redirects": {"1"},
		"prop": {"extracts|revisions"}, "rvprop": {"ids"}, "explaintext": {"1"},
		"exsectionformat": {"plain"}, "titles": {d.Title},
	}
	api := "https://" + d.Lang + ".wikipedia.org/w/api.php?" + q.Encode()
	var body []byte
	var err error
	for attempt := 0; attempt < 6; attempt++ {
		body, err = get(cl, api)
		if err == nil || !strings.Contains(err.Error(), "status 429") {
			break
		}
		time.Sleep(time.Duration(5*(attempt+1)) * time.Second)
	}
	if err != nil {
		return storedDoc{}, err
	}
	var r struct {
		Query struct {
			Pages []struct {
				Title     string `json:"title"`
				Missing   bool   `json:"missing"`
				Extract   string `json:"extract"`
				Revisions []struct {
					RevID int64 `json:"revid"`
				} `json:"revisions"`
			} `json:"pages"`
		} `json:"query"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return storedDoc{}, err
	}
	if len(r.Query.Pages) != 1 || r.Query.Pages[0].Missing || strings.TrimSpace(r.Query.Pages[0].Extract) == "" {
		return storedDoc{}, fmt.Errorf("no article text")
	}
	p := r.Query.Pages[0]
	text := cons.Excerpt(p.Extract, d.MaxChars)
	sum := sha256.Sum256([]byte(text))
	sd := storedDoc{Doc: d, URL: "https://" + d.Lang + ".wikipedia.org/wiki/" + url.PathEscape(strings.ReplaceAll(p.Title, " ", "_")),
		Text: text, SHA256: hex.EncodeToString(sum[:])}
	if len(p.Revisions) > 0 {
		sd.RevID = p.Revisions[0].RevID
	}
	return sd, nil
}

func get(cl *http.Client, api string) ([]byte, error) {
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, api, nil)
	req.Header.Set("User-Agent", "consolidation-eval/0.1 (retrieval measurement on public text)")
	resp, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	return body, nil
}

// loadCorpus reads every document's excerpt and URL from the work dir.
func loadCorpus(c config, fx *cons.Fixtures) (text, urls map[string]string, err error) {
	text, urls = map[string]string{}, map[string]string{}
	for _, d := range fx.Docs {
		sd, err := loadDoc(c, d.ID)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w (run fetch first)", d.ID, err)
		}
		text[d.ID], urls[d.ID] = sd.Text, sd.URL
	}
	return text, urls, nil
}

func validate(c config) error {
	fx, err := cons.Load(c.fixDir())
	if err != nil {
		return err
	}
	text, _, err := loadCorpus(c, fx)
	if err != nil {
		return err
	}
	errs := fx.Validate(text)
	for _, e := range errs {
		fmt.Println(e)
	}
	if len(errs) > 0 {
		return fmt.Errorf("%d fixture errors", len(errs))
	}
	s := fx.Stats()
	fmt.Printf("ok: %d docs (%d wikipedia, %d handwritten; en %d, fr %d), %d topics (%d fat), %d items, %d requests\n",
		s.Docs, s.Wikipedia, s.Handwritten, s.DocsByLang["en"], s.DocsByLang["fr"], s.Topics, s.Fat, s.Items, s.Requests)
	fmt.Printf("relations %v, cross-language %v\nrequests by intent %v, by language %v\n", s.RelByType, s.CrossLangRel, s.ByIntent, s.ByLang)
	return nil
}
