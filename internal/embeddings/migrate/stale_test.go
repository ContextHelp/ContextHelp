package migrate_test

import (
	"context"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/embeddings/embeddingtest"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/migrate"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func (e *stubEnv) edit(t *testing.T, id string, change func(*storage.KnowledgeObject)) {
	t.Helper()
	ctx := context.Background()
	obj, err := e.drv.Objects().Get(ctx, id)
	if err != nil {
		t.Error(err)
		return
	}
	change(obj)
	if err := e.drv.Objects().Update(ctx, obj); err != nil {
		t.Error(err)
	}
}

func setText(text string) func(*storage.KnowledgeObject) {
	return func(o *storage.KnowledgeObject) { o.RawContent, o.TextContent = text, text }
}

// card stores an object of two sections, the second one classed when
// classed.
func (e *stubEnv) card(t *testing.T, classed bool) {
	t.Helper()
	now := time.Now()
	obj := &storage.KnowledgeObject{ID: "card", Type: "note", RawContent: "card", CreatedAt: now, UpdatedAt: now,
		Graph: &storage.ObjectGraph{Nodes: []storage.GraphNode{
			{ID: "card/section/0", NodeType: storage.NodeTypeSection, Content: "Sarah leads ops"},
			{ID: "card/section/1", NodeType: storage.NodeTypeSection, Content: "kids Leo and Mia"},
		}}}
	if classed {
		classSecond(obj)
	}
	if err := e.drv.Objects().Create(context.Background(), obj); err != nil {
		t.Fatal(err)
	}
}

func classSecond(o *storage.KnowledgeObject) {
	storage.SetNodeClasses(&o.Graph.Nodes[1], []string{"personal"})
}

func (e *stubEnv) texts(t *testing.T, id string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, v := range e.rows(t, id) {
		out[v.EffectiveVariant()] = v.Text
	}
	return out
}

// Rows of an earlier text, left because storing the new ones failed, are
// replaced by the repair.
func TestRepair_StaleRowsAreNotDone(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		e.object(t, "obj-1", "old numbat")
		if _, err := e.runner().Run(context.Background(), "job", migrate.Request{ModelID: stubID}); err != nil {
			t.Fatal(err)
		}
		e.edit(t, "obj-1", setText("new quokka"))
		e.queue(t, "obj-1")
		e.runDue(t, e.repairer())
		if got := e.texts(t, "obj-1")[storage.EmbeddingVariantRaw]; got != "new quokka" {
			t.Fatalf("raw row embeds %q, want the new text", got)
		}
	})
}

// An object left without text keeps no vector of the one it had.
func TestRepair_RowsOfAnEmptiedObjectAreDropped(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		e.object(t, "obj-1", "numbat")
		if _, err := e.runner().Run(context.Background(), "job", migrate.Request{ModelID: stubID}); err != nil {
			t.Fatal(err)
		}
		e.edit(t, "obj-1", setText(""))
		e.queue(t, "obj-1")
		e.runDue(t, e.repairer())
		if got := e.texts(t, "obj-1"); len(got) != 0 {
			t.Fatalf("rows %v, want none", got)
		}
		requireWaiting(t, drv, 0)
	})
}

// A masked row that no longer applies is replaced too.
func TestRepair_MaskedRowThatNoLongerAppliesIsDropped(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		e.card(t, true)
		r := e.repairer()
		r.Masked = true
		e.queue(t, "card")
		e.runDue(t, r)
		if len(e.rows(t, "card")) != 2 {
			t.Fatalf("rows %v, want raw and masked", e.texts(t, "card"))
		}
		e.edit(t, "card", func(o *storage.KnowledgeObject) { storage.SetNodeClasses(&o.Graph.Nodes[1], nil) })
		e.queue(t, "card")
		e.runDue(t, r)
		if got := e.texts(t, "card"); len(got) != 1 || got[storage.EmbeddingVariantRaw] == "" {
			t.Fatalf("rows %v, want the raw one alone", got)
		}
	})
}

