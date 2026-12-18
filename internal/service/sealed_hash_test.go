package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/keys/hashkey"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const (
	sealedSource = "https://example.com/ledger"
	sealedText   = "the vendor agreed to a forty percent discount on renewal"
	// sealedBlobThreshold is the externalize threshold of the bigtext
	// pipeline: sealedText is over it.
	sealedBlobThreshold = 16
)

// sealedEnv is a service over drv whose encrypted submissions are sealed
// by kp, with a worker wired as dpkms serve wires it.
type sealedEnv struct {
	drv storage.StorageDriver
	kp  *keys.MemoryProvider
	svc *Service
}

func newSealedEnv(t *testing.T, drv storage.StorageDriver, cfg config.Config) *sealedEnv {
	t.Helper()
	kp, err := keys.NewMemory("k1")
	require.NoError(t, err)
	pipes := pipeline.DefaultRegistry()
	pipes.Upsert("regr", &pipeline.Pipeline{PipelineName: "regr", Steps: []pipeline.PipelineStep{rbTagger()}, Signature: rbSig, Entries: []string{"tagger@1"}})
	pipes.Upsert("bigtext", &pipeline.Pipeline{PipelineName: "bigtext", Steps: []pipeline.PipelineStep{steps.NewExternalizer(drv.Blobs(), sealedBlobThreshold)}})
	svc := NewWithOptions(drv, jobs.NewQueue(drv.Jobs()), pipes, search.NewEngine(drv), "", nil, []Option{WithKeyProvider(kp)}, cfg)
	return &sealedEnv{drv: drv, kp: kp, svc: svc}
}

