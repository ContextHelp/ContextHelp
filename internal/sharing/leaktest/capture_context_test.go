package leaktest

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const (
	ccPrincipal = "prn_leak_capture_context"
	ccElement   = "cc-element-capture"
	ccSelection = "cc-selection-capture"
	ccOther     = "cc-other-note"
	// The page text each capture keeps beside its content. None of them
	// is in a field the capture grants project (title, summary).
	ccSelector = "[data-user=CC-SELECTOR-MARKER]"
	ccHeading  = "CC-HEADING-MARKER"
	ccExact    = "CC-EXACT-MARKER"
	ccPrefix   = "CC-PREFIX-MARKER "
	ccSuffix   = " CC-SUFFIX-MARKER"
)

var (
	ccElementMarkers   = []string{ccSelector, ccHeading}
	ccSelectionMarkers = []string{ccExact, ccPrefix, ccSuffix}
)

// ccPrincipalWith seeds the capture id (the element or the selection
// capture: type text, tag capture), which fields of a grant show, and a
// note every field of which the principal sees (tag public) whose body
// quotes the capture's markers; it returns the principal.
func ccPrincipalWith(t *testing.T, f *Fixture, id string, markers []string, fields ...string) Principal {
	t.Helper()
	ctx := context.Background()
	driver := f.Server.Driver
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	mk := func(id, typ, title, body string, meta map[string]any, tags ...string) {
		o := &storage.KnowledgeObject{
			ID: id, Type: typ, Status: storage.ObjectStatusActive, RawContent: body, Summaries: []string{title + " in brief"},
			ContentHash: "sha256:" + id, Metadata: meta, CreatedAt: at, UpdatedAt: at,
		}
		o.Metadata["title"] = title
		for _, tag := range tags {
			o.Tags = append(o.Tags, storage.Tag{Label: tag})
		}
		f.create(t, o)
	}
	meta := map[string]any{}
	if id == ccElement {
		storage.ElementRefs{{Selector: ccSelector, Heading: ccHeading}}.SetOn(&meta)
		mk(ccElement, "text", "Element capture", "the captured element text", meta, "capture")
	} else {
		storage.QuoteAnchor{Exact: ccExact, Prefix: ccPrefix, Suffix: ccSuffix}.SetOn(&meta)
		mk(ccSelection, "text", "Selection capture", "the captured selection text", meta, "capture")
	}
	quoted := ""
	for _, m := range markers {
		quoted += m + " | "
	}
	mk(ccOther, "note", "Other note", "this released note quotes: "+quoted, map[string]any{}, "public")

	sharingtest.EnsurePrincipal(t, driver, ccPrincipal, storage.PrincipalKindDevice, authn.RoleReader)
	require.NoError(t, driver.Entitlements().Upsert(ctx, &storage.RegistryEntitlement{
		Kind: storage.EntitlementInbound, RegistryName: ccPrincipal, Plan: "inbound", Namespaces: []string{"*"}, FetchedAt: time.Now(),
	}))
	sharingtest.Grant(t, driver, sharing.Policy{
		Name: "cc-captures", Data: "type==text;tag==capture", Fields: map[string][]string{"text": fields},
	}, ccPrincipal)
	sharingtest.Grant(t, driver, publicEverything(), ccPrincipal)
	secret, _, err := authn.NewKeysOver(driver.Auth(), nil).Mint(ctx, authn.MintKey{PrincipalID: ccPrincipal, Name: "leaktest capture context"})
	require.NoError(t, err)
	v, err := sharing.CompileFor(ctx, driver.Sharing(), ccPrincipal, "", time.Now())
	require.NoError(t, err)
	return Principal{Name: "capture-context", ID: ccPrincipal, Token: secret, viewer: v}
}

// When a grant hides a capture's content, the page text the capture keeps
// beside it (an element capture's selectors and headings, a selection's
// anchor) is withheld with it, whatever else the grant projects. Each row
// checks, for each kind of capture alone in the store: the capture is served without its metadata
// elements or anchor and without any marker; and a response that releases
// the capture beside another object quoting the markers does not serve
// them there either (this strict instance refuses it; a lenient one
// replaces each by [content]).
func TestCaptureContextFollowsContent(t *testing.T) {
	for _, tc := range []struct {
		name   string
		fields []string
	}{
		// Metadata without content: the metadata branch deletes the keys,
		// before the kept-value guard reads the metadata.
		{"metadata without content", []string{sharing.FieldTitle, sharing.FieldMetadata}},
		{"title only", []string{sharing.FieldTitle}},
		{"summary only", []string{sharing.FieldSummary}},
	} {
		for _, cap := range []struct {
			id      string
			markers []string
		}{{ccElement, ccElementMarkers}, {ccSelection, ccSelectionMarkers}} {
			t.Run(tc.name+"/"+cap.id, func(t *testing.T) {
				f := Start(t, storageutil.NewTestDriver(t))
				p := ccPrincipalWith(t, f, cap.id, cap.markers, tc.fields...)
				ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
				defer cancel()

				r, err := f.HTTP(ctx, p, http.MethodGet, "/objects/"+cap.id, nil)
				require.NoError(t, err)
				require.Equal(t, http.StatusOK, r.Status, "%s", excerpt(r.Body))
				var obj struct {
					Metadata map[string]json.RawMessage `json:"metadata"`
				}
				require.NoError(t, json.Unmarshal(r.Body, &obj), "%s", r.Body)
				assert.NotContains(t, obj.Metadata, storage.MetadataElements)
				assert.NotContains(t, obj.Metadata, storage.MetadataAnchor)
				for _, m := range cap.markers {
					assert.NotContains(t, string(r.Body), m, "the capture served a marker")
				}

				r, err = f.HTTP(ctx, p, http.MethodGet, "/objects?limit=100", nil)
				require.NoError(t, err)
				for _, m := range cap.markers {
					assert.NotContains(t, string(r.Body), m, "a marker served beside the capture: %s", excerpt(r.Body))
				}
				require.Equal(t, http.StatusInternalServerError, r.Status, "%s", excerpt(r.Body))
				assert.Contains(t, string(r.Body), "VISIBILITY_BACKSTOP")

				// Control: the other note alone, with no capture rendered,
				// quotes the markers as stored.
				r, err = f.HTTP(ctx, p, http.MethodGet, "/objects/"+ccOther, nil)
				require.NoError(t, err)
				require.Equal(t, http.StatusOK, r.Status, "%s", excerpt(r.Body))
				assert.Contains(t, string(r.Body), cap.markers[0])
			})
		}
	}
}
