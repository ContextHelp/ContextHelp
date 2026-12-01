package consolidate_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// claimSpec is one claim of a test object: the quote is also the
// proposition, in lang, about the entity slugs.
type claimSpec struct {
	quote    string
	lang     string
	asOf     string
	entities []string
}

// world is a store holding entities, objects with claims, and links.
type world struct {
	t   *testing.T
	drv storage.StorageDriver
	ctx context.Context
}

func newWorld(t *testing.T) *world {
	t.Helper()
	return &world{t: t, drv: storageutil.NewTestDriver(t), ctx: context.Background()}
}

func (w *world) entity(slug, ns string, labels map[string]string) {
	w.t.Helper()
	require.NoError(w.t, w.drv.Entities().Upsert(w.ctx, &storage.Entity{Slug: slug, Title: firstLabel(labels), Namespace: ns, ContentStatus: storage.ContentStatusFull}))
	var ls []storage.EntityLabel
	for lang, label := range labels {
		l, ok := storage.NewEntityLabel(slug, lang, label, storage.LabelKindPref, "", time.Now())
		require.True(w.t, ok)
		ls = append(ls, l)
	}
	_, err := w.drv.Entities().AddLabels(w.ctx, ls)
	require.NoError(w.t, err)
}

func firstLabel(m map[string]string) string {
	for _, v := range m {
		return v
	}
	return ""
}

// object stores an object whose text is the claims' quotes, one per line.
func (w *world) object(id string, extra map[string]any, cs ...claimSpec) *storage.KnowledgeObject {
	w.t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	g := &storage.ObjectGraph{Stamped: true}
	var raw strings.Builder
	var targets []string
	for i, c := range cs {
		start := len([]rune(raw.String()))
		raw.WriteString(c.quote + "\n")
		nid := storage.NewNodeID(id, storage.NodeTypeClaim, i)
		sum := sha256.Sum256([]byte(entitylabel.Norm(c.quote)))
		meta := map[string]any{
			storage.ClaimMetaQuoteStart: start, storage.ClaimMetaQuoteEnd: start + len([]rune(c.quote)),
			storage.ClaimMetaLang: c.lang, storage.ClaimMetaKind: "fact",
			storage.ClaimMetaStableKey: hex.EncodeToString(sum[:8]),
		}
		if c.asOf != "" {
			meta[storage.ClaimMetaAsOf] = c.asOf
			meta[storage.ClaimMetaAsOfBasis] = storage.ClaimBasisExplicit
		}
		g.Nodes = append(g.Nodes, storage.GraphNode{ID: nid, NodeType: storage.NodeTypeClaim, Label: c.quote, Content: c.quote, Order: i, Metadata: meta})
		for _, e := range c.entities {
			g.Edges = append(g.Edges, storage.GraphEdge{ID: fmt.Sprintf("%s->%s", nid, e), FromID: nid, ToID: "ctxt://entity/" + e, EdgeType: storage.EdgeTypeReferences})
			targets = append(targets, e)
		}
	}
	md := map[string]any{"title": "doc " + id}
	for k, v := range extra {
		md[k] = v
	}
	o := &storage.KnowledgeObject{
		ID: id, Type: "note", Status: storage.ObjectStatusActive, RawContent: raw.String(), TextContent: raw.String(),
		ContentHash: "sha256:" + id, Graph: g, Metadata: md, CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(w.t, w.drv.Objects().Create(w.ctx, o))
	w.mention(id, targets...)
	got, err := w.drv.Objects().Get(w.ctx, id)
	require.NoError(w.t, err)
	return got
}

// plain stores an object with text and no claims, mentioning entities.
func (w *world) plain(id, text string, ents ...string) *storage.KnowledgeObject {
	w.t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	o := &storage.KnowledgeObject{
		ID: id, Type: "note", Status: storage.ObjectStatusActive, RawContent: text, TextContent: text,
		ContentHash: "sha256:" + id, Metadata: map[string]any{"title": "doc " + id}, CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(w.t, w.drv.Objects().Create(w.ctx, o))
	w.mention(id, ents...)
	return o
}

func (w *world) mention(objectID string, slugs ...string) {
	w.t.Helper()
	seen := map[string]bool{}
	for _, s := range slugs {
		if seen[s] {
			continue
		}
		seen[s] = true
		_, err := w.drv.Edges().CreateMissing(w.ctx, []*storage.Edge{{
			ID: "m-" + objectID + "-" + s, FromType: storage.EdgeEndpointObject, FromID: objectID,
			ToType: storage.EdgeEndpointEntity, ToID: "ctxt://entity/" + s, EdgeType: storage.EdgeTypeMentions, Weight: 1, CreatedAt: time.Now(),
		}})
		require.NoError(w.t, err)
	}
}

// link stores a claim link and its inverse where it has one.
func (w *world) link(typ, from, to string) {
	w.t.Helper()
	inverse := map[string]string{"supersedes": "superseded-by", "contradicts": "contradicted-by"}
	edges := []*storage.Edge{{ID: typ + "|" + from + "|" + to, FromType: "claim", FromID: from, ToType: "claim", ToID: to, EdgeType: typ, Weight: 1, CreatedAt: time.Now()}}
	if inv, ok := inverse[typ]; ok {
		edges = append(edges, &storage.Edge{ID: inv + "|" + to + "|" + from, FromType: "claim", FromID: to, ToType: "claim", ToID: from, EdgeType: inv, Weight: 1, CreatedAt: time.Now()})
	}
	require.NoError(w.t, w.drv.Edges().CreateAll(w.ctx, edges))
}

func claimID(object string, n int) string { return storage.NewNodeID(object, storage.NodeTypeClaim, n) }

// fill stores n objects that mention nothing, so that the entities under
// test are not hubs of a tiny corpus.
func (w *world) fill(n int) {
	w.t.Helper()
	for i := 0; i < n; i++ {
		w.plain(fmt.Sprintf("fill%02d", i), fmt.Sprintf("Filler note number %d about something else.", i))
	}
}
