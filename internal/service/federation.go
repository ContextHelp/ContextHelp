package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/ideacrafterslabs/ctxt/internal/embeddings/migrate"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// ErrFederationNothingStored marks a federation accept that failed
// before it stored anything: the plain set note of an incoming
// encrypted capture's page could not be sealed (SealPageNotesFor).
var ErrFederationNothingStored = errors.New("nothing was stored")

// ErrFederationNoteNotSealed marks a federation accept that stored the
// whole batch and then could not seal the plain set note a concurrent
// writer stored on an encrypted capture's page meanwhile. The batch
// stays stored; the same push sent again with the key seals the note
// (objects already stored are not stored twice).
var ErrFederationNoteNotSealed = errors.New("the batch was stored; a set note is not sealed")

// FederationAccept stores incoming pushed objects, edges, and entities,
// deduplicating by ContentHash on objects and slug-based UpsertThin on
// entities. Mirrors LocalPusher dedup logic: GetByContentHash → skip if
// exists, Create if not. An encrypted object is matched by id instead
// and stored with no content hash (the pusher's is keyed under its own
// hash key).
//
// The plain set note of the page of an incoming encrypted capture is
// sealed before anything is stored (SealPageNotesFor): without the key
// a page holding a plain note with text fails the accept with
// keys.ErrUnavailable and ErrFederationNothingStored, and nothing is
// stored, so no plain note lies beside the sealed content; the next
// push of the same objects, with the key, seals it. Once the batch is
// stored it seals again (finishAccept); that failing is
// ErrFederationNoteNotSealed.
//
// Returns count of newly created objects (skipped dupes not counted).
//
// entities are upserted thin so a 'full' record at the receiver
// is preserved (ADR-049 + EntityStore.UpsertThin), while mention edges
// (object→entity) gain valid targets.
func (s *Service) FederationAccept(
	ctx context.Context,
	objects []storage.KnowledgeObject,
	edges []storage.Edge,
	entities []storage.Entity,
) (int, error) {
	// A push carrying an authority record is refused whole, before
	// anything is written, a page note's seal included.
	if err := refuseAuthorityRecords(ctx, objects); err != nil {
		return 0, err
	}
	if err := s.SealPageNotesFor(ctx, objects); err != nil {
		return 0, fmt.Errorf("federation accept: %w: %w", ErrFederationNothingStored, err)
	}
	objs := s.Store(ctx).Objects()
	edgeStore := s.Store(ctx).Edges()
	entityStore := s.Store(ctx).Entities()

	// Before a name is stored: the store refuses the object of an erased
	// source only once it gets there.
	entities, err := storage.WithoutErasedNames(ctx, s.store.Tombstones(), objects, edges, entities)
	if err != nil {
		return 0, fmt.Errorf("federation accept: %w", err)
	}
	if err := upsertThinEntities(ctx, entityStore, entities); err != nil {
		return 0, err
	}

	created := 0
	// A push carries no vectors. Queued on a failed accept too: the resend
	// skips what this one stored.
	var arrived []storage.KnowledgeObject
	defer func() { migrate.QueueArrived(ctx, s.store, arrived) }()
	insertedEdges := make(map[string]bool)
	var dropErrs []error

	for i := range objects {
		// A peer's stance is never taken: the stance is the owner's of
		// each store, set here only by this store's owner.
		objects[i] = storage.WithoutOwnerPrivate(objects[i])
		obj := &objects[i]
		if obj.Encrypted {
			present, err := s.acceptSealed(ctx, objs, obj)
			if err != nil {
				dropErrs = append(dropErrs, err)
				continue
			}
			if present {
				continue
			}
		}
		if obj.ContentHash != "" {
			existing, _ := objs.GetByContentHash(ctx, obj.ContentHash, obj.ProfileID)
			if existing != nil {
				continue // dedup — already present
			}
		}
		// Pushed content arrives inline (the wire has no blob channel):
		// this instance's threshold decides what is externalized.
		row, err := s.storable(ctx, obj)
		if err != nil {
			return created, fmt.Errorf("federation accept: object %q: %w", obj.ID, err)
		}
		if err := objs.Create(ctx, row); err != nil {
			return created, fmt.Errorf("federation accept: create object %q: %w", obj.ID, err)
		}
		created++
		arrived = append(arrived, *row)
		if err := blob.Ensure(ctx, s.Store(ctx).Blobs(), row); err != nil {
			return created, fmt.Errorf("federation accept: object %q: %w", obj.ID, err)
		}

		if err := acceptEdges(ctx, edgeStore, edges, obj.ID, insertedEdges); err != nil {
			return created, err
		}
	}
	if err := storage.RestoreEntities(ctx, entityStore, entities); err != nil {
		return created, fmt.Errorf("federation accept: %w", err)
	}
	return created, s.finishAccept(ctx, objects, dropErrs)
}

