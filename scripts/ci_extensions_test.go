//go:build unix

package scripts

import (
	"archive/zip"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type ciStep struct {
	Name string            `yaml:"name"`
	ID   string            `yaml:"id"`
	If   string            `yaml:"if"`
	Uses string            `yaml:"uses"`
	Run  string            `yaml:"run"`
	With map[string]string `yaml:"with"`
	Env  map[string]string `yaml:"env"`
}

type ciJob struct {
	Needs          yaml.Node         `yaml:"needs"`
	Outputs        map[string]string `yaml:"outputs"`
	TimeoutMinutes int               `yaml:"timeout-minutes"`
	Steps          []ciStep          `yaml:"steps"`
}

type ciWorkflow struct {
	On struct {
		WorkflowCall struct {
			Secrets map[string]struct {
				Required bool `yaml:"required"`
			} `yaml:"secrets"`
		} `yaml:"workflow_call"`
	} `yaml:"on"`
	Env  map[string]string `yaml:"env"`
	Jobs map[string]ciJob  `yaml:"jobs"`
}

func readWorkflow(t *testing.T, rel string) (ciWorkflow, string) {
	t.Helper()
	raw := readRepoFile(t, rel)
	var wf ciWorkflow
	if err := yaml.Unmarshal([]byte(raw), &wf); err != nil {
		t.Fatalf("parse %s: %v", rel, err)
	}
	return wf, raw
}

func (j ciJob) needs() []string {
	var out []string
	switch j.Needs.Kind {
	case yaml.ScalarNode:
		out = append(out, j.Needs.Value)
	case yaml.SequenceNode:
		for _, n := range j.Needs.Content {
			out = append(out, n.Value)
		}
	}
	return out
}

func (j ciJob) step(t *testing.T, name string) (int, ciStep) {
	t.Helper()
	for i, s := range j.Steps {
		if s.Name == name {
			return i, s
		}
	}
	t.Fatalf("no step %q", name)
	return -1, ciStep{}
}

// Every exact pin in mise.toml leaves the toolchain job as an output, and
// the job's own parsing step yields the pinned value: a job reading
// needs.toolchain.outputs.pnpm-version gets mise.toml's pnpm, not "".
func TestCIToolchainJobExportsPins(t *testing.T) {
	wf, _ := readWorkflow(t, ".github/workflows/ci.yml")
	tc, ok := wf.Jobs["toolchain"]
	if !ok {
		t.Fatal("ci.yml has no toolchain job")
	}
	mise := readMise(t)
	pins := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^([a-z]+) = "([^"]+)"$`).FindAllSubmatch(mise, -1) {
		pins[string(m[1])] = string(m[2])
	}
	for _, k := range []string{"go", "node", "pnpm", "gitleaks", "goreleaser"} {
		if pins[k] == "" {
			t.Fatalf("mise.toml has no %s pin", k)
		}
		if got, want := tc.Outputs[k+"-version"], "${{ steps.pins.outputs."+k+"-version }}"; got != want {
			t.Errorf("toolchain output %s-version = %q, want %q", k, got, want)
		}
	}

	_, read := tc.step(t, "Read pins from mise.toml")
	repo := t.TempDir()
	writePinsFile(t, filepath.Join(repo, "mise.toml"), string(mise))
	ghOut := filepath.Join(repo, "github_output")
	out, err := runIn(t, repo, "", []string{"GITHUB_OUTPUT=" + ghOut}, "bash", "-eo", "pipefail", "-c", read.Run)
	if err != nil {
		t.Fatalf("pins step: %v\n%s", err, out)
	}
	got, err := os.ReadFile(ghOut)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"go", "node", "pnpm", "gitleaks", "goreleaser"} {
		if line := k + "-version=" + pins[k] + "\n"; !strings.Contains(string(got), line) {
			t.Errorf("GITHUB_OUTPUT lacks %q:\n%s", line, got)
		}
	}

	// Without a pnpm pin the step fails rather than exporting "".
	noPnpm := regexp.MustCompile(`(?m)^pnpm = ".*"\n`).ReplaceAll(mise, nil)
	writePinsFile(t, filepath.Join(repo, "mise.toml"), string(noPnpm))
	if out, err := runIn(t, repo, "", []string{"GITHUB_OUTPUT=" + ghOut}, "bash", "-eo", "pipefail", "-c", read.Run); err == nil {
		t.Errorf("pins step passed without a pnpm pin:\n%s", out)
	}
}

