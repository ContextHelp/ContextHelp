package main

import (
	"path/filepath"
	"strings"
	"testing"

	cons "github.com/ideacrafterslabs/ctxt/internal/eval/consolidation"
)

func TestScratchEnvDropsEverythingThatReachesALiveInstance(t *testing.T) {
	t.Setenv("CTXT_INSTANCE", "personal")
	t.Setenv("DPKMS_WORKERS", "9")
	t.Setenv("APS_DATA_PATH", "/live/profiles")
	t.Setenv("XDG_CONFIG_HOME", "/live/config")
	t.Setenv("CH_COOKIE_BRIDGE_PORT", "9377")
	dir := t.TempDir()
	env := strings.Join(scratchEnv(dir), "\n")
	for _, bad := range []string{"CTXT_INSTANCE", "DPKMS_WORKERS", "APS_DATA_PATH", "/live/", "CH_COOKIE"} {
		if strings.Contains(env, bad) {
			t.Errorf("scratch env still holds %q", bad)
		}
	}
	if !strings.Contains(env, "HOME="+filepath.Join(dir, "home")) || !strings.Contains(env, "XDG_DATA_HOME="+filepath.Join(dir, "home")) {
		t.Errorf("HOME and XDG must sit under the scratch dir:\n%s", env)
	}
}

func TestLiveGuardRefusesDefaultInstancePorts(t *testing.T) {
	for _, u := range []string{"http://127.0.0.1:8080", "http://localhost:8081", "http://127.0.0.1:9090"} {
		if liveGuard(u) == nil {
			t.Errorf("%s must be refused", u)
		}
	}
	if err := liveGuard("http://127.0.0.1:52399"); err != nil {
		t.Errorf("a scratch port is fine: %v", err)
	}
}

func TestParseFindRendersObjectsInRankOrder(t *testing.T) {
	out := `{"objects":[{"id":"a","raw_content":"first raw","text_content":"first text"},{"id":"b","raw_content":"second raw"}]}`
	text, ids, err := parseFind(out)
	if err != nil || len(ids) != 2 || ids[0] != "a" {
		t.Fatalf("ids %v err %v", ids, err)
	}
	if !strings.HasPrefix(text, "[1] first text") || !strings.Contains(text, "[2] second raw") {
		t.Errorf("text = %q", text)
	}
	if _, _, err := parseFind("not json"); err == nil {
		t.Error("bad JSON must be an error")
	}
}

func TestComposeScopesByTheTagsOfTheRequestLanguage(t *testing.T) {
	fx := &cons.Fixtures{TopicByID: map[string]cons.Topic{
		"a": {ScopeTags: map[string][]string{"en": {"bridge"}, "fr": {"pont", "viaduc"}}},
		"b": {ScopeTags: map[string][]string{"en": {"tower"}, "fr": {"tour"}}},
	}}
	args := composeArgs(config{}, cons.Request{Topics: []string{"a", "b"}, Lang: "fr", Intent: cons.IntentOverview}, fx, "http://x", "")
	if strings.Join(args, " ") != "compose brief --server http://x --tagged pont,viaduc,tour" {
		t.Errorf("args = %v", args)
	}
	if composeType(cons.IntentTimeline) != "summary" || composeType(cons.IntentOpen) != "brief" {
		t.Error("compose type by intent")
	}
}

func TestCustomSurfaceFillsPlaceholders(t *testing.T) {
	fx := &cons.Fixtures{TopicByID: map[string]cons.Topic{"a": {ScopeTags: map[string][]string{"en": {"x", "y"}}}}}
	args := customArgs("answer {query} --lang {lang} --as {instance} --server {server} --tagged {tags}")(config{},
		cons.Request{Topics: []string{"a"}, Lang: "en", Text: "how tall is it?"}, fx, "http://s", "fr")
	want := []string{"answer", "how tall is it?", "--lang", "en", "--as", "fr", "--server", "http://s", "--tagged", "x,y"}
	if strings.Join(args, "|") != strings.Join(want, "|") {
		t.Errorf("args = %q", args)
	}
}

func TestCustomSurfaceNamesTheStructureOfTheIntent(t *testing.T) {
	want := map[string]string{cons.IntentFact: "answer", cons.IntentOverview: "brief", cons.IntentTimeline: "timeline",
		cons.IntentComparison: "comparison", cons.IntentChanged: "timeline", cons.IntentOpen: "conflicts"}
	for _, intent := range cons.Intents {
		args := customArgs("compose {structure} --about {query}")(config{}, cons.Request{Intent: intent, Text: "q"}, &cons.Fixtures{}, "http://s", "")
		if len(args) != 4 || args[1] != want[intent] {
			t.Errorf("%s: args = %q, want structure %s", intent, args, want[intent])
		}
	}
}

func TestEntryOfMarksHandwrittenLicence(t *testing.T) {
	hw := entryOf(storedDoc{Doc: cons.Doc{ID: "n", Source: cons.SourceHandwritten}, Text: "abc"})
	wk := entryOf(storedDoc{Doc: cons.Doc{ID: "w", Source: cons.SourceWikipedia}, Text: "abc"})
	if hw.License != licenseHand || wk.License != licenseWiki || hw.Chars != 3 {
		t.Errorf("%+v %+v", hw, wk)
	}
}

func TestInstanceNameDefaultsToTheRunLabel(t *testing.T) {
	if got := (config{label: "a"}).instanceName(); got != "a" {
		t.Errorf("instanceName = %q", got)
	}
	if got := (config{label: "a", instanceLabel: "b"}).instanceName(); got != "b" {
		t.Errorf("instanceName = %q", got)
	}
}
