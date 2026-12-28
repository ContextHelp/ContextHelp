package servicetest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// writeAfterList runs write once, after the sweep has listed the expired
// objects and before it acts on them.
type writeAfterList struct {
	storage.StorageDriver
	write func()
	done  bool
}

func (d *writeAfterList) Objects() storage.ObjectStore {
	return writeAfterListObjects{ObjectStore: d.StorageDriver.Objects(), d: d}
}

type writeAfterListObjects struct {
	storage.ObjectStore
	d *writeAfterList
}

func (o writeAfterListObjects) ListExpired(ctx context.Context, now time.Time, after storage.ExpiryCursor, limit int) ([]*storage.KnowledgeObject, error) {
	objs, err := o.ObjectStore.ListExpired(ctx, now, after, limit)
	if err == nil && !o.d.done {
		o.d.done = true
		o.d.write()
	}
	return objs, err
}

// RunExpiryRaces writes to an expired object while a sweep holds it in
// its page, on drv: the sweep leaves the object as written, deletes no
// blob, records nothing, and takes it up again later.
func RunExpiryRaces(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	const body = "Call bob@example.com about the architecture review, then file the notes."
	const newBody = "A new body for dan@example.com, saved while the sweep was running."
	cfg := config.Config{}
	cfg.Storage.Blob.Threshold = 32
	writer := service.New(drv, nil, nil, nil, "", nil, cfg)

	get := func(t *testing.T, id string) *storage.KnowledgeObject {
		t.Helper()
		o, err := drv.Objects().Get(ctx, id)
		require.NoError(t, err)
		return o
	}
	edits := map[string]func(t *testing.T, id string){
		"note and tags added": func(t *testing.T, id string) {
			o := get(t, id)
			o.InboxNote, o.Tags = "keep this", []storage.Tag{{Label: "kept"}}
			require.NoError(t, drv.Objects().Update(ctx, o))
		},
		"expiry cleared": func(t *testing.T, id string) {
			require.NoError(t, drv.Objects().ClearExpiry(ctx, id))
		},
		"expiry extended": func(t *testing.T, id string) {
			o := get(t, id)
			require.NoError(t, drv.Objects().SetExpiry(ctx, id, time.Now().Add(24*time.Hour), o.ExpiryScope))
		},
		"new body": func(t *testing.T, id string) {
			o, err := writer.GetObject(ctx, id)
			require.NoError(t, err)
			o.RawContent, o.TextContent = newBody, ""
			require.NoError(t, writer.UpdateObject(ctx, o))
		},
	}
	n := 0
	for kind, scope := range map[string]string{"whole": "", "selective": "emails"} {
		for name, edit := range edits {
			n++
			id := "race-" + kind + "-" + strings.ReplaceAll(name, " ", "-")
			t.Run(kind+"/"+name, func(t *testing.T) {
				now := time.Now().UTC().Truncate(time.Second)
				require.NoError(t, drv.Objects().Create(ctx, &storage.KnowledgeObject{ID: id, Type: "note",
					Status: storage.ObjectStatusActive, RawContent: "seed", CreatedAt: now, UpdatedAt: now}))
				t.Cleanup(func() { _ = drv.Objects().Delete(ctx, id) })
				o := get(t, id)
				o.RawContent, o.TextContent = body, ""
				require.NoError(t, writer.UpdateObject(ctx, o))
				require.NoError(t, drv.Objects().SetExpiry(ctx, id, now.Add(-time.Minute), scope))
				old, ok := get(t, id).ContentRef(get(t, id).RawContent)
				require.True(t, ok, "not externalized")

				var written *storage.KnowledgeObject
				racing := &writeAfterList{StorageDriver: drv, write: func() {
					edit(t, id)
					written = get(t, id)
				}}
				svc := service.New(racing, nil, nil, nil, "", nil, cfg)
				svc.AllowPartialExpiry()
				res, err := svc.SweepExpired(ctx, now, 100)
				require.NoError(t, err)
				assert.Equal(t, 1, res.Changed)
				assert.Zero(t, res.Errors)
				assert.Empty(t, res.DeletedIDs)
				assert.Empty(t, res.RedactedIDs)

				got := get(t, id)
				assert.Equal(t, written.RawContent, got.RawContent)
				assert.Equal(t, written.InboxNote, got.InboxNote)
				assert.Equal(t, written.Tags, got.Tags)
				assert.Equal(t, written.ExpiresAt, got.ExpiresAt)
				assert.NotContains(t, got.Metadata, storage.ExpiryRedactedAtMeta)
				have, err := drv.Blobs().Exists(ctx, old)
				require.NoError(t, err)
				assert.True(t, have, "a blob was released")
				for _, event := range []string{"object.expired", "object.expiry_redacted"} {
					entries, _, err := drv.AuditLog().List(ctx, storage.AuditFilter{ObjectID: id, EventType: event})
					require.NoError(t, err)
					assert.Empty(t, entries, event)
				}

				// Still due, the next sweep takes it.
				svc = service.New(drv, nil, nil, nil, "", nil, cfg)
				svc.AllowPartialExpiry()
				res, err = svc.SweepExpired(ctx, now, 100)
				require.NoError(t, err)
				due := written.ExpiresAt != nil && !written.ExpiresAt.After(now)
				assert.Equal(t, due, len(res.DeletedIDs)+len(res.RedactedIDs) == 1, "next sweep: %+v", res)
			})
		}
	}
}
