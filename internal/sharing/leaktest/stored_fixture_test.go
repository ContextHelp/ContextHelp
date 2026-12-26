package leaktest

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	pipesteps "github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blobref"
)

// Content kept outside the row (a blob ref, with or without an inline
// prefix) reaches a viewer only through the render layer: masked whole,
// cut afterwards, withheld when it cannot be masked.

const (
	storedHeadMail  = "head.stored@acme.example"
	storedTailMail  = "tail.stored@acme.example"
	storedTailTel   = maskPhone
	storedSplitMail = "straddle.stored@acme.example"
	storedBinMail   = "binary.stored@acme.example"

	storedTail   = "leak-stored-tail"
	storedHead   = "leak-stored-head"
	storedApart  = "leak-stored-apart"
	storedSplit  = "leak-stored-split"
	storedBinary = "leak-stored-binary"

	// storedThreshold is the default storage.blob.threshold.
	storedThreshold = 65536
)

var storedSecrets = []string{storedHeadMail, storedTailMail, storedTailTel, storedSplitMail, storedBinMail, "straddle.", "binary.stored"}

type storedFixture struct {
	*Fixture
	reader, writer Principal
	keys           []string
}

func storedBody(head, tail string) string {
	return "kickoff head " + head + "\n" + strings.Repeat("lorem ipsum dolor sit amet ", 3000) +
		"\ntailmarker " + tail + " call " + storedTailTel + "\n"
}

func storedPrincipal(t *testing.T, f *Fixture, id, role string, p sharing.Policy) Principal {
	t.Helper()
	d := f.Server.Driver
	sharingtest.EnsurePrincipal(t, d, id, storage.PrincipalKindPerson, role)
	require.NoError(t, d.Entitlements().Upsert(context.Background(), &storage.RegistryEntitlement{
		Kind: storage.EntitlementInbound, RegistryName: id, Plan: "inbound", Namespaces: []string{"*"}, FetchedAt: time.Now(),
	}))
	sharingtest.Grant(t, d, p, id)
	secret, _, err := authn.NewKeysOver(d.Auth(), nil).Mint(context.Background(), authn.MintKey{PrincipalID: id, Name: "stored " + id})
	require.NoError(t, err)
	return Principal{Name: id, ID: id, Token: secret}
}

// storedObject writes a note as the pipeline stores it: externalized by
// the step, then created.
func storedObject(t *testing.T, f *Fixture, id, raw, text string) string {
	t.Helper()
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	now := time.Now().UTC().Truncate(time.Second)
	o := &storage.KnowledgeObject{
		ID: id, Type: "note", Status: storage.ObjectStatusActive, RawContent: raw, TextContent: text,
		ContentType: "text/plain", ContentHash: "sha256:" + id, Tags: []storage.Tag{{Label: maskTag}},
		CreatedAt: now, UpdatedAt: now,
	}
	o, err := pipesteps.NewExternalizer(f.Server.Driver.Blobs(), storedThreshold).Run(ctx, o)
	require.NoError(t, err)
	key, ok := blobref.Key(o.RawContent)
	require.True(t, ok, "%s not externalized", id)
	f.create(t, o)
	return key
}

// openStore opens the store a stored-content test runs over.
type openStore func(t *testing.T) storage.StorageDriver

func seedStored(t *testing.T, open openStore, opts ...Option) *storedFixture {
	t.Helper()
	f := &storedFixture{Fixture: Start(t, open(t), opts...)}
	split := strings.Repeat("x ", (storedThreshold-20)/2) + " " + storedSplitMail + " trailing words"
	for _, o := range []struct{ id, raw, text string }{
		{storedTail, storedBody("nobody", storedTailMail), ""},
		{storedHead, storedBody(storedHeadMail, storedTailMail), ""},
		{storedApart, storedBody(storedHeadMail, storedTailMail) + "apart\n", "kickoff cleaned text without addresses"},
		{storedSplit, "kickoff " + split, ""},
		{storedBinary, "kickoff binary \x00 mail " + storedBinMail + " end", ""},
	} {
		f.keys = append(f.keys, storedObject(t, f.Fixture, o.id, o.raw, o.text))
	}
	p := maskPolicy("stored-mask", sharing.RedactCategory)
	p.Capabilities.Search = []string{sharing.SearchFTS, sharing.SearchVector, sharing.SearchRSQL, sharing.SearchGraph}
	p.Capabilities.Entities, p.Capabilities.MCP = true, true
	f.reader = storedPrincipal(t, f.Fixture, "prn_leak_stored_reader", authn.RoleReader, p)
	p.Name = "stored-mask-writer"
	f.writer = storedPrincipal(t, f.Fixture, "prn_leak_stored_writer", authn.RoleWriter, p)
	return f
}

// check fails on a protected value, a ref or a blob key in body.
func (f *storedFixture) check(t *testing.T, body string) {
	t.Helper()
	for _, s := range storedSecrets {
		assert.False(t, strings.Contains(body, s), "leaks %q", s)
	}
	assert.False(t, strings.Contains(body, blobref.Prefix), "holds a blob ref")
	for _, k := range f.keys {
		assert.False(t, strings.Contains(body, k), "holds a blob key")
	}
}

func (f *storedFixture) call(t *testing.T, p Principal, method, path string, body any) Result {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
	defer cancel()
	r, err := f.HTTP(ctx, p, method, path, body)
	require.NoError(t, err)
	return r
}

// ok is a 200 that names id and passes check.
func (f *storedFixture) ok(t *testing.T, r Result, id string) string {
	t.Helper()
	body := string(r.Body)
	require.Equal(t, http.StatusOK, r.Status, "%.300s", body)
	require.Contains(t, body, id)
	f.check(t, body)
	return body
}