// run works jobID until settled reports it settled (or 10 s pass) and
// returns it as stored then.
func (e *sealedEnv) run(t *testing.T, jobID string, settled func(*storage.Job) bool) *storage.Job {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool := jobs.NewWorkerPool(e.svc.Queue, e.svc.Pipes, e.drv, 1, nil, config.JobsConfig{
		PollInterval: 20 * time.Millisecond, StaleTimeout: 30 * time.Minute, MaxRetries: 3, MaxHops: 5,
	})
	pool.SetKeyProvider(e.kp, nil)
	pool.SetJobScope(e.svc.JobScope(asSystemCtx))
	go func() {
		for ctx.Err() == nil {
			if got, _ := e.svc.Queue.Get(ctx, jobID); got != nil && settled(got) {
				cancel()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	pool.Start(ctx)
	got, err := e.svc.Queue.Get(context.Background(), jobID)
	require.NoError(t, err)
	require.NotNil(t, got)
	return got
}

func jobDone(j *storage.Job) bool {
	return j.Status == storage.JobCompleted || j.Status == storage.JobFailed
}

// capture submits req as the owner's capture of sealedSource, settles
// its job if it enqueued one, and returns the object it settled on.
func (e *sealedEnv) capture(t *testing.T, req AnalyzeRequest) string {
	t.Helper()
	if req.Pipeline == "" {
		req.Pipeline = "regr"
	}
	req.Type, req.Source, req.SuppliedContent = "text", sealedSource, true
	res, err := e.svc.AnalyzeSubmission(ownerCtx(), req)
	require.NoError(t, err)
	if res.JobID == "" {
		require.NotEmpty(t, res.ObjectID)
		return res.ObjectID
	}
	return completed(t, e.run(t, res.JobID, jobDone))
}

func (e *sealedEnv) object(t *testing.T, id string) *storage.KnowledgeObject {
	t.Helper()
	obj, err := e.drv.Objects().Get(ownerCtx(), id)
	require.NoError(t, err)
	require.NotNil(t, obj)
	return obj
}

func (e *sealedEnv) hashKey(t *testing.T) []byte {
	t.Helper()
	key, err := hashkey.New(e.drv, e.kp).Key(context.Background())
	require.NoError(t, err)
	return key
}

// RunSealedContentHash pins what an encrypted object's content hash
// holds, on drv's backend: a keyed hash of its plaintext (HMAC under the
// instance's content hash key), never the plain hash a database reader
// could test guesses against. Encrypted duplicates in a profile still
// merge through it; an encrypted capture of a plaintext object's content
// never settles on that object (the request to encrypt is honored); a
// key that cannot be had fails the attempt, which is retried, with no
// plain hash stored in its place; text externalized before sealing is
// stored under no plain hash either.
func RunSealedContentHash(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	plain := storageutil.ContentHash(sealedText, sealedSource)

	t.Run("keyed hash stored, encrypted duplicates merge", func(t *testing.T) {
		e := newSealedEnv(t, newDriver(t), config.Config{})
		id := e.capture(t, AnalyzeRequest{Content: sealedText, Encrypt: true})
		obj := e.object(t, id)
		require.True(t, obj.Encrypted, "fixture: the object is encrypted")
		assert.NotEqual(t, plain, obj.ContentHash, "an encrypted object stores the plain hash of its plaintext")
		assert.Equal(t, storageutil.KeyedContentHash(e.hashKey(t), sealedText, sealedSource), obj.ContentHash,
			"an encrypted object's content hash is the keyed hash of its plaintext")

		again := e.capture(t, AnalyzeRequest{Content: "  The vendor agreed to a forty percent discount on renewal ", Encrypt: true})
		assert.Equal(t, id, again, "an encrypted duplicate in the profile merges")
		assert.Equal(t, 2, e.object(t, id).ReinforcementCount)
	})

	t.Run("encrypted capture never reinforces a plaintext object", func(t *testing.T) {
		e := newSealedEnv(t, newDriver(t), config.Config{})
		open := e.capture(t, AnalyzeRequest{Content: sealedText})
		sealed := e.capture(t, AnalyzeRequest{Content: sealedText, Encrypt: true})
		require.NotEqual(t, open, sealed, "the encrypted capture settled on the plaintext object")
		assert.True(t, e.object(t, sealed).Encrypted, "the encrypted capture's own object is sealed")
		assert.Equal(t, 1, e.object(t, open).ReinforcementCount, "the plaintext object was reinforced")
	})

	t.Run("encrypted capture is no duplicate to drop", func(t *testing.T) {
		e := newSealedEnv(t, newDriver(t), config.Config{Duplicates: config.DuplicatesConfig{Policy: "drop", CheckExact: true}})
		open := e.capture(t, AnalyzeRequest{Content: sealedText})
		sealed := e.capture(t, AnalyzeRequest{Content: sealedText, Encrypt: true})
		require.NotEqual(t, open, sealed, "the encrypted capture was dropped as a duplicate of the plaintext object")
		assert.True(t, e.object(t, sealed).Encrypted)
	})

	t.Run("no hash key: retried, no plain hash stored", func(t *testing.T) {
		e := newSealedEnv(t, newDriver(t), config.Config{})
		// The stored hash key is wrapped under a key the provider no
		// longer has: sealing works, the hash key cannot be opened.
		ks := e.drv.(storage.InstanceKeysProvider).InstanceKeys()
		now := time.Now().UTC()
		require.NoError(t, ks.Create(context.Background(), storage.InstanceKey{Name: hashkey.Name, KeyID: "retired", Wrapped: []byte("wrapped"), CreatedAt: now, UpdatedAt: now}))
		res, err := e.svc.AnalyzeSubmission(ownerCtx(), AnalyzeRequest{Content: sealedText, Encrypt: true, Type: "text", Pipeline: "regr", Source: sealedSource, SuppliedContent: true})
		require.NoError(t, err)
		require.NotEmpty(t, res.JobID)
		got := e.run(t, res.JobID, func(j *storage.Job) bool { return jobDone(j) || j.RetryCount > 0 })
		assert.NotEqual(t, storage.JobCompleted, got.Status, "the capture completed without its hash key")
		assert.Equal(t, storage.JobPending, got.Status, "the capture is retried")
		assert.Positive(t, got.RetryCount, "the capture is retried")
		objs, _, err := e.drv.Objects().List(ownerCtx(), storage.ObjectFilter{Status: storage.ObjectStatusAll})
		require.NoError(t, err)
		for _, o := range objs {
			assert.NotEqual(t, plain, o.ContentHash, "object %s stored under the plain hash", o.ID)
		}
		assert.Empty(t, objs, "an object was stored without its hash key")
	})

	t.Run("externalized text stored under no plain hash", func(t *testing.T) {
		e := newSealedEnv(t, newDriver(t), config.Config{})
		id := e.capture(t, AnalyzeRequest{Content: sealedText, Encrypt: true, Pipeline: "bigtext"})
		obj := e.object(t, id)
		require.True(t, obj.Encrypted, "fixture: the object is encrypted")
		blobKey, _ := obj.Metadata[blob.MetaBlobKey].(string)
		require.NotEmpty(t, blobKey, "fixture: the content was externalized")
		assert.NotEqual(t, plain, blobKey, "the blob key is the plain hash of the plaintext")
		assert.False(t, strings.Contains(obj.RawContent, plain), "raw_content names the plain hash")
		has, err := e.drv.Blobs().Exists(context.Background(), plain)
		require.NoError(t, err)
		assert.False(t, has, "a blob is stored under the plain hash of the plaintext")
		assert.NotEqual(t, plain, obj.ContentHash)
	})
}

func TestSealedContentHash_SQLite(t *testing.T) {
	RunSealedContentHash(t, storageutil.NewTestDriver)
}

// sealedRaw is an encrypted raw capture of sealedText from sealedSource.
func sealedRaw() AnalyzeRequest {
	return AnalyzeRequest{Content: sealedText, Encrypt: true, Raw: true, Type: "text", Source: sealedSource, SuppliedContent: true}
}

// rawCapture stores req as a raw capture under ctx and returns its
// object.
func (e *sealedEnv) rawCapture(ctx context.Context, t *testing.T, req AnalyzeRequest) string {
	t.Helper()
	res, err := e.svc.AnalyzeSubmission(ctx, req)
	require.NoError(t, err)
	require.NotEmpty(t, res.ObjectID)
	return res.ObjectID
}

// RunSealedRawContentHash pins the content hash of an encrypted raw
// capture (stored at once, no job) on drv's backend, as
// RunSealedContentHash pins a job's: the keyed hash of its plaintext,
// never the plain one; no key fails the request with nothing stored. A
// hash another object holds is not taken, so neither a plaintext twin,
// an encrypted twin nor an object the caller cannot see makes the
// capture fail, and a hidden one is not named: past it the capture takes
// the next hash of the held chain.
func RunSealedRawContentHash(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	plain := storageutil.ContentHash(sealedText, sealedSource)

	t.Run("keyed hash stored", func(t *testing.T) {
		e := newSealedEnv(t, newDriver(t), config.Config{})
		obj := e.object(t, e.rawCapture(ownerCtx(), t, sealedRaw()))
		require.True(t, obj.Encrypted, "fixture: the object is encrypted")
		assert.NotEqual(t, plain, obj.ContentHash, "an encrypted raw capture stores the plain hash of its plaintext")
		assert.Equal(t, storageutil.KeyedContentHash(e.hashKey(t), sealedText, sealedSource), obj.ContentHash)
	})

	t.Run("no hash key: refused, nothing stored", func(t *testing.T) {
		e := newSealedEnv(t, newDriver(t), config.Config{})
		ks := e.drv.(storage.InstanceKeysProvider).InstanceKeys()
		now := time.Now().UTC()
		require.NoError(t, ks.Create(context.Background(), storage.InstanceKey{Name: hashkey.Name, KeyID: "retired", Wrapped: []byte("wrapped"), CreatedAt: now, UpdatedAt: now}))
		_, err := e.svc.AnalyzeSubmission(ownerCtx(), sealedRaw())
		require.Error(t, err, "the raw capture was stored without its hash key")
		objs, _, err := e.drv.Objects().List(ownerCtx(), storage.ObjectFilter{Status: storage.ObjectStatusAll})
		require.NoError(t, err)
		assert.Empty(t, objs, "an object was stored without its hash key")
	})

	t.Run("plaintext twin", func(t *testing.T) {
		e := newSealedEnv(t, newDriver(t), config.Config{})
		openReq := sealedRaw()
		openReq.Encrypt = false
		open := e.rawCapture(ownerCtx(), t, openReq)
		sealed := e.rawCapture(ownerCtx(), t, sealedRaw())
		require.NotEqual(t, open, sealed)
		assert.Equal(t, plain, e.object(t, open).ContentHash)
		got := e.object(t, sealed)
		assert.True(t, got.Encrypted)
		assert.Equal(t, storageutil.KeyedContentHash(e.hashKey(t), sealedText, sealedSource), got.ContentHash)
	})

	t.Run("encrypted twin", func(t *testing.T) {
		e := newSealedEnv(t, newDriver(t), config.Config{})
		first := e.rawCapture(ownerCtx(), t, sealedRaw())
		second := e.rawCapture(ownerCtx(), t, sealedRaw())
		require.NotEqual(t, first, second)
		assert.Equal(t, storageutil.KeyedContentHash(e.hashKey(t), sealedText, sealedSource), e.object(t, first).ContentHash)
		got := e.object(t, second)
		assert.True(t, got.Encrypted)
		assert.NotEqual(t, plain, got.ContentHash)
		assert.Empty(t, got.ContentHash, "a hash the twin holds is not taken")
		assert.Equal(t, first, got.Metadata[metaDuplicateOf], "the visible twin is recorded")
	})

	t.Run("hidden holder", func(t *testing.T) {
		e := newSealedEnv(t, newDriver(t), config.Config{})
		const writer = "prn_sealed_writer"
		sharingtest.EnsurePrincipal(t, e.drv, writer, storage.PrincipalKindPerson, authn.RoleWriter)
		sharingtest.Grant(t, e.drv, sharing.Policy{Name: "sealed-text", Data: "type==text", Fields: map[string][]string{"text": {sharing.FieldAll}}}, writer)
		v, err := sharing.CompileFor(context.Background(), e.drv.Sharing(), writer, "", time.Now())
		require.NoError(t, err)
		ctx := sharing.WithViewer(context.Background(), v)
		now := time.Now().UTC()
		keyed := storageutil.KeyedContentHash(e.hashKey(t), sealedText, sealedSource)
		require.NoError(t, e.drv.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
			ID: "sealed-hidden", Type: "contact", RawContent: "sealed", ContentHash: keyed, Encrypted: true,
			Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
		}))
		before := e.object(t, "sealed-hidden")

		id := e.rawCapture(ctx, t, sealedRaw())
		require.NotEqual(t, "sealed-hidden", id)
		got := e.object(t, id)
		assert.True(t, got.Encrypted)
		assert.Equal(t, storageutil.HeldContentHash(keyed), got.ContentHash, "a hash the hidden object holds is taken, or the held chain not followed")
		assert.NotContains(t, got.Metadata, metaDuplicateOf, "the hidden object is named")
		after := e.object(t, "sealed-hidden")
		assert.Equal(t, before.ChangeSeq, after.ChangeSeq, "the hidden object was written")
	})
}

func TestSealedRawContentHash_SQLite(t *testing.T) {
	RunSealedRawContentHash(t, storageutil.NewTestDriver)
}