var shaPinned = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_./-]+@[0-9a-f]{40}$`)

// The extensions job builds against Exo at a pinned commit, fetched with a
// read-only token it checks for first, and runs only actions pinned to a
// full commit SHA (a tag can be moved under the job). Its zip is uploaded
// and the build job waits for it.
func TestCIExtensionsJob(t *testing.T) {
	wf, raw := readWorkflow(t, ".github/workflows/ci.yml")
	ext, ok := wf.Jobs["extensions"]
	if !ok {
		t.Fatal("ci.yml has no extensions job")
	}
	t.Run("needs and Exo ref", func(t *testing.T) { checkExtensionsNeeds(t, wf, ext) })
	t.Run("actions pinned", func(t *testing.T) { checkActionsPinned(t, ext, raw) })
	t.Run("Exo checkout", func(t *testing.T) { checkExoCheckout(t, ext) })
	t.Run("toolchain setup", func(t *testing.T) { checkExtensionsToolchain(t, ext) })
	t.Run("zip uploads", func(t *testing.T) { checkBrowserZipUploads(t, ext) })
	t.Run("e2e", func(t *testing.T) { checkBrowserE2E(t, ext) })
	t.Run("build and release wiring", func(t *testing.T) { checkExtensionsWiring(t, wf) })
	t.Run("browser only", func(t *testing.T) { checkExtensionsBrowserOnly(t, ext) })
}

// The job installs, caches and builds extensions/browser only. The Raycast
// extension is not installed in CI and carries no lockfile, standalone
// workspace or packageManager pin of its own.
func checkExtensionsBrowserOnly(t *testing.T, ext ciJob) {
	t.Helper()
	for _, s := range ext.Steps {
		if strings.Contains(strings.ToLower(s.Name+" "+s.Run), "raycast") {
			t.Errorf("extensions job step %q runs %q; the job covers extensions/browser only", s.Name, s.Run)
		}
	}
	_, pnpm := ext.step(t, "Setup pnpm")
	if strings.Contains(pnpm.With["cache_dependency_path"], "extensions/raycast") {
		t.Errorf("Setup pnpm caches on %q; the job installs no Raycast dependencies", pnpm.With["cache_dependency_path"])
	}
	mk := readRepoFile(t, "Makefile")
	if regexp.MustCompile(`\binstall-raycast-ext\b`).MatchString(mk) {
		t.Error("Makefile still has install-raycast-ext")
	}
	for _, f := range []string{"extensions/raycast/pnpm-lock.yaml", "extensions/raycast/pnpm-workspace.yaml"} {
		if _, err := os.Stat(filepath.Join("..", f)); err == nil {
			t.Errorf("%s exists; Raycast is not installed in CI", f)
		}
	}
	if strings.Contains(readRepoFile(t, "extensions/raycast/package.json"), `"packageManager"`) {
		t.Error("extensions/raycast/package.json names a packageManager; only extensions/browser is pinned")
	}
}

func checkExtensionsNeeds(t *testing.T, wf ciWorkflow, ext ciJob) {
	t.Helper()
	if n := ext.needs(); len(n) != 1 || n[0] != "toolchain" {
		t.Errorf("extensions needs %v, want [toolchain]", n)
	}
	if !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(wf.Env["EXO_REF"]) {
		t.Errorf("workflow env EXO_REF = %q, want a full commit SHA", wf.Env["EXO_REF"])
	}
}

func checkActionsPinned(t *testing.T, ext ciJob, raw string) {
	t.Helper()
	for _, s := range ext.Steps {
		if s.Uses == "" {
			continue
		}
		if !shaPinned.MatchString(s.Uses) {
			t.Errorf("step %q uses %s, not pinned to a full commit SHA", s.Name, s.Uses)
			continue
		}
		if !regexp.MustCompile(`(?m)uses: ` + regexp.QuoteMeta(s.Uses) + ` # v[0-9]+\.[0-9]+\.[0-9]+$`).MatchString(raw) {
			t.Errorf("step %q uses %s without a # vX.Y.Z comment naming the release", s.Name, s.Uses)
		}
	}
}

