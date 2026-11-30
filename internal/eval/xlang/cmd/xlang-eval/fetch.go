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
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/eval/xlang"
)

const license = "CC BY-SA 4.0 (Wikipedia text)"

// storedDoc is a fetched document in the work dir.
type storedDoc struct {
	xlang.Doc
	URL    string `json:"url"`
	RevID  int64  `json:"revid"`
	Text   string `json:"text"`
	SHA256 string `json:"sha256"`
}

// lockEntry is the committed provenance of one document.
type lockEntry struct {
	ID      string `json:"id"`
	Lang    string `json:"lang"`
	Title   string `json:"title"`
	URL     string `json:"url"`
	RevID   int64  `json:"revid"`
	Chars   int    `json:"chars"`
	SHA256  string `json:"sha256"`
	License string `json:"license"`
}

func (c config) fixturesDir() string {
	if c.fixtures != "" {
		return c.fixtures
	}
	return xlang.FixturesDir()
}

func fetch(c config) error {
	docs, err := xlang.LoadDocs(filepath.Join(c.fixturesDir(), "corpus.json"))
	if err != nil {
		return err
	}
	dir := filepath.Join(c.work, "docs")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	var lock []lockEntry
	cl := &http.Client{Timeout: 30 * time.Second}
	for _, d := range docs {
		path := filepath.Join(dir, d.ID+".json")
		var sd storedDoc
		if b, err := os.ReadFile(path); err == nil && json.Unmarshal(b, &sd) == nil && sd.Text != "" {
			lock = append(lock, entryOf(sd))
			continue
		}
		for attempt := 0; attempt < 6; attempt++ {
			sd, err = fetchOne(cl, d)
			if err == nil || !strings.Contains(err.Error(), "status 429") {
				break
			}
			time.Sleep(time.Duration(5*(attempt+1)) * time.Second)
		}
		if err != nil {
			return fmt.Errorf("%s (%s): %w", d.ID, d.Title, err)
		}
		b, _ := json.MarshalIndent(sd, "", " ")
		if err := os.WriteFile(path, b, 0o600); err != nil {
			return err
		}
		lock = append(lock, entryOf(sd))
		fmt.Printf("fetched %s %s (%d chars)\n", d.ID, d.Title, len([]rune(sd.Text)))
		time.Sleep(1500 * time.Millisecond)
	}
	if c.lock {
		b, _ := json.MarshalIndent(lock, "", " ")
		return os.WriteFile(filepath.Join(c.fixturesDir(), "corpus.lock.json"), append(b, '\n'), 0o600)
	}
	return nil
}

func entryOf(sd storedDoc) lockEntry {
	return lockEntry{ID: sd.ID, Lang: sd.Lang, Title: sd.Title, URL: sd.URL, RevID: sd.RevID,
		Chars: len([]rune(sd.Text)), SHA256: sd.SHA256, License: license}
}

func fetchOne(cl *http.Client, d xlang.Doc) (storedDoc, error) {
	q := url.Values{
		"action": {"query"}, "format": {"json"}, "formatversion": {"2"}, "redirects": {"1"},
		"prop": {"extracts|revisions"}, "rvprop": {"ids"}, "explaintext": {"1"},
		"exsectionformat": {"plain"}, "titles": {d.Title},
	}
	api := "https://" + d.Lang + ".wikipedia.org/w/api.php?" + q.Encode()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, api, nil)
	req.Header.Set("User-Agent", "xlang-eval/0.1 (retrieval measurement on public text)")
	resp, err := cl.Do(req)
	if err != nil {
		return storedDoc{}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return storedDoc{}, fmt.Errorf("status %d", resp.StatusCode)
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
	text := xlang.Truncate(cleanText(p.Extract))
	sum := sha256.Sum256([]byte(text))
	sd := storedDoc{Doc: d, URL: "https://" + d.Lang + ".wikipedia.org/wiki/" + url.PathEscape(strings.ReplaceAll(p.Title, " ", "_")),
		Text: text, SHA256: hex.EncodeToString(sum[:])}
	if len(p.Revisions) > 0 {
		sd.RevID = p.Revisions[0].RevID
	}
	return sd, nil
}

// cleanText drops section headings (the plain extract renders them as
// bare lines) and collapses blank runs.
func cleanText(s string) string {
	var out []string
	for _, ln := range strings.Split(s, "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" || (len([]rune(ln)) < 40 && !strings.ContainsAny(ln, ".!?")) && len(out) > 0 {
			continue
		}
		out = append(out, ln)
	}
	return strings.Join(out, "\n")
}

func validate(c config) error {
	docs, err := xlang.LoadDocs(filepath.Join(c.fixturesDir(), "corpus.json"))
	if err != nil {
		return err
	}
	qs, err := xlang.LoadQueries(filepath.Join(c.fixturesDir(), "queries.json"))
	if err != nil {
		return err
	}
	text := map[string]string{}
	for _, d := range docs {
		sd, err := loadDoc(c, d.ID)
		if err != nil {
			return err
		}
		text[d.ID] = sd.Text
	}
	errs := xlang.Validate(docs, qs, text)
	for _, e := range errs {
		fmt.Println(e)
	}
	if len(errs) > 0 {
		return fmt.Errorf("%d fixture errors", len(errs))
	}
	fmt.Printf("ok: %d docs, %d queries\n", len(docs), len(qs))
	return nil
}
