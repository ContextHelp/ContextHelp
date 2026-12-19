package storage

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// fakeViewer is a Viewer with a fixed answer: unrestricted, or
// restricted to a predicate as principal "prn_fake" with every
// capability.
type fakeViewer bool

func (v fakeViewer) IsUnrestricted() bool { return bool(v) }
func (v fakeViewer) PrincipalID() string {
	if v {
		return ""
	}
	return "prn_fake"
}
func (v fakeViewer) ObjectPredicate(string) (string, []any) { return "type = ?", []any{"note"} }
func (v fakeViewer) Allows(string) bool                     { return true }
func (v fakeViewer) SearchablePII() []string                { return nil }

// nilDriver is a StorageDriver whose every accessor returns a nil store,
// so a wrapper method that reaches the store panics on the nil
// interface and one that refuses first does not. That difference is how
// the tests tell a read that fails closed from a write that passes
// through, without a recording double per store.
type nilDriver struct{}

func (nilDriver) Init(context.Context) error          { return nil }
func (nilDriver) Close(context.Context) error         { return nil }
func (nilDriver) Health(context.Context) error        { return nil }
func (nilDriver) Objects() ObjectStore                { return nil }
func (nilDriver) Entities() EntityStore               { return nil }
func (nilDriver) Edges() EdgeStore                    { return nil }
func (nilDriver) Jobs() JobStore                      { return nil }
func (nilDriver) Pipelines() PipelineStore            { return nil }
func (nilDriver) Steps() StepStore                    { return nil }
func (nilDriver) Registries() RegistryStore           { return nil }
func (nilDriver) Reminders() ReminderStore            { return nil }
func (nilDriver) Feeds() FeedStore                    { return nil }
func (nilDriver) FeedItems() FeedItemStore            { return nil }
func (nilDriver) Batches() BatchStore                 { return nil }
func (nilDriver) Detectors() DetectorStore            { return nil }
func (nilDriver) Blobs() BlobStore                    { return nil }
func (nilDriver) Proximity() ProximityStore           { return nil }
func (nilDriver) Watches() WatchStore                 { return nil }
func (nilDriver) Aliases() AliasStore                 { return nil }
func (nilDriver) AuditLog() AuditStore                { return nil }
func (nilDriver) Attachments() AttachmentStore        { return nil }
func (nilDriver) Resurfacing() ResurfacingQueueStore  { return nil }
func (nilDriver) Entitlements() EntitlementStore      { return nil }
func (nilDriver) PendingEntities() PendingEntityStore { return nil }
func (nilDriver) Metering() MeteringStore             { return nil }
func (nilDriver) Embeddings() EmbeddingStore          { return nil }
func (nilDriver) SavedSearches() SavedSearchStore     { return nil }
func (nilDriver) SearchHistory() SearchHistoryStore   { return nil }
func (nilDriver) Watermarks() WatermarkStore          { return nil }
func (nilDriver) UISessions() UISessionStore          { return nil }
func (nilDriver) Auth() AuthStore                     { return nil }
func (nilDriver) Sharing() SharingStore               { return nil }
func (nilDriver) Approvals() ApprovalStore            { return nil }
func (nilDriver) Holds() HoldStore                    { return nil }
func (nilDriver) Tombstones() TombstoneStore          { return nil }
func (nilDriver) Obligations() ObligationStore        { return nil }
func (nilDriver) PageNotes() PageNoteStore            { return nil }

var driverType = reflect.TypeOf((*StorageDriver)(nil)).Elem()

func TestScopedDriverUnrestrictedIsTheDriver(t *testing.T) {
	d := &mockDriver{}
	if got := ScopedDriver(fakeViewer(true), d); got != StorageDriver(d) {
		t.Fatalf("ScopedDriver(unrestricted) = %T, want the driver itself", got)
	}
	if ScopedDriver(fakeViewer(true), nil) != nil {
		t.Fatal("ScopedDriver(_, nil) must stay nil")
	}
}

func TestScopedDriverRestrictsEveryOtherViewer(t *testing.T) {
	d := &mockDriver{}
	for name, v := range map[string]Viewer{"restricted": fakeViewer(false), "nil viewer": nil} {
		got := ScopedDriver(v, d)
		if got == StorageDriver(d) {
			t.Fatalf("%s: ScopedDriver returned the raw driver", name)
		}
		if _, err := got.Objects().Get(context.Background(), "x"); !errors.Is(err, ErrRestrictedViewer) {
			t.Fatalf("%s: Objects().Get err = %v, want ErrRestrictedViewer", name, err)
		}
	}
}

