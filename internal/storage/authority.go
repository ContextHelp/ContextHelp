package storage

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// AuthoritySource is the source the access authority acts under: the
// records ingested from it, the holds it places and the erasures it
// orders carry it. Record-level reads treat objects of this source as
// the authority's records.
const AuthoritySource = "bos"

// AuthorityKeyPrefix starts the address of every authority record, which
// is the source key its object is stored under.
const AuthorityKeyPrefix = "bos://"

// ErrNotAuthority is returned when a caller that is not the access
// authority asks to act as it: under its source, naming it as the actor,
// or storing or changing an object labelled as one of its records.
// Nothing is changed.
var ErrNotAuthority = errors.New("only the access authority may act as the authority")

type authorityKey struct{}

// WithAuthority marks ctx as acting for the access authority. Only the
// obligation receiver sets it, behind the check that guards the access
// routes (the configured authority peer), and the feed's eraser
// (bosingest.AuthorityEraser) when its retractions go through the
// service. The feed stores records below the service (ingest.Runner.Run),
// where no label is checked. A value named in a request never sets it.
func WithAuthority(ctx context.Context) context.Context {
	return context.WithValue(ctx, authorityKey{}, true)
}

// ActsForAuthority reports whether ctx acts for the access authority.
func ActsForAuthority(ctx context.Context) bool {
	v, _ := ctx.Value(authorityKey{}).(bool)
	return v
}

// AuthorityLabel reports whether v labels an object as an authority
// record: the authority's source name, or an authority address. Case and
// surrounding space do not matter.
func AuthorityLabel(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return v == AuthoritySource || strings.HasPrefix(v, AuthorityKeyPrefix)
}

// RefuseAuthorityLabel returns ErrNotAuthority when ctx does not act for
// the access authority and any of fields (name → value: a source, a
// source key, a URL an object is sourced or keyed at) labels the object
// as an authority record.
func RefuseAuthorityLabel(ctx context.Context, fields ...LabelField) error {
	if ActsForAuthority(ctx) {
		return nil
	}
	for _, f := range fields {
		if AuthorityLabel(f.Value) {
			return fmt.Errorf("%w: %s %q is the access authority's", ErrNotAuthority, f.Name, strings.TrimSpace(f.Value))
		}
	}
	return nil
}

// RefuseAuthorityRecord returns ErrNotAuthority when ctx does not act for
// the access authority and obj is an authority record (its source or its
// source key carries the authority's label): only the authority changes
// one.
func RefuseAuthorityRecord(ctx context.Context, obj *KnowledgeObject) error {
	if ActsForAuthority(ctx) {
		return nil
	}
	if IsAuthorityRecord(obj) {
		return fmt.Errorf("%w: object %s is a record of the access authority", ErrNotAuthority, obj.ID)
	}
	return nil
}

// IsAuthorityRecord reports whether obj is an authority record: its
// source or its source key carries the authority's label.
func IsAuthorityRecord(obj *KnowledgeObject) bool {
	return obj != nil && (AuthorityLabel(obj.Source) || AuthorityLabel(obj.SourceKey))
}

// LabelField is one caller-supplied value RefuseAuthorityLabel checks,
// with the name an error reports it under.
type LabelField struct {
	Name  string
	Value string
}