// acceptEdges stores the pushed edges from or to object id that inserted
// does not hold yet, and adds them to it. An edge already stored is
// present, as an object is: a batch that failed part-way is sent again
// whole, and an object the first accept stored may hold an edge to one
// it skipped (pointing at it until the resend stores it), which the
// resend brings again with that object.
func acceptEdges(ctx context.Context, store storage.EdgeStore, edges []storage.Edge, id string, inserted map[string]bool) error {
	for i := range edges {
		e := &edges[i]
		if (e.FromID != id && e.ToID != id) || inserted[e.ID] {
			continue
		}
		if err := store.Create(ctx, e); err != nil && !errors.Is(err, storage.ErrAlreadyExists) {
			return fmt.Errorf("federation accept: create edge %q: %w", e.ID, err)
		}
		inserted[e.ID] = true
	}
	return nil
}

// finishAccept seals again, once the batch is stored, the plain set note
// a concurrent writer stored on the page of an encrypted capture in
// objects, and reports it with the objects the accept dropped (nil when
// neither). A seal failure alone is ErrFederationNoteNotSealed: every
// object was stored. With dropped objects the batch was not all stored,
// and the failure is reported with them, unmarked.
func (s *Service) finishAccept(ctx context.Context, objects []storage.KnowledgeObject, dropErrs []error) error {
	sealErr := s.SealPageNotesFor(ctx, objects)
	if len(dropErrs) > 0 {
		if sealErr != nil {
			dropErrs = append(dropErrs, sealErr)
		}
		return fmt.Errorf("federation accept: %w", errors.Join(dropErrs...))
	}
	if sealErr != nil {
		return fmt.Errorf("federation accept: %w: %w", ErrFederationNoteNotSealed, sealErr)
	}
	return nil
}

// acceptSealed prepares obj, a pushed encrypted object, and reports
// whether this store already holds it. Its content hash is keyed under
// the pushing instance's hash key, meaningless here: it is matched by id
// only and stored with no content hash. One already here drops the hash
// it was stored with (dropSealedHash). A failed lookup or drop is
// reported for obj alone: the caller goes on with the rest of the batch.
func (s *Service) acceptSealed(ctx context.Context, objs storage.ObjectStore, obj *storage.KnowledgeObject) (present bool, err error) {
	obj.ContentHash = ""
	existing, err := objs.Get(ctx, obj.ID)
	if errors.Is(err, storage.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("look up encrypted object %s: %w", obj.ID, err)
	}
	if existing == nil {
		return false, nil
	}
	return true, s.dropSealedHash(ctx, obj.ID)
}

// dropSealedHash blanks the content hash of the stored encrypted object
// id (storageutil.DropSealedHash): a peer's re-push of an encrypted
// object this store holds under the plain hash of its plaintext (pushed
// before such hashes were keyed) is what drops it. The row is read and
// written unscoped: the write is the blank alone, releases nothing, and
// a restricted peer's rendered copy is never written back.
func (s *Service) dropSealedHash(ctx context.Context, id string) error {
	row, err := s.store.Objects().Get(ctx, id)
	if err != nil {
		return fmt.Errorf("load encrypted object %s: %w", id, err)
	}
	return storageutil.DropSealedHash(ctx, s.store.Objects(), row)
}

// refuseAuthorityRecords refuses (ErrNotAuthority) a push carrying an
// object labelled as an access authority record: a peer never stores
// one, and the push is refused whole, before anything is written.
func refuseAuthorityRecords(ctx context.Context, objects []storage.KnowledgeObject) error {
	for i := range objects {
		if err := storage.RefuseAuthorityLabel(ctx,
			storage.LabelField{Name: "source", Value: objects[i].Source},
			storage.LabelField{Name: "source_key", Value: objects[i].SourceKey},
		); err != nil {
			return fmt.Errorf("federation accept: object %q: %w", objects[i].ID, err)
		}
	}
	return nil
}

// upsertThinEntities upserts each pushed entity thin, so a full record
// at the receiver is kept (EntityStore.UpsertThin); one without a slug
// is skipped.
func upsertThinEntities(ctx context.Context, store storage.EntityStore, entities []storage.Entity) error {
	for i := range entities {
		ent := &entities[i]
		if ent.Slug == "" {
			continue
		}
		if err := store.UpsertThin(ctx, ent); err != nil {
			return fmt.Errorf("federation accept: upsert entity %q: %w", ent.Slug, err)
		}
	}
	return nil
}