// Every method of StorageDriver is classified, and every scoped
// accessor is overridden on scopedDriver rather than promoted from the
// embedded driver: a new accessor on the interface fails here until it
// is classified and, when it returns a store, wrapped.
func TestScopedAccessorsCoverDriver(t *testing.T) {
	scoped := ScopedDriver(fakeViewer(false), &mockDriver{})
	sv := reflect.ValueOf(scoped)
	for i := 0; i < driverType.NumMethod(); i++ {
		m := driverType.Method(i)
		kind, ok := scopedAccessors[m.Name]
		if !ok {
			t.Errorf("StorageDriver.%s is not classified in scopedAccessors: add it as accessorScoped (and wrap it on scopedDriver) or accessorPassthrough", m.Name)
			continue
		}
		if kind != accessorScoped {
			continue
		}
		if m.Type.NumIn() != 0 || m.Type.NumOut() != 1 {
			t.Errorf("scoped accessor %s must take nothing and return one store", m.Name)
			continue
		}
		out := sv.MethodByName(m.Name).Call(nil)[0]
		if out.IsNil() {
			t.Errorf("scopedDriver.%s returned nil: promoted from the embedded driver instead of wrapped", m.Name)
			continue
		}
		if name := out.Elem().Type().Name(); !strings.HasPrefix(name, "restricted") {
			t.Errorf("scopedDriver.%s returned %s, want a restricted wrapper", m.Name, out.Elem().Type())
		}
		if _, ok := restrictedReads[m.Name]; !ok {
			if _, ok := scopedReads[m.Name]; !ok {
				if _, ok := principalReads[m.Name]; !ok {
					t.Errorf("scoped accessor %s has no entry in restrictedReads, scopedReads or principalReads", m.Name)
				}
			}
		}
	}
	for name := range scopedAccessors {
		if _, ok := driverType.MethodByName(name); !ok {
			t.Errorf("scopedAccessors names %s, which StorageDriver no longer has", name)
		}
	}
}

// readTables are the three classifications of a restricted viewer's
// reads, by name.
var readTables = map[string]map[string][]string{
	"restrictedReads": restrictedReads,
	"scopedReads":     scopedReads,
	"principalReads":  principalReads,
}

// Every listed read names a method of its store, no method is listed
// twice across the tables, and no store method is variadic (the
// reflection-driven checks call them with zero arguments).
func TestRestrictedReadsNameStoreMethods(t *testing.T) {
	seen := map[string]string{}
	for table, reads := range readTables {
		for accessor, methods := range reads {
			m, ok := driverType.MethodByName(accessor)
			if !ok {
				t.Errorf("%s names accessor %s, which StorageDriver does not have", table, accessor)
				continue
			}
			store := m.Type.Out(0)
			for _, r := range methods {
				if _, ok := store.MethodByName(r); !ok {
					t.Errorf("%s: %s.%s is not a method of %s", table, accessor, r, store.Name())
				}
				key := accessor + "." + r
				if prev, dup := seen[key]; dup {
					t.Errorf("%s is listed in %s and %s", key, prev, table)
				}
				seen[key] = table
			}
			for i := 0; i < store.NumMethod(); i++ {
				if store.Method(i).Type.IsVariadic() {
					t.Errorf("%s.%s is variadic; the scoped checks do not call variadic methods", store.Name(), store.Method(i).Name)
				}
			}
		}
	}
}

// ownerOnlyStores are the stores whose every row is the owner's (ADR-080
// §6: jobs, pipelines, steps, registries, entitlements, metering,
// feeds, batches, detectors, watches, page notes): a restricted viewer may neither
// read nor write them, so each must have an entry in restrictedWrites.
var ownerOnlyStores = []string{
	"Jobs", "Pipelines", "Steps", "Registries", "Entitlements", "Metering",
	"Feeds", "FeedItems", "Batches", "Detectors", "Watches",
	"Holds", "Tombstones", "Obligations", "PageNotes",
}

