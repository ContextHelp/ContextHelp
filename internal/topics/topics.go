// Package topics turns server.topics into what the sharing registry
// holds: one audience, one share policy and one grant per topic
// (ADR-089 D8).
package topics

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Prefix names the audiences, policies and grants a topic owns:
// topic-<slug>. Reconcile touches only rows with it.
const Prefix = "topic-"

// Name is the audience and policy name of the topic slug.
func Name(slug string) string { return Prefix + slug }

// Policy is the share policy of t: objects tagged with its slug and every required tag, and not
// excluded (a profile, source or tag it names, a class it lists), the
// declared field projection (every field, content included, when unset)
// and the declared search modes (fts and vector when unset).
func Policy(t config.TopicConfig) sharing.Policy {
	fields := t.Fields
	if len(fields) == 0 {
		fields = map[string][]string{sharing.FieldAll: {sharing.FieldAll}}
	}
	search := t.Search
	if len(search) == 0 {
		search = []string{sharing.SearchFTS, sharing.SearchVector}
	}
	data := "tag==" + t.Slug
	for _, v := range t.RequireTags {
		data += `;tag=="` + v + `"`
	}
	for _, f := range []struct {
		field string
		vals  []string
	}{{"profile", t.Exclude.Profiles}, {"source", t.Exclude.Sources}, {"tag", t.Exclude.Tags}} {
		for _, v := range f.vals {
			data += ";" + f.field + `!="` + v + `"`
		}
	}
	return sharing.Policy{
		Name:           Name(t.Slug),
		Data:           data,
		ExcludeClasses: t.Exclude.Classes,
		Fields:         fields,
		Capabilities:   sharing.Capabilities{Search: search, MCP: t.MCP},
	}
}

// AudienceID returns the id of the audience of topic slug, or
// storage.ErrNotFound.
func AudienceID(ctx context.Context, st storage.SharingStore, slug string) (string, error) {
	a, err := st.Audiences().GetByName(ctx, Name(slug))
	if err != nil {
		return "", err
	}
	return a.ID, nil
}

// Reconcile makes the registry match items: every topic has its
// audience, its policy at the declared spec and one active grant; a
// topic-owned grant of a topic no longer declared is revoked and its
// audience kept, members and all, so nothing is shared. Audiences and
// policies without the topic prefix are never touched. It is idempotent.
func Reconcile(ctx context.Context, st storage.SharingStore, items []config.TopicConfig) error {
	declared := map[string]bool{}
	for _, t := range items {
		declared[Name(t.Slug)] = true
		if err := reconcileOne(ctx, st, t); err != nil {
			return fmt.Errorf("topic %s: %w", t.Slug, err)
		}
	}
	auds, err := st.Audiences().List(ctx)
	if err != nil {
		return err
	}
	for _, a := range auds {
		if !strings.HasPrefix(a.Name, Prefix) || declared[a.Name] {
			continue
		}
		grants, err := st.Grants().List(ctx, storage.GrantFilter{AudienceID: a.ID})
		if err != nil {
			return err
		}
		for _, g := range grants {
			if err := st.Grants().Revoke(ctx, g.ID, now()); err != nil {
				return err
			}
		}
	}
	return nil
}

func reconcileOne(ctx context.Context, st storage.SharingStore, t config.TopicConfig) error {
	pol := Policy(t)
	if err := pol.Validate(); err != nil {
		return err
	}
	spec, err := pol.Spec()
	if err != nil {
		return err
	}
	aud, err := st.Audiences().GetByName(ctx, pol.Name)
	if errors.Is(err, storage.ErrNotFound) {
		aud = &storage.Audience{Name: pol.Name}
		err = st.Audiences().Create(ctx, aud)
	}
	if err != nil {
		return err
	}
	row, err := st.Policies().GetByName(ctx, pol.Name)
	switch {
	case errors.Is(err, storage.ErrNotFound):
		row = &storage.SharePolicy{Name: pol.Name, Spec: spec}
		err = st.Policies().Create(ctx, row)
	case err == nil && !sameSpec(row.Spec, spec):
		row, err = st.Policies().Update(ctx, row.ID, spec, now())
	}
	if err != nil {
		return err
	}
	grants, err := st.Grants().List(ctx, storage.GrantFilter{AudienceID: aud.ID, PolicyID: row.ID})
	if err != nil {
		return err
	}
	if len(grants) > 0 {
		return nil
	}
	return st.Grants().Create(ctx, &storage.ShareGrant{AudienceID: aud.ID, PolicyID: row.ID, CreatedBy: storage.OwnerPrincipal})
}

// sameSpec compares two JSON documents by value.
func sameSpec(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return bytes.Equal(a, b)
	}
	xb, _ := json.Marshal(x)
	yb, _ := json.Marshal(y)
	return bytes.Equal(xb, yb)
}

// now is the clock; tests may not need it.
var now = func() time.Time { return time.Now().UTC() }
