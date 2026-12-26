// Package postgres is the PostgreSQL storage.StorageDriver, with pgvector
// for embeddings.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/lib/pq"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

type Driver struct {
	db            *sql.DB
	connStr       string
	readOnly      bool // NewReadOnly: Init refuses to migrate
	caps          *pgCaps
	objects       *ObjectStore
	entities      *EntityStore
	edges         *EdgeStore
	jobs          *JobStore
	pipelines     *PipelineStore
	steps         *StepStore
	registries    *RegistryStore
	reminders     *ReminderStore
	feeds         *FeedStore
	feedItems     *FeedItemStore
	batches       *BatchStore
	detectors     *DetectorStore
	blobs         storage.BlobStore
	proximity     *ProximityStore
	watches       *WatchStore
	aliases       *AliasStore
	auditLog      *AuditStore
	attachments   *AttachmentStore
	resurfacing   *ResurfacingQueueStore
	entitlements  *EntitlementStore
	metering      *MeteringStore
	savedSearches *SavedSearchStore
	searchHistory *SearchHistoryStore
	enc           EncryptionConfig
}

// ErrNoBlobStore is returned by New when it is given no blob store.
// Content above storage.blob.threshold is written to that store, so a
// driver without one would lose it.
var ErrNoBlobStore = errors.New("postgres: blob store is required")

// New creates a Postgres driver for connStr. blobs is where externalized
// content lives: build it with blob.New from storage.blob, or open both
// through storageutil.Open.
func New(connStr string, blobs storage.BlobStore, opts ...Option) (*Driver, error) {
	return open(connStr, blobs, false, opts...)
}

// ErrReadOnly is returned by Init on a driver NewReadOnly opened: a
// read-only handle never migrates.
var ErrReadOnly = errors.New("postgres: database opened read-only")

// readOnlyParam is the session parameter that makes every transaction
// read-only by default, so no statement the handle runs can write.
const readOnlyParam = "default_transaction_read_only"

// NewReadOnly opens connStr read-only: every session it opens starts
// with default_transaction_read_only on, so DML and DDL fail, and Init
// refuses (ErrReadOnly) instead of migrating. connStr is parsed by
// lib/pq itself (URL or key/value), and everything it sets is kept.
func NewReadOnly(connStr string, blobs storage.BlobStore) (*Driver, error) {
	if blobs == nil {
		return nil, ErrNoBlobStore
	}
	cfg, err := readOnlyConfig(connStr)
	if err != nil {
		return nil, err
	}
	connector, err := pq.NewConnectorConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("postgres: read-only connector: %w", err)
	}
	return build(sql.OpenDB(connector), connStr, blobs, true), nil
}

// readOnlyConfig parses connStr and adds readOnlyParam as a startup
// run-time parameter.
func readOnlyConfig(connStr string) (pq.Config, error) {
	cfg, err := pq.NewConfig(connStr)
	if err != nil {
		return pq.Config{}, fmt.Errorf("postgres: parse connection string: %w", err)
	}
	if cfg.Runtime == nil {
		cfg.Runtime = map[string]string{}
	}
	cfg.Runtime[readOnlyParam] = "on"
	return cfg, nil
}

// open opens connStr and builds the driver over it.
func open(connStr string, blobs storage.BlobStore, readOnly bool, opts ...Option) (*Driver, error) {
	if blobs == nil {
		return nil, ErrNoBlobStore
	}
	db, err := sql.Open("postgres", connStr)
	if err != nil {
		return nil, fmt.Errorf("open postgres: %w", err)
	}
	d := build(db, connStr, blobs, readOnly, opts...)
	if err := d.enc.Validate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return d, nil
}

// build wires the driver's stores over db.
func build(db *sql.DB, connStr string, blobs storage.BlobStore, readOnly bool, opts ...Option) *Driver {

	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(5)

	d := &Driver{db: db, connStr: connStr, readOnly: readOnly}
	for _, opt := range opts {
		opt(d)
	}
	d.caps = &pgCaps{}
	d.objects = &ObjectStore{db: db, caps: d.caps, enc: d.enc, sealed: &sealedRefs{}}
	d.entities = &EntityStore{db: db}
	d.edges = &EdgeStore{db: db}
	d.jobs = &JobStore{db: db, enc: d.enc}
	d.pipelines = &PipelineStore{db: db}
	d.steps = &StepStore{db: db}
	d.registries = &RegistryStore{db: db}
	d.reminders = &ReminderStore{db: db}
	d.feeds = &FeedStore{db: db}
	d.feedItems = &FeedItemStore{db: db}
	d.batches = &BatchStore{db: db}
	d.detectors = &DetectorStore{db: db}
	d.blobs = blobs
	d.proximity = &ProximityStore{db: db}
	d.watches = &WatchStore{db: db}
	d.aliases = &AliasStore{db: db}
	d.auditLog = &AuditStore{db: db}
	d.attachments = &AttachmentStore{}
	d.resurfacing = &ResurfacingQueueStore{}
	d.entitlements = &EntitlementStore{db: db}
	d.metering = &MeteringStore{db: db}
	d.savedSearches = &SavedSearchStore{}
	d.searchHistory = &SearchHistoryStore{}
	return d
}