func checkExoCheckout(t *testing.T, ext ciJob) {
	t.Helper()
	ti, token := ext.step(t, "Check Exo read token")
	if token.Env["EXO_READ_TOKEN"] != "${{ secrets.EXO_READ_TOKEN }}" || !strings.HasPrefix(token.Run, "scripts/ci/require-secret.sh EXO_READ_TOKEN ") {
		t.Errorf("token check step does not run require-secret.sh on secrets.EXO_READ_TOKEN: %+v", token)
	}
	ci, exo := ext.step(t, "Checkout Exo")
	if ci < ti {
		t.Error("Exo is checked out before the token check")
	}
	want := map[string]string{
		"repository":          "exoframework/exo",
		"ref":                 "${{ env.EXO_REF }}",
		"token":               "${{ secrets.EXO_READ_TOKEN }}",
		"path":                "build/exo",
		"persist-credentials": "false",
	}
	for k, v := range want {
		if exo.With[k] != v {
			t.Errorf("Checkout Exo with.%s = %q, want %q", k, exo.With[k], v)
		}
	}
}

func checkExtensionsToolchain(t *testing.T, ext ciJob) {
	t.Helper()
	_, pnpm := ext.step(t, "Setup pnpm")
	if pnpm.With["version"] != "${{ needs.toolchain.outputs.pnpm-version }}" {
		t.Errorf("Setup pnpm version = %q, want the toolchain output", pnpm.With["version"])
	}
	_, node := ext.step(t, "Setup Node")
	if node.With["node-version"] != "${{ needs.toolchain.outputs.node-version }}" {
		t.Errorf("Setup Node node-version = %q, want the toolchain output", node.With["node-version"])
	}
}

// One zip per target the config declares; check-browser-ext-zips
// publishes which, and a declared target without its zip fails there
// and in its upload. Firefox uploads only once it is declared.
func checkBrowserZipUploads(t *testing.T, ext ciJob) {
	t.Helper()
	zi, _ := ext.step(t, "Zip browser extension")
	li, list := ext.step(t, "List browser extension zips")
	if li < zi || list.ID != "zips" || list.Run != "make check-browser-ext-zips" {
		t.Errorf("zips step must follow the zip step, id zips, run make check-browser-ext-zips: %+v", list)
	}
	for browser, cond := range map[string]string{
		"chrome":  "",
		"firefox": "steps.zips.outputs.firefox == 'true'",
	} {
		ui, up := ext.step(t, "Upload browser extension zip ("+browser+")")
		if ui < li {
			t.Errorf("%s upload runs before the zips step", browser)
		}
		if up.If != cond {
			t.Errorf("%s upload if = %q, want %q", browser, up.If, cond)
		}
		checkZipUploadWith(t, browser, up)
	}
}

func checkZipUploadWith(t *testing.T, browser string, up ciStep) {
	t.Helper()
	for k, v := range map[string]string{
		"name":              "ctxt-browser-" + browser,
		"path":              "extensions/browser/.exo/ctxt-browser-*-" + browser + "*.zip",
		"retention-days":    "14",
		"if-no-files-found": "error",
		// .exo/ is hidden; without this the glob matches nothing.
		"include-hidden-files": "true",
	} {
		if up.With[k] != v {
			t.Errorf("%s upload with.%s = %q, want %q", browser, k, up.With[k], v)
		}
	}
}

