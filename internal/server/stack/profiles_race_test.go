package stack

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
	kitbus "hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// profileStack builds a private stack over an instance config file
// holding profiles, loaded through the loader options dpkms serve uses,
// so the profile event subscriber's edits and Reload reach the served
// profiles. It returns the stack and the file.
func profileStack(t *testing.T, profiles map[string]config.FocusProfile) *Stack {
	t.Helper()
	st, _ := profileStackFile(t, profiles, nil)
	return st
}

func profileStackFile(t *testing.T, profiles map[string]config.FocusProfile, hub kitbus.Bus) (*Stack, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "dpkms.yaml")
	writeProfiles(t, path, profiles)
	opts, err := config.LoadOptions("dpkms", "", []string{path}, nil)
	if err != nil {
		t.Fatalf("LoadOptions: %v", err)
	}
	cfg := stubProviders(&config.Config{})
	access, err := ResolveInboundAuth(cfg, false)
	if err != nil {
		t.Fatalf("ResolveInboundAuth: %v", err)
	}
	if hub == nil {
		hub = kitbus.New()
	}
	st, err := Build(Inputs{
		Config:        cfg,
		Driver:        storageutil.NewTestDriver(t),
		Access:        access,
		PolicyBus:     hub,
		ConfigPath:    path,
		ConfigOptions: &opts,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	t.Cleanup(st.Close)
	// Closing the bus waits for the subscriber's handlers still in
	// flight, so none writes the config after the temp dir is removed.
	t.Cleanup(func() { _ = st.Bus.Close(context.Background()) })
	return st, path
}

// writeProfiles writes the instance config file: a data dir in the
// file's directory and the profile section.
func writeProfiles(t *testing.T, path string, profiles map[string]config.FocusProfile) {
	t.Helper()
	doc := map[string]any{
		"storage": map[string]any{"data_dir": filepath.Join(filepath.Dir(path), "data")},
	}
	if profiles != nil {
		doc["profile"] = map[string]any{"profiles": profiles}
	}
	raw, err := yaml.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// listProfiles fetches GET /api/v1/profiles as the private owner.
func listProfiles(t *testing.T, st *Stack) []service.Profile {
	t.Helper()
	rec := httptest.NewRecorder()
	st.Router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/profiles", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("GET /profiles = %d: %s", rec.Code, rec.Body.String())
		return nil
	}
	var out []service.Profile
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Errorf("decode: %v", err)
	}
	return out
}

func publishProfile(t *testing.T, st *Stack, topic string, p events.ProfilePayload) {
	t.Helper()
	if err := st.Bus.Publish(context.Background(), kitbus.NewEvent(kitbus.Topic(topic), "test", p)); err != nil {
		t.Errorf("publish %s: %v", topic, err)
	}
}

// GET /profiles called while profile events rewrite the instance's
// profiles never reads the map the subscriber is writing (run with
// -race), and serves the subscriber's latest definition.
func TestProfilesReadWhileSubscriberWrites(t *testing.T) {
	st := profileStack(t, map[string]config.FocusProfile{
		"alice": {Description: "start"},
	})

	const rounds = 50
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := range rounds {
			dept := "eng"
			if i%2 == 1 {
				dept = "ops"
			}
			publishProfile(t, st, "aps.profile.updated", events.ProfilePayload{ID: "alice", Name: "Alice", Department: dept})
			publishProfile(t, st, "aps.profile.created", events.ProfilePayload{ID: "bob", Name: "Bob", Department: "eng"})
			publishProfile(t, st, "aps.profile.deleted", events.ProfilePayload{ID: "bob"})
		}
	}()
	go func() {
		defer wg.Done()
		for range rounds {
			listProfiles(t, st)
		}
	}()
	wg.Wait()

	// The handlers run asynchronously and in no set order, so an earlier
	// update still in flight may land after the final one: publish it
	// again on each poll. Every earlier event lands at most once.
	final := events.ProfilePayload{ID: "alice", Name: "Alice", Department: "legal", Description: "final"}
	waitForProfile(t, st, "alice", "final", func() { publishProfile(t, st, "aps.profile.updated", final) })
}

// A profile the subscriber creates on an instance that started with
// none is served at once.
func TestProfilesServeSubscriberCreate(t *testing.T) {
	st := profileStack(t, nil)
	publishProfile(t, st, "aps.profile.created", events.ProfilePayload{ID: "carol", Name: "Carol", Department: "eng", Description: "new"})
	waitForProfile(t, st, "carol", "new", nil)
}

// waitForProfile polls GET /profiles until slug carries description,
// calling each (when set) before every poll.
func waitForProfile(t *testing.T, st *Stack, slug, description string, each func()) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if each != nil {
			each()
		}
		for _, p := range listProfiles(t, st) {
			if p.Slug == slug && p.Description == description {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET /profiles never served %s with description %q", slug, description)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
