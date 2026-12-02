package builtins

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

type oneSource struct{ def *storage.Pipeline }

func (o *oneSource) Get(context.Context, string) (*storage.Pipeline, error) {
	if o.def == nil {
		return nil, fmt.Errorf("no rows")
	}
	c := *o.def
	return &c, nil
}

func (o *oneSource) List(context.Context) ([]*storage.Pipeline, error) { return nil, nil }

// The cache holds live definitions only: a deleted or archived pipeline's
// built entry is dropped on the lookup that misses.
func TestStoredRegistryEvictsDeletedAndArchived(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	src := &oneSource{def: &storage.Pipeline{Name: "my.e", Steps: []storage.StepRef{{Name: "noop"}}, CreatedAt: now, UpdatedAt: now}}
	base, err := ConfiguredRegistryWithOpts(BuildOpts{})
	if err != nil {
		t.Fatal(err)
	}
	reg := WithStored(base, src, BuildOpts{}).(*storedRegistry)

	if _, err := reg.Get("my.e"); err != nil {
		t.Fatal(err)
	}
	if len(reg.cache) != 1 {
		t.Fatalf("cache %d, want 1", len(reg.cache))
	}
	src.def.Archived = true
	if _, err := reg.Get("my.e"); err == nil {
		t.Fatal("archived pipeline resolved")
	}
	if len(reg.cache) != 0 {
		t.Fatalf("cache %d after archive, want 0", len(reg.cache))
	}

	src.def.Archived = false
	if _, err := reg.Get("my.e"); err != nil {
		t.Fatal(err)
	}
	src.def = nil
	if _, err := reg.Get("my.e"); err == nil {
		t.Fatal("deleted pipeline resolved")
	}
	if len(reg.cache) != 0 {
		t.Fatalf("cache %d after delete, want 0", len(reg.cache))
	}
	if _, ok := reg.Definition("my.e"); ok || len(reg.cache) != 0 {
		t.Fatal("definition of a deleted pipeline")
	}
}