// The e2e suite runs after the zip, in Playwright's Chromium (installed
// with its OS packages), against a dpkms built from this checkout with the
// pinned Go: e2e-browser-ext builds bin/dpkms and hands it over as DPKMS_BIN.
// The job has a timeout, so a hung server start or browser cannot hold a
// runner for the platform's six-hour default.
func checkBrowserE2E(t *testing.T, ext ciJob) {
	t.Helper()
	if ext.TimeoutMinutes <= 0 || ext.TimeoutMinutes > 60 {
		t.Errorf("extensions job timeout-minutes = %d, want 1..60", ext.TimeoutMinutes)
	}
	zi, _ := ext.step(t, "Zip browser extension")
	gi, goSetup := ext.step(t, "Setup Go")
	if goSetup.With["go-version"] != "${{ needs.toolchain.outputs.go-version }}" {
		t.Errorf("Setup Go go-version = %q, want the toolchain output", goSetup.With["go-version"])
	}
	di, drop := ext.step(t, "Drop local-path replaces")
	ci, chromium := ext.step(t, "Install Playwright Chromium")
	ei, e2e := ext.step(t, "E2E browser extension")
	if drop.Run != "make ci-drop-replaces" || chromium.Run != "make install-browser-ext-chromium" || e2e.Run != "make e2e-browser-ext" {
		t.Errorf("e2e steps run %q, %q, %q; want make ci-drop-replaces, install-browser-ext-chromium, e2e-browser-ext", drop.Run, chromium.Run, e2e.Run)
	}
	if zi >= ei || gi >= di || di >= ei || ci >= ei {
		t.Errorf("e2e must run after the zip, Setup Go, dropping replaces and the Chromium install (steps %d %d %d %d, e2e %d)", zi, gi, di, ci, ei)
	}

	mk := readRepoFile(t, "Makefile")
	for target, want := range map[string]string{
		"install-browser-ext-chromium": "exec playwright install --with-deps chromium",
		"e2e-browser-ext":              "DPKMS_BIN=$(CURDIR)/$(DPKMS_BINARY) EXO_PUBLIC_CTXT_SERVER_URL=$(BROWSER_EXT_E2E_SERVER_URL) $(PNPM) run e2e --mode production",
	} {
		m := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(target) + `:(.*)\n((?:\t.*\n)+)`).FindStringSubmatch(mk)
		if m == nil {
			t.Errorf("Makefile has no recipe for %s", target)
			continue
		}
		if !strings.Contains(m[2], want) {
			t.Errorf("%s recipe does not run %q:\n%s", target, want, m[2])
		}
		if target == "e2e-browser-ext" && !strings.Contains(m[1], "build-dpkms") {
			t.Errorf("e2e-browser-ext does not depend on build-dpkms: %q", m[1])
		}
	}
}

func checkExtensionsWiring(t *testing.T, wf ciWorkflow) {
	t.Helper()
	found := false
	for _, n := range wf.Jobs["build"].needs() {
		found = found || n == "extensions"
	}
	if !found {
		t.Errorf("build needs %v, missing extensions", wf.Jobs["build"].needs())
	}

	// release.yml runs ci.yml as a called workflow, where a secret exists
	// only when the caller passes it.
	if _, ok := wf.On.WorkflowCall.Secrets["EXO_READ_TOKEN"]; !ok {
		t.Error("ci.yml workflow_call declares no EXO_READ_TOKEN secret")
	}
	rel := readRepoFile(t, ".github/workflows/release.yml")
	if !strings.Contains(rel, "EXO_READ_TOKEN: ${{ secrets.EXO_READ_TOKEN }}") {
		t.Error("release.yml does not pass EXO_READ_TOKEN to ci.yml")
	}
}