// ReadOnly reports whether d was opened with NewReadOnly: every
// statement on it that writes fails.
func (d *Driver) ReadOnly() bool { return d.readOnly }

func (d *Driver) Init(ctx context.Context) error {
	if d.readOnly {
		return ErrReadOnly
	}
	if err := d.db.PingContext(ctx); err != nil {
		return fmt.Errorf("ping postgres: %w", err)
	}
	if err := d.enc.VerifyTDE(ctx, d.db); err != nil {
		return err
	}
	return d.Migrate(ctx)
}

func (d *Driver) Close(_ context.Context) error {
	return d.db.Close()
}

func (d *Driver) Objects() storage.ObjectStore                { return d.objects }
func (d *Driver) Entities() storage.EntityStore               { return d.entities }
func (d *Driver) Edges() storage.EdgeStore                    { return d.edges }
func (d *Driver) Jobs() storage.JobStore                      { return d.jobs }
func (d *Driver) Pipelines() storage.PipelineStore            { return d.pipelines }
func (d *Driver) Steps() storage.StepStore                    { return d.steps }
func (d *Driver) Registries() storage.RegistryStore           { return d.registries }
func (d *Driver) Reminders() storage.ReminderStore            { return d.reminders }
func (d *Driver) Feeds() storage.FeedStore                    { return d.feeds }
func (d *Driver) FeedItems() storage.FeedItemStore            { return d.feedItems }
func (d *Driver) Batches() storage.BatchStore                 { return d.batches }
func (d *Driver) Detectors() storage.DetectorStore            { return d.detectors }
func (d *Driver) Blobs() storage.BlobStore                    { return d.blobs }
func (d *Driver) Proximity() storage.ProximityStore           { return d.proximity }
func (d *Driver) Watches() storage.WatchStore                 { return d.watches }
func (d *Driver) Aliases() storage.AliasStore                 { return d.aliases }
func (d *Driver) AuditLog() storage.AuditStore                { return d.auditLog }
func (d *Driver) Attachments() storage.AttachmentStore        { return d.attachments }
func (d *Driver) Resurfacing() storage.ResurfacingQueueStore  { return d.resurfacing }
func (d *Driver) Entitlements() storage.EntitlementStore      { return d.entitlements }
func (d *Driver) Metering() storage.MeteringStore             { return d.metering }
func (d *Driver) SavedSearches() storage.SavedSearchStore     { return d.savedSearches }
func (d *Driver) SearchHistory() storage.SearchHistoryStore   { return d.searchHistory }
func (d *Driver) Watermarks() storage.WatermarkStore          { return &watermarkStore{db: d.db} }
func (d *Driver) PendingEntities() storage.PendingEntityStore { return &pendingEntityStore{db: d.db} }
func (d *Driver) UISessions() storage.UISessionStore          { return &uiSessionStore{db: d.db} }
func (d *Driver) Auth() storage.AuthStore                     { return &authStore{db: d.db} }
func (d *Driver) Sharing() storage.SharingStore               { return &sharingStore{db: d.db} }
func (d *Driver) Approvals() storage.ApprovalStore            { return &approvalStore{db: d.db} }
func (d *Driver) Holds() storage.HoldStore                    { return &holdStore{db: d.db} }
func (d *Driver) Tombstones() storage.TombstoneStore          { return &tombstoneStore{db: d.db} }
func (d *Driver) Obligations() storage.ObligationStore        { return &obligationStore{db: d.db} }
func (d *Driver) PageNotes() storage.PageNoteStore            { return &pageNoteStore{db: d.db} }

// SQLDialect implements search.dialectDetector; signals Postgres SQL dialect.
func (d *Driver) SQLDialect() string { return "postgres" }

func (d *Driver) Health(ctx context.Context) error {
	return d.db.PingContext(ctx)
}

func (d *Driver) DB() *sql.DB {
	return d.db
}

// pgCaps carries server capabilities detected at migration time, shared by
// the stores that adapt query strategy to them.
type pgCaps struct {
	// iterativeScan is true when the vector extension supports
	// hnsw.iterative_scan (>= 0.8.0). pgvector applies WHERE after HNSW
	// traversal, so without iterative scans a filtered KNN query can
	// under-return below LIMIT even when matches exist.
	iterativeScan bool
}

// pgvectorSupportsIterativeScan reports whether the given pgvector extension
// version (e.g. "0.8.6") supports the hnsw.iterative_scan GUC, introduced in
// 0.8.0. Unknown or unparsable versions report false: SET LOCAL of an
// unrecognized GUC errors, so the guard must fail closed.
func pgvectorSupportsIterativeScan(version string) bool {
	parts := strings.Split(version, ".")
	if len(parts) < 2 {
		return false
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return false
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil {
		return false
	}
	return major > 0 || minor >= 8
}
