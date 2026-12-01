package dpkmsclient_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// The client's consolidate request stays in step with what dpkms decodes.
func TestConsolidateWireParity(t *testing.T) {
	client, server := wireShape(reflect.TypeFor[dpkmsclient.ConsolidateRequest]()), wireShape(reflect.TypeFor[service.ConsolidateRequest]())
	if !reflect.DeepEqual(client, server) {
		t.Errorf("wire shapes differ\nclient: %v\nserver: %v", client, server)
	}
}

// A consolidation over a reader token: the statements come back with
// their evidence quotes and a coverage report, and a malformed request is
// a usage error.
func TestConsolidate_RoundTrip(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	now := time.Now().UTC().Truncate(time.Second)
	text := "The Zorblax Station was commissioned in 2031."
	if err := drv.Objects().Create(context.Background(), &storage.KnowledgeObject{
		ID: "n1", Type: "note", RawContent: text, TextContent: text, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	srv := dpkmstest.Start(t, drv, dpkmstest.WithKeys())
	c := newClient(t, dpkmsclient.Endpoint{URL: srv.URL, Token: srv.Token(dpkmstest.RoleReader)})

	res, err := c.Consolidate(context.Background(), dpkmsclient.ConsolidateRequest{Query: "Zorblax commissioned", Language: "fr"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Language != "fr" || len(res.Statements) != 1 || res.Statements[0].Evidence[0].Quote != text || res.Coverage.Basis != "objects_only" {
		t.Fatalf("result = %+v", res.KnowledgeSet)
	}
	if res.Semantic == nil || res.Semantic.OK() {
		t.Errorf("semantic = %+v, want a skipped leg reported", res.Semantic)
	}
	if _, err := c.Consolidate(context.Background(), dpkmsclient.ConsolidateRequest{Query: "x", Language: "xx"}); err == nil {
		t.Error("an unsupported language must be refused")
	}
}