// A missing secret fails the step with a GitHub error annotation naming
// it and how to provide it; a present one passes without being echoed.
func TestRequireSecret(t *testing.T) {
	script, err := filepath.Abs(filepath.Join("ci", "require-secret.sh"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	hint := "an owner adds a read-only token for the Exo repository"

	out, err := runIn(t, dir, "", nil, script, "EXO_READ_TOKEN", hint)
	if err == nil {
		t.Fatalf("unset secret passed:\n%s", out)
	}
	if !strings.Contains(out, "::error") || !strings.Contains(out, "EXO_READ_TOKEN") || !strings.Contains(out, hint) {
		t.Errorf("failure is not an annotation naming the secret and the fix:\n%s", out)
	}

	if out, err := runIn(t, dir, "", []string{"EXO_READ_TOKEN="}, script, "EXO_READ_TOKEN", hint); err == nil {
		t.Errorf("empty secret passed:\n%s", out)
	}

	out, err = runIn(t, dir, "", []string{"EXO_READ_TOKEN=s3cr3t-value"}, script, "EXO_READ_TOKEN", hint)
	if err != nil {
		t.Fatalf("set secret refused: %v\n%s", err, out)
	}
	if strings.Contains(out, "s3cr3t-value") {
		t.Errorf("secret value echoed:\n%s", out)
	}

	if out, err := runIn(t, dir, "", nil, script); err == nil {
		t.Errorf("no arguments passed:\n%s", out)
	}
}

// A local run without an Exo checkout stops before installing anything and
// says where to get the commit CI builds against.
func TestPrereqExo(t *testing.T) {
	script, err := filepath.Abs(filepath.Join("ci", "prereq.sh"))
	if err != nil {
		t.Fatal(err)
	}
	wf, _ := readWorkflow(t, ".github/workflows/ci.yml")
	ref := wf.Env["EXO_REF"]
	if ref == "" {
		t.Fatal("ci.yml has no EXO_REF")
	}
	dir := t.TempDir()

	for name, env := range map[string][]string{
		"unset":          nil,
		"empty":          {"EXO_LOCAL="},
		"not a checkout": {"EXO_LOCAL=" + dir},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := runIn(t, dir, "", env, script, "exo")
			if err == nil {
				t.Fatalf("missing Exo checkout passed:\n%s", out)
			}
			if !strings.Contains(out, "NOT RUN") || !strings.Contains(out, ref) || !strings.Contains(out, "exoframework/exo") {
				t.Errorf("message does not say how to check out Exo at %s:\n%s", ref, out)
			}
		})
	}

	exo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(exo, "packages", "cli"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := runIn(t, dir, "", []string{"EXO_LOCAL=" + exo}, script, "exo"); err != nil {
		t.Errorf("Exo checkout refused: %v\n%s", err, out)
	}
}

// check-browser-ext-zips reads exo zip --json and exo check --json: every
// declared target zipped, under a name its upload glob matches, with LICENSE
// and THIRD_PARTY_NOTICES.txt at the zip root, and passed exo check
// --strict; chrome always among them, and no target the workflow has no
// upload for. GITHUB_OUTPUT gets <browser>=true or false for each uploaded
// browser.
func TestBrowserExtZips(t *testing.T) {
	for _, tool := range []string{"jq", "unzip"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not on PATH")
		}
	}
	script, err := filepath.Abs(filepath.Join("ci", "browser-ext-zips.sh"))
	if err != nil {
		t.Fatal(err)
	}
	chrome := zipTarget{"chrome", "ctxt-browser-0.1.0-chrome-development.zip", true, true, nil}
	firefox := zipTarget{"firefox", "ctxt-browser-0.1.0-firefox-development.zip", true, true, nil}
	firefoxWith := func(files ...string) zipTarget {
		f := firefox
		f.files = files
		return f
	}

	both := []zipTarget{chrome, firefox}
	edge := zipTarget{"edge", "ctxt-browser-0.1.0-edge.zip", true, true, nil}

	t.Run("chrome only", func(t *testing.T) {
		out := checkBrowserExtZipsPass(t, script, []zipTarget{chrome}, checksOf(chrome), "chrome=true\n", "firefox=false\n")
		if !strings.Contains(out, "ok: chrome checked (strict)") {
			t.Errorf("no per-target check line:\n%s", out)
		}
	})
	t.Run("chrome and firefox", func(t *testing.T) {
		out := checkBrowserExtZipsPass(t, script, both, checksOf(both...), "chrome=true\n", "firefox=true\n")
		if !strings.Contains(out, "ok: firefox checked (strict)") {
			t.Errorf("no per-target check line:\n%s", out)
		}
	})
	for name, tc := range map[string]struct {
		targets []zipTarget
		checks  []zipCheck
		want    string
	}{
		"firefox failed":       {[]zipTarget{chrome, {"firefox", "x.zip", false, false, nil}}, checksOf(both...), "firefox"},
		"firefox zip missing":  {[]zipTarget{chrome, {"firefox", firefox.file, true, false, nil}}, checksOf(both...), "firefox"},
		"name misses the glob": {[]zipTarget{chrome, {"firefox", "ctxt-browser-0.1.0-ff.zip", true, true, nil}}, checksOf(both...), "ctxt-browser-*-firefox*.zip"},
		"no chrome":            {[]zipTarget{firefox}, checksOf(firefox), "chrome"},
		"no upload for target": {[]zipTarget{chrome, edge}, checksOf(chrome, edge), "edge"},
		"no targets":           {nil, []zipCheck{}, "no targets"},
		"no LICENSE":           {[]zipTarget{chrome, firefoxWith("manifest.json", "THIRD_PARTY_NOTICES.txt")}, checksOf(both...), "firefox zip lacks LICENSE"},
		"no notices":           {[]zipTarget{chrome, firefoxWith("manifest.json", "LICENSE")}, checksOf(both...), "firefox zip lacks THIRD_PARTY_NOTICES.txt"},
		"LICENSE not at root":  {[]zipTarget{chrome, firefoxWith("manifest.json", "public/LICENSE", "THIRD_PARTY_NOTICES.txt")}, checksOf(both...), "firefox zip lacks LICENSE"},
		"not a zip":            {[]zipTarget{chrome, firefoxWith([]string{}...)}, checksOf(both...), "not a readable zip"},
		"firefox not checked":  {both, checksOf(chrome), "firefox was not checked"},
		"firefox check failed": {both, []zipCheck{{"chrome", true, true}, {"firefox", false, true}}, "firefox failed exo check"},
		"check not strict":     {both, []zipCheck{{"chrome", true, true}, {"firefox", true, false}}, "firefox was not checked with --strict"},
		"no check report":      {both, nil, "check.json not found"},
	} {
		t.Run(name, func(t *testing.T) { checkBrowserExtZipsFail(t, script, tc.targets, tc.checks, tc.want) })
	}
	t.Run("bad input", func(t *testing.T) { checkBrowserExtZipsBadInput(t, script) })
}

