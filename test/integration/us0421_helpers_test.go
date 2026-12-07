package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	gohttp "net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/compose"
	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/mcp"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/representation"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	httpserver "github.com/ideacrafterslabs/ctxt/internal/server/http"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/sqlite"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

type us0421Env struct {
	URL    string
	svc    *service.Service
	driver storage.StorageDriver
	writer *us0421Writer
	server *httptest.Server
}

type us0421Models struct {
	w compose.Generator
}

func (m us0421Models) ComposeModel(context.Context) service.ComposeModel {
	if m.w == nil {
		return service.ComposeModel{Why: "no language model is configured"}
	}
	return service.ComposeModel{
		LLM:    m.w,
		Name:   "ollama/test-local",
		Local:  true,
		Scheme: "ollama",
		Model:  "test-local",
	}
}

type us0421Writer struct {
	calls atomic.Int32
	fn    func(prompt string) string
}

var numberedStmtLineRe = regexp.MustCompile(`^\[(\d+)\]\s+(.*)$`)

func (w *us0421Writer) Generate(_ context.Context, prompt string) (string, error) {
	w.calls.Add(1)
	if w.fn != nil {
		return w.fn(prompt), nil
	}
	if strings.Contains(prompt, "Compare only numbered statements about the same thing") {
		return "[]", nil
	}
	if strings.Contains(prompt, "Write the lead:") {
		return `[{"section":"lead","statement":"The episodes describe grounded timing protocols backed by verbatim quotes.","ids":[1]}]`, nil
	}
	section := "Protocol"
	if strings.Contains(prompt, "Document: answer -") {
		section = "answer"
	} else if strings.Contains(prompt, "Document: faq -") {
		section = "What does the protocol recommend?"
	}
	var items []map[string]any
	inList := false
	for _, line := range strings.Split(prompt, "\n") {
		if line == "Numbered statements:" {
			inList = true
			continue
		}
		if inList && strings.HasPrefix(line, "Rules:") {
			break
		}
		if !inList {
			continue
		}
		m := numberedStmtLineRe.FindStringSubmatch(strings.TrimSpace(line))
		if len(m) != 3 {
			continue
		}
		n, err := strconv.Atoi(m[1])
		if err != nil {
			continue
		}
		text := strings.TrimSpace(m[2])
		if strings.HasPrefix(text, "(") {
			if idx := strings.Index(text, ") "); idx > 0 {
				text = strings.TrimSpace(text[idx+2:])
			}
		}
		items = append(items, map[string]any{
			"section":   section,
			"statement": text,
			"ids":       []int{n},
		})
	}
	if len(items) == 0 {
		return "[]", nil
	}
	b, err := json.Marshal(items)
	if err != nil {
		return "[]", err
	}
	return string(b), nil
}

func startUS0421Env(t *testing.T, customFn func(prompt string) string) *us0421Env {
	t.Helper()
	driver := storageutil.NewTestDriver(t)
	queue := jobs.NewQueue(driver.Jobs())
	pipes := builtins.Registry()
	engine := search.NewEngine(driver)
	w := &us0421Writer{fn: customFn}
	svc := service.NewWithOptions(driver, queue, pipes, engine, "", nil, []service.Option{service.WithComposeModels(us0421Models{w: w})})
	srv := httptest.NewServer(httpserver.NewRouter(svc, false, nil))
	t.Cleanup(srv.Close)
	return &us0421Env{
		URL:    srv.URL,
		svc:    svc,
		driver: driver,
		writer: w,
		server: srv,
	}
}

func (e *us0421Env) rebuildFTS(t *testing.T) {
	t.Helper()
	d, ok := e.driver.(*sqlite.Driver)
	require.True(t, ok)
	_, err := d.DB().ExecContext(ownerCtx(), "INSERT INTO objects_fts(objects_fts) VALUES('rebuild')")
	require.NoError(t, err)
}

func (e *us0421Env) seedEntity(t *testing.T, slug, ns string, labels map[string]string) {
	t.Helper()
	ctx := ownerCtx()
	first := slug
	for _, v := range labels {
		first = v
		break
	}
	require.NoError(t, e.driver.Entities().Upsert(ctx, &storage.Entity{
		Slug:          slug,
		Title:         first,
		Namespace:     ns,
		ContentStatus: storage.ContentStatusFull,
	}))
	var ls []storage.EntityLabel
	for lang, label := range labels {
		l, ok := storage.NewEntityLabel(slug, lang, label, storage.LabelKindPref, "", time.Now())
		require.True(t, ok)
		ls = append(ls, l)
	}
	_, err := e.driver.Entities().AddLabels(ctx, ls)
	require.NoError(t, err)
}

type us0421Segment struct {
	Text          string
	StartMS       int64
	EndMS         int64
	ClaimProp     string
	ClaimEntities []string
	Lang          string
}