// Every method of an owner-only store is classified as a refused read
// (restrictedReads) or a refused write (restrictedWrites): a method
// added to one of those stores fails here until it is listed, so it
// cannot reach the driver for a restricted viewer by default.
func TestOwnerOnlyStoresClassifyEveryMethod(t *testing.T) {
	for _, accessor := range ownerOnlyStores {
		if _, ok := restrictedWrites[accessor]; !ok {
			t.Errorf("owner-only store %s has no entry in restrictedWrites", accessor)
		}
	}
	for accessor, writes := range restrictedWrites {
		if !slices.Contains(ownerOnlyStores, accessor) {
			t.Errorf("restrictedWrites names %s, which is not an owner-only store", accessor)
		}
		m, ok := driverType.MethodByName(accessor)
		if !ok {
			t.Errorf("restrictedWrites names accessor %s, which StorageDriver does not have", accessor)
			continue
		}
		store := m.Type.Out(0)
		for i := 0; i < store.NumMethod(); i++ {
			name := store.Method(i).Name
			if !slices.Contains(restrictedReads[accessor], name) && !slices.Contains(writes, name) {
				t.Errorf("%s.%s is in neither restrictedReads nor restrictedWrites: %s is owner-only", accessor, name, accessor)
			}
		}
		for _, w := range writes {
			if _, ok := store.MethodByName(w); !ok {
				t.Errorf("restrictedWrites names %s.%s, which %s does not have", accessor, w, store.Name())
			}
			if slices.Contains(restrictedReads[accessor], w) {
				t.Errorf("%s.%s is listed in both restrictedReads and restrictedWrites", accessor, w)
			}
		}
	}
}

// zeroArgs builds one argument per parameter of m: a background context
// for context parameters, the zero value otherwise.
func zeroArgs(m reflect.Method) []reflect.Value {
	ctxType := reflect.TypeOf((*context.Context)(nil)).Elem()
	args := make([]reflect.Value, 0, m.Type.NumIn())
	for i := 0; i < m.Type.NumIn(); i++ {
		in := m.Type.In(i)
		if in == ctxType {
			args = append(args, reflect.ValueOf(context.Background()))
			continue
		}
		args = append(args, reflect.Zero(in))
	}
	return args
}

// callStore invokes method on store and reports whether it panicked on
// the way (the nil inner store was reached) and the error it returned.
func callStore(store reflect.Value, m reflect.Method) (reached bool, err error) {
	defer func() {
		if recover() != nil {
			reached = true
		}
	}()
	out := store.MethodByName(m.Name).Call(zeroArgs(m))
	if len(out) == 0 {
		return false, nil
	}
	last := out[len(out)-1]
	if e, ok := last.Interface().(error); ok {
		return false, e
	}
	return false, nil
}

// principalWrites are the writes of the per-principal stores: the
// wrapper pins the viewer's principal on them, so they reach the store
// for a restricted viewer and refuse for a nil viewer, which has none.
var principalWrites = map[string][]string{
	"Resurfacing":   {"Upsert"},
	"SavedSearches": {"Create", "Update", "Delete"},
	"SearchHistory": {"Append", "Clear"},
}

// restrictedStoreMethods walks every method of every scoped accessor's
// store on scoped and reports, per method, whether it reached the
// (nil) store and the error it returned.
func restrictedStoreMethods(t *testing.T, scoped StorageDriver, check func(accessor string, m reflect.Method, reached bool, err error)) {
	t.Helper()
	sv := reflect.ValueOf(scoped)
	for accessor, kind := range scopedAccessors {
		if kind != accessorScoped {
			continue
		}
		store := sv.MethodByName(accessor).Call(nil)[0]
		storeType := store.Type()
		for i := 0; i < storeType.NumMethod(); i++ {
			m := storeType.Method(i)
			reached, err := callStore(store, m)
			check(accessor, m, reached, err)
		}
	}
}

// For a restricted viewer over a driver whose stores are nil: every
// refused read and every owner-only write fails closed without touching
// the store, every scoped read fails closed too (the nil store cannot
// bind to the scope) with ErrNoScopedReads, every per-principal read
// and write reaches the store, and every other method (a write to a
// scoped store) reaches the store. The refusals return nothing beside
// their error.
func TestRestrictedStoresFailClosedAndPassScopedWrites(t *testing.T) {
	scoped := ScopedDriver(fakeViewer(false), nilDriver{})
	restrictedStoreMethods(t, scoped, func(accessor string, m reflect.Method, reached bool, err error) {
		store := reflect.ValueOf(scoped).MethodByName(accessor).Call(nil)[0]
		switch {
		case slices.Contains(restrictedReads[accessor], m.Name):
			switch {
			case reached:
				t.Errorf("%s.%s: listed as a refused read but reached the store", accessor, m.Name)
			case !errors.Is(err, ErrRestrictedViewer) || errors.Is(err, ErrNoScopedReads):
				t.Errorf("%s.%s: refused read returned %v, want ErrRestrictedViewer", accessor, m.Name, err)
			default:
				assertZeroResults(t, accessor, store, m)
			}
		case slices.Contains(restrictedWrites[accessor], m.Name), slices.Contains(ownerPrivateWrites[accessor], m.Name):
			switch {
			case reached:
				t.Errorf("%s.%s: listed as an owner-only write but reached the store", accessor, m.Name)
			case !errors.Is(err, ErrRestrictedViewer) || errors.Is(err, ErrNoScopedReads):
				t.Errorf("%s.%s: owner-only write returned %v, want ErrRestrictedViewer", accessor, m.Name, err)
			default:
				assertZeroResults(t, accessor, store, m)
			}
		case slices.Contains(scopedReads[accessor], m.Name):
			switch {
			case reached:
				t.Errorf("%s.%s: listed as a scoped read but reached a store that cannot bind to a scope", accessor, m.Name)
			case !errors.Is(err, ErrNoScopedReads) || !errors.Is(err, ErrRestrictedViewer):
				t.Errorf("%s.%s: scoped read over an unbindable store returned %v, want ErrNoScopedReads", accessor, m.Name, err)
			default:
				assertZeroResults(t, accessor, store, m)
			}
		case !reached:
			t.Errorf("%s.%s: not listed as a read, yet never reached the store (err=%v)", accessor, m.Name, err)
		}
	})
}

