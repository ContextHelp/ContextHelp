package dpkmsclient_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

func profilesFixture(t *testing.T) *dpkmstest.Server {
	t.Helper()
	return dpkmstest.Start(t, storageutil.NewTestDriver(t), dpkmstest.WithKeys(),
		dpkmstest.WithProfiles(config.ProfileConfig{
			Default: "work",
			Profiles: map[string]config.FocusProfile{
				"work": {Description: "Day job", MentionNamespaces: []string{"person"},
					SearchStrategy: config.ProfileSearchStrategy{RRF: config.RRFConfig{K: 7}, MinScore: -1}},
				"home": {},
			},
		}))
}

// The owner reads every definition, sorted, additive keys decoded.
func TestProfiles(t *testing.T) {
	srv := profilesFixture(t)
	got, err := roleClient(t, srv, dpkmstest.RoleAdmin).Profiles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Slug != "home" || got[1].Slug != "work" {
		t.Fatalf("profiles = %+v, want home then work", got)
	}
	w := got[1]
	if !w.Default || w.SearchStrategy.RRF.K != 7 || w.SearchStrategy.MinScore != -1 ||
		len(w.MentionNamespaces) != 1 || w.MentionNamespaces[0] != "person" {
		t.Errorf("work = %+v", w)
	}
}

// A restricted principal is refused: UNAUTHORIZED, exit 5.
func TestProfilesNonOwner(t *testing.T) {
	srv := profilesFixture(t)
	_, err := roleClient(t, srv, dpkmstest.RoleReader).Profiles(context.Background())
	var oe *output.Error
	if !errors.As(err, &oe) || oe.ExitCode != output.ExitUnauthorized {
		t.Fatalf("err = %v, want exit %d", err, output.ExitUnauthorized)
	}
}

// The client's profile type keeps the wire shape of the service type the
// handler encodes.
func TestProfileWireParity(t *testing.T) {
	for _, pair := range []struct{ client, server reflect.Type }{
		{reflect.TypeFor[dpkmsclient.Profile](), reflect.TypeFor[service.Profile]()},
	} {
		client, server := wireShape(pair.client), wireShape(pair.server)
		if !reflect.DeepEqual(client, server) {
			t.Errorf("%s vs %s: wire shapes differ\nclient: %v\nserver: %v", pair.client, pair.server, client, server)
		}
	}
}

// A served row converts back to the definition the instance's config
// holds, so a client resolving it gets what a local copy would have had.
func TestProfileFocusProfileRoundTrip(t *testing.T) {
	def := config.FocusProfile{
		Description:       "Every field",
		Tags:              []string{"job"},
		MentionNamespaces: []string{"person"},
		RerankBoosts:      map[string]float64{"decision": 1.5},
		SearchStrategy: config.ProfileSearchStrategy{
			Mode:          "hybrid",
			RRF:           config.RRFConfig{K: 7, FTSWeight: 0.3, VectorWeight: 0.7},
			CandidatePool: config.CandidatePoolConfig{FTS: 20, Vector: 30},
			MinScore:      -1,
		},
		Schema: config.ProfileSchema{Version: 2, EntityTypes: []string{"decision"}, TopicVocabulary: []string{"security"},
			ClassificationRules: []config.ClassificationRule{{Pattern: "(?i)deploy", Type: "task"}}},
	}
	// A second profile keeps "full" from being the default as the only
	// profile.
	srv := dpkmstest.Start(t, storageutil.NewTestDriver(t), dpkmstest.WithKeys(),
		dpkmstest.WithProfiles(config.ProfileConfig{Profiles: map[string]config.FocusProfile{"full": def, "other": {}}}))
	p, ok, err := roleClient(t, srv, dpkmstest.RoleAdmin).Profile(context.Background(), "full")
	if err != nil || !ok {
		t.Fatalf("Profile(full) = %v, %v", ok, err)
	}
	if got := p.FocusProfile(); !reflect.DeepEqual(got, def) {
		t.Errorf("FocusProfile = %+v\nwant %+v", got, def)
	}
	if _, ok, err := roleClient(t, srv, dpkmstest.RoleAdmin).Profile(context.Background(), "absent"); ok || err != nil {
		t.Errorf("Profile(absent) = %v, %v; want not found, no error", ok, err)
	}
}