func (e *us0421Env) seedEpisode(t *testing.T, id, title, docLang string, segs []us0421Segment) *storage.KnowledgeObject {
	t.Helper()
	ctx := ownerCtx()
	now := nowTrunc()

	var b strings.Builder
	spans := make([]map[string]any, 0, len(segs))
	type builtSeg struct {
		us0421Segment
		sr, er int
	}
	built := make([]builtSeg, 0, len(segs))
	runePos := 0
	for i, seg := range segs {
		if i > 0 {
			b.WriteByte('\n')
			runePos++
		}
		sr := runePos
		n := utf8.RuneCountInString(seg.Text)
		b.WriteString(seg.Text)
		runePos += n
		built = append(built, builtSeg{us0421Segment: seg, sr: sr, er: runePos})
		spans = append(spans, map[string]any{
			"start_rune": sr,
			"end_rune":   runePos,
			"start_ms":   seg.StartMS,
			"end_ms":     seg.EndMS,
		})
	}
	fullText := b.String()

	obj := &storage.KnowledgeObject{
		ID:          id,
		Type:        "url",
		Status:      storage.ObjectStatusActive,
		RawContent:  fullText,
		TextContent: fullText,
		ContentHash: "sha256:" + id,
		Metadata: map[string]any{
			"title":               title,
			"doc_language":        docLang,
			"transcript_segments": spans,
		},
		Graph:     &storage.ObjectGraph{Stamped: true},
		CreatedAt: now,
		UpdatedAt: now,
	}

	mentioned := map[string]bool{}
	claimOrd := 0
	for i, seg := range built {
		_, err := representation.Emit(obj, representation.Spec{
			Kind:    representation.Transcript,
			Label:   fmt.Sprintf("Segment %d", i+1),
			Content: seg.Text,
			Anchor:  representation.Anchor{}.WithSpan(seg.StartMS, seg.EndMS),
			Extra: map[string]any{
				"start_rune": seg.sr,
				"end_rune":   seg.er,
			},
		})
		require.NoError(t, err)
		if seg.ClaimProp == "" {
			continue
		}
		lang := seg.Lang
		if lang == "" {
			lang = docLang
		}
		cid := storage.NewNodeID(id, storage.NodeTypeClaim, claimOrd)
		claimOrd++
		sum := sha256.Sum256([]byte(entitylabel.Norm(seg.Text)))
		obj.Graph.Nodes = append(obj.Graph.Nodes, storage.GraphNode{
			ID:       cid,
			NodeType: storage.NodeTypeClaim,
			Label:    seg.ClaimProp,
			Content:  seg.Text,
			Order:    claimOrd - 1,
			Metadata: map[string]any{
				storage.ClaimMetaQuoteStart: seg.sr,
				storage.ClaimMetaQuoteEnd:   seg.er,
				storage.ClaimMetaLang:       lang,
				storage.ClaimMetaKind:       storage.ClaimKindFact,
				storage.ClaimMetaStableKey:  hex.EncodeToString(sum[:8]),
			},
		})
		for _, slug := range seg.ClaimEntities {
			mentioned[slug] = true
			obj.Graph.Edges = append(obj.Graph.Edges, storage.GraphEdge{
				ID:       fmt.Sprintf("%s->%s", cid, slug),
				FromID:   cid,
				ToID:     "ctxt://entity/" + slug,
				EdgeType: storage.EdgeTypeReferences,
			})
		}
	}

	require.NoError(t, e.driver.Objects().Create(ctx, obj))
	for slug := range mentioned {
		_, err := e.driver.Edges().CreateMissing(ctx, []*storage.Edge{{
			ID:        "m-" + id + "-" + slug,
			FromType:  storage.EdgeEndpointObject,
			FromID:    id,
			ToType:    storage.EdgeEndpointEntity,
			ToID:      "ctxt://entity/" + slug,
			EdgeType:  storage.EdgeTypeMentions,
			Weight:    1,
			CreatedAt: now,
		}})
		require.NoError(t, err)
	}
	got, err := e.driver.Objects().Get(ctx, id)
	require.NoError(t, err)
	return got
}

func (e *us0421Env) seedCollection(t *testing.T, id, kind, name string, objIDs ...string) *storage.Collection {
	t.Helper()
	ctx := ownerCtx()
	col := &storage.Collection{
		ID:     id,
		Kind:   kind,
		Name:   name,
		Medium: storage.MediumPodcast,
	}
	if kind == storage.CollectionKindFeed {
		now := nowTrunc()
		feedID := "feed-" + id
		require.NoError(t, e.driver.Feeds().Create(ctx, &storage.Feed{
			ID:        feedID,
			URL:       "https://example.invalid/" + id + ".rss",
			Format:    "rss",
			Title:     name,
			Status:    "active",
			CreatedAt: now,
			UpdatedAt: now,
		}))
		col.FeedID = feedID
	}
	require.NoError(t, e.driver.Collections().Create(ctx, col))
	for i, oid := range objIDs {
		_, err := e.driver.Collections().AddItem(ctx, &storage.CollectionItem{
			CollectionID: col.ID,
			ObjectID:     oid,
			ItemKey:      oid,
			Home:         kind == storage.CollectionKindFeed,
			Position:     i + 1,
		})
		require.NoError(t, err)
	}
	return col
}

func doUS0421JSON(t *testing.T, method, target string, payload any) (*gohttp.Response, []byte) {
	t.Helper()
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		require.NoError(t, err)
		body = bytes.NewReader(b)
	}
	req, err := gohttp.NewRequest(method, target, body)
	require.NoError(t, err)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := gohttp.DefaultClient.Do(req)
	require.NoError(t, err)
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	_ = resp.Body.Close()
	return resp, raw
}

func callUS0421MCP(t *testing.T, baseURL, tool string, args map[string]any) (string, *mcp.JSONRPCError) {
	t.Helper()
	resp, raw := doUS0421JSON(t, gohttp.MethodPost, baseURL+"/api/v1/mcp/", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      tool,
			"arguments": args,
		},
	})
	require.Equal(t, gohttp.StatusOK, resp.StatusCode, string(raw))
	var rpc struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
		Error *mcp.JSONRPCError `json:"error"`
	}
	require.NoError(t, json.Unmarshal(raw, &rpc))
	if rpc.Error != nil {
		return "", rpc.Error
	}
	require.NotEmpty(t, rpc.Result.Content)
	return rpc.Result.Content[0].Text, nil
}