// An object encrypted since it was queued keeps the vectors it has.
func TestRepair_EncryptedSinceIsLeft(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		e.object(t, "obj-1", "numbat")
		if _, err := e.runner().Run(context.Background(), "job", migrate.Request{ModelID: stubID}); err != nil {
			t.Fatal(err)
		}
		e.edit(t, "obj-1", func(o *storage.KnowledgeObject) {
			setText("sealed envelope")(o)
			o.Encrypted = true
		})
		e.queue(t, "obj-1")
		e.runDue(t, e.repairer())
		if got := e.texts(t, "obj-1")[storage.EmbeddingVariantRaw]; got != "numbat" {
			t.Fatalf("raw row embeds %q, want the plaintext one kept", got)
		}
		requireWaiting(t, drv, 0)
	})
}

// A write landing during the model call leaves no vector of what the
// object no longer holds: the object counts as failed, to be tried again.
func TestEmbed_ObjectChangedDuringTheCall(t *testing.T) {
	for name, c := range map[string]struct {
		classed bool
		during  func(*testing.T, *stubEnv)
		deleted bool
	}{
		"edited": {during: func(t *testing.T, e *stubEnv) { e.edit(t, "card", setText("new body")); e.edit(t, "card", dropGraph) }},
		"masked": {classed: false, during: func(t *testing.T, e *stubEnv) { e.edit(t, "card", classSecond) }},
		"deleted": {deleted: true, during: func(t *testing.T, e *stubEnv) {
			if err := e.drv.Objects().Delete(context.Background(), "card"); err != nil {
				t.Error(err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
				e := newStubEnv(t, drv)
				e.card(t, c.classed)
				r := e.repairer()
				r.Masked = true
				e.queue(t, "card")
				done := false
				e.stub.AnswerBy(func(string) string {
					// The raw text of an unclassed card is also what the
					// masked variant would be, so there is one call.
					if !done {
						done = true
						c.during(t, e)
					}
					return embeddingtest.AnswerVector
				})
				e.runDue(t, r)
				if name == "masked" {
					// The raw text is unchanged: its vector stands.
					if len(e.rows(t, "card")) != 1 {
						t.Fatalf("rows %v, want the raw one", e.texts(t, "card"))
					}
					return
				}
				if got := e.texts(t, "card"); len(got) != 0 {
					t.Fatalf("rows %v left of a text the object no longer holds", got)
				}
				if c.deleted {
					return
				}
				requireWaiting(t, drv, 1)
				e.runDue(t, r)
				if got := e.texts(t, "card")[storage.EmbeddingVariantRaw]; got != "new body" {
					t.Fatalf("raw row embeds %q, want the new body", got)
				}
			})
		})
	}
}

func dropGraph(o *storage.KnowledgeObject) { o.Graph = nil }

// A part classed while the masked text was being embedded leaves no vector
// of the text that is now masked. An operator's migration counts the
// object as failed.
func TestEmbed_MaskedTextChangedDuringTheCall(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		e.card(t, true)
		r := e.repairer()
		r.Masked = true
		e.queue(t, "card")
		calls := 0
		e.stub.AnswerBy(func(string) string {
			if calls++; calls == 2 {
				e.edit(t, "card", func(o *storage.KnowledgeObject) {
					storage.SetNodeClasses(&o.Graph.Nodes[0], []string{"personal"})
				})
			}
			return embeddingtest.AnswerVector
		})
		e.runDue(t, r)
		if got := e.texts(t, "card"); len(got) != 0 {
			t.Fatalf("rows %v, want none", got)
		}
		requireWaiting(t, drv, 1)
	})
}

func TestRun_ObjectChangedDuringTheCallIsAFailure(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		e.object(t, "obj-1", "numbat")
		e.stub.AnswerBy(func(string) string {
			e.edit(t, "obj-1", setText("quokka"))
			return embeddingtest.AnswerVector
		})
		res, err := e.runner().Run(context.Background(), "job", migrate.Request{ModelID: stubID})
		if err != nil {
			t.Fatal(err)
		}
		if res.Embedded != 0 || res.Failed != 1 || len(e.rows(t, "obj-1")) != 0 {
			t.Fatalf("embedded %d failed %d rows %d, want 0, 1 and 0", res.Embedded, res.Failed, len(e.rows(t, "obj-1")))
		}
	})
}
