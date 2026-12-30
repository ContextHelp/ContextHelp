package migrate

import (
	"context"
	"log/slog"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// QueueArrived queues objs, which another instance wrote into drv without
// their going through a pipeline here, to be embedded under every model a
// capture here would be. Vectors never travel between instances: the sender
// may use another model. The objects are stored whatever happens here, so a
// failure to queue is logged. An object whose vectors embed its current text
// already is skipped when the job runs. Raw captures, entity pages and
// encrypted objects are left out: the first two are not embedded where they
// are made, and nothing here holds the plaintext of the last.
func QueueArrived(ctx context.Context, drv storage.StorageDriver, objs []storage.KnowledgeObject) {
	var ids []string
	for i := range objs {
		if o := &objs[i]; o.Status != storage.ObjectStatusRaw && o.Type != "entity_page" && !o.Encrypted {
			ids = append(ids, o.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	ctx = context.WithoutCancel(ctx)
	reg, err := registry.ForDriver(drv)
	if err != nil {
		slog.Warn("embeddings: received objects not queued; `ctxt embeddings migrate` embeds them", "objects", len(ids), "err", err)
		return
	}
	models, err := reg.Populating(ctx, time.Now())
	if err != nil {
		slog.Warn("embeddings: received objects not queued; `ctxt embeddings migrate` embeds them", "objects", len(ids), "err", err)
		return
	}
	for _, m := range models {
		if err := enqueue(ctx, drv.Jobs(), Request{ModelID: m.ModelID, Objects: ids}, 0); err != nil {
			slog.Warn("embeddings: received objects not queued; `ctxt embeddings migrate` embeds them",
				"model_id", m.ModelID, "objects", len(ids), "err", err)
		}
	}
}