// For a nil viewer every read of every table, every owner-only write
// and every per-principal write fails closed without touching the
// store; every other method reaches it.
func TestNilViewerFailsEveryReadClosed(t *testing.T) {
	scoped := ScopedDriver(nil, nilDriver{})
	restrictedStoreMethods(t, scoped, func(accessor string, m reflect.Method, reached bool, err error) {
		ownerOnly := slices.Contains(restrictedReads[accessor], m.Name) ||
			slices.Contains(restrictedWrites[accessor], m.Name) ||
			slices.Contains(ownerPrivateWrites[accessor], m.Name)
		viewerless := slices.Contains(scopedReads[accessor], m.Name) ||
			slices.Contains(principalReads[accessor], m.Name) ||
			slices.Contains(principalWrites[accessor], m.Name)
		switch {
		case (ownerOnly || viewerless) && reached:
			t.Errorf("%s.%s: reached the store for a nil viewer", accessor, m.Name)
		case ownerOnly && !errors.Is(err, ErrRestrictedViewer):
			t.Errorf("%s.%s: nil viewer got %v, want ErrRestrictedViewer", accessor, m.Name, err)
		case viewerless && (!errors.Is(err, ErrRestrictedViewer) || !errors.Is(err, ErrNoViewer)):
			t.Errorf("%s.%s: nil viewer got %v, want ErrNoViewer wrapping ErrRestrictedViewer", accessor, m.Name, err)
		case !ownerOnly && !viewerless && !reached:
			t.Errorf("%s.%s: a write never reached the store (err=%v)", accessor, m.Name, err)
		}
	})
}

// assertZeroResults checks a refused read returns nothing beside its
// error.
func assertZeroResults(t *testing.T, accessor string, store reflect.Value, m reflect.Method) {
	t.Helper()
	out := store.MethodByName(m.Name).Call(zeroArgs(m))
	for i, v := range out[:len(out)-1] {
		if !v.IsZero() {
			t.Errorf("%s.%s: result %d = %v, want zero on a refused read", accessor, m.Name, i, v.Interface())
		}
	}
}

func TestRestrictedReadsExportedCopy(t *testing.T) {
	got := RestrictedReads()
	if !reflect.DeepEqual(got, restrictedReads) {
		t.Fatal("RestrictedReads() differs from the table")
	}
	got["Objects"][0] = "mutated"
	if restrictedReads["Objects"][0] == "mutated" {
		t.Fatal("RestrictedReads() shares its slices with the table")
	}
}

func TestRestrictedReadNamesStoreAndMethod(t *testing.T) {
	err := restrictedRead("Objects", "Get")
	if !errors.Is(err, ErrRestrictedViewer) || !strings.HasPrefix(err.Error(), "Objects.Get: ") {
		t.Fatalf("restrictedRead = %v", err)
	}
}

func TestRestrictedWriteNamesStoreAndMethod(t *testing.T) {
	err := restrictedWrite("Entitlements", "Upsert")
	if !errors.Is(err, ErrRestrictedViewer) || !strings.HasPrefix(err.Error(), "Entitlements.Upsert: ") {
		t.Fatalf("restrictedWrite = %v", err)
	}
	if errors.Is(err, ErrNoViewer) || errors.Is(err, ErrNoScopedReads) {
		t.Fatalf("restrictedWrite = %v, want a capability refusal, not a missing viewer or scope", err)
	}
}

func TestRestrictedWritesExportedCopy(t *testing.T) {
	got := RestrictedWrites()
	if !reflect.DeepEqual(got, restrictedWrites) {
		t.Fatal("RestrictedWrites() differs from the table")
	}
	got["Entitlements"][0] = "mutated"
	if restrictedWrites["Entitlements"][0] == "mutated" {
		t.Fatal("RestrictedWrites() shares its slices with the table")
	}
}