// zipTarget is one entry of exo zip --json and, when write is set, the zip
// it names.
type zipTarget struct {
	browser, file string
	ok, write     bool
	// Zip entries; nil means the full set a build ships.
	files []string
}

// zipCheck is one entry of exo check --json.
type zipCheck struct {
	browser    string
	ok, strict bool
}

// checksOf reports every target checked, passed and strict.
func checksOf(targets ...zipTarget) []zipCheck {
	cs := make([]zipCheck, 0, len(targets))
	for _, tg := range targets {
		cs = append(cs, zipCheck{tg.browser, true, true})
	}
	return cs
}

// runBrowserExtZips writes targets' zips and their exo zip --json, and
// checks as exo check --json unless nil, runs script on both, and returns
// its output and what it wrote to GITHUB_OUTPUT.
func runBrowserExtZips(t *testing.T, script string, targets []zipTarget, checks []zipCheck) (string, string, error) {
	t.Helper()
	dir := t.TempDir()
	entries := make([]string, 0, len(targets))
	for _, tg := range targets {
		entries = append(entries, writeZipTarget(t, dir, tg))
	}
	js := filepath.Join(dir, "zip.json")
	if err := os.WriteFile(js, []byte("["+strings.Join(entries, ",")+"]"), 0o644); err != nil {
		t.Fatal(err)
	}
	cj := filepath.Join(dir, "check.json")
	if checks != nil {
		writeCheckReport(t, cj, checks)
	}
	gho := filepath.Join(dir, "github_output")
	out, err := runIn(t, dir, "", []string{"GITHUB_OUTPUT=" + gho}, script, js, cj)
	got, _ := os.ReadFile(gho)
	return out, string(got), err
}

// writeZipTarget writes tg's zip under dir when tg.write is set and
// returns tg's exo zip --json entry.
func writeZipTarget(t *testing.T, dir string, tg zipTarget) string {
	t.Helper()
	zip := filepath.Join(dir, tg.file)
	if tg.write {
		files := tg.files
		if files == nil {
			files = []string{"manifest.json", "LICENSE", "THIRD_PARTY_NOTICES.txt"}
		}
		writeZip(t, zip, files)
	}
	e := `{"target":"` + tg.browser + `-mv3-development","browser":"` + tg.browser + `","ok":` + strconv.FormatBool(tg.ok)
	if tg.ok {
		e += `,"zipPath":"` + zip + `"`
	} else {
		e += `,"error":"boom"`
	}
	return e + "}"
}

// writeCheckReport writes checks as exo check --json at path.
func writeCheckReport(t *testing.T, path string, checks []zipCheck) {
	t.Helper()
	entries := make([]string, 0, len(checks))
	for _, c := range checks {
		entries = append(entries, `{"target":"`+c.browser+`-mv3-development","browser":"`+c.browser+`","ok":`+
			strconv.FormatBool(c.ok)+`,"strict":`+strconv.FormatBool(c.strict)+`,"errors":[],"warnings":[]}`)
	}
	if err := os.WriteFile(path, []byte("["+strings.Join(entries, ",")+"]"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// checkBrowserExtZipsPass runs the script, wants it to pass with every
// wantLines line in GITHUB_OUTPUT, and returns its output.
func checkBrowserExtZipsPass(t *testing.T, script string, targets []zipTarget, checks []zipCheck, wantLines ...string) string {
	t.Helper()
	out, gho, err := runBrowserExtZips(t, script, targets, checks)
	if err != nil {
		t.Fatalf("refused: %v\n%s", err, out)
	}
	for _, line := range wantLines {
		if !strings.Contains(gho, line) {
			t.Errorf("GITHUB_OUTPUT = %q", gho)
			break
		}
	}
	return out
}

func checkBrowserExtZipsFail(t *testing.T, script string, targets []zipTarget, checks []zipCheck, want string) {
	t.Helper()
	out, _, err := runBrowserExtZips(t, script, targets, checks)
	if err == nil {
		t.Fatalf("passed:\n%s", out)
	}
	if !strings.Contains(out, "::error") || !strings.Contains(out, want) {
		t.Errorf("failure is not an annotation naming %q:\n%s", want, out)
	}
}

// An absent or malformed zip.json or check.json, or a missing argument,
// fails the script.
func checkBrowserExtZipsBadInput(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	zj := filepath.Join(dir, "zip.json")
	chrome := writeZipTarget(t, dir, zipTarget{"chrome", "ctxt-browser-0.1.0-chrome-development.zip", true, true, nil})
	if err := os.WriteFile(zj, []byte("["+chrome+"]"), 0o644); err != nil {
		t.Fatal(err)
	}
	cj := filepath.Join(dir, "check.json")
	writeCheckReport(t, cj, []zipCheck{{"chrome", true, true}})
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte("- Preparing...\n["), 0o644); err != nil {
		t.Fatal(err)
	}
	absent := filepath.Join(dir, "absent.json")
	for name, args := range map[string][]string{
		"absent zip.json":    {absent, cj},
		"malformed zip.json": {bad, cj},
		"malformed check":    {zj, bad},
		"zip.json only":      {zj},
		"no arguments":       nil,
	} {
		if out, err := runIn(t, dir, "", nil, append([]string{script}, args...)...); err == nil {
			t.Errorf("%s passed:\n%s", name, out)
		}
	}
	if out, err := runIn(t, dir, "", nil, script, zj, cj); err != nil {
		t.Errorf("well-formed input refused: %v\n%s", err, out)
	}
}

// exo check runs over every exo.config.ts target in every mode (package
// scripts name no browser), always --strict; CI's check step keeps the
// per-target report for check-browser-ext-zips and checks firefox by name.
func TestBrowserExtCheckScripts(t *testing.T) {
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if err := json.Unmarshal([]byte(readRepoFile(t, "extensions/browser/package.json")), &pkg); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"check":         "exo check --strict --mode development",
		"check:dev":     "exo check --strict --mode development",
		"check:staging": "exo check --strict --mode staging",
		"check:prod":    "exo check --strict --mode production",
	} {
		if got := pkg.Scripts[name]; got != want {
			t.Errorf("package.json scripts.%s = %q, want %q", name, got, want)
		}
	}

	mk := readRepoFile(t, "Makefile")
	recipe := func(target string) string {
		m := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(target) + `:.*\n((?:\t.*\n)+)`).FindStringSubmatch(mk)
		if m == nil {
			t.Fatalf("Makefile has no recipe for %s", target)
		}
		return m[1]
	}
	check := recipe("check-browser-ext")
	for _, want := range []string{"run --silent check --json >.exo/check.json", "exec exo check firefox --strict --mode development"} {
		if !strings.Contains(check, want) {
			t.Errorf("check-browser-ext recipe does not run %q:\n%s", want, check)
		}
	}
	if zips := recipe("check-browser-ext-zips"); !strings.Contains(zips, "/.exo/zip.json $(BROWSER_EXT)/.exo/check.json") {
		t.Errorf("check-browser-ext-zips does not pass zip.json and check.json:\n%s", zips)
	}

	wf, _ := readWorkflow(t, ".github/workflows/ci.yml")
	ext := wf.Jobs["extensions"]
	ci, c := ext.step(t, "Check browser extension")
	ti, _ := ext.step(t, "Test browser extension")
	if c.Run != "make check-browser-ext" || ci > ti {
		t.Errorf("check step must run make check-browser-ext before the tests: %+v", c)
	}
}

// writeZip writes a zip at path holding one small entry per name; an empty
// list writes a file that is not a zip.
func writeZip(t *testing.T, path string, names []string) {
	t.Helper()
	if len(names) == 0 {
		if err := os.WriteFile(path, []byte("PK"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, n := range names {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(n + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}
