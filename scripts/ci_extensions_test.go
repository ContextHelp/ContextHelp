//go:build unix

package scripts

import (
	"archive/zip"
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
	Needs   yaml.Node         `yaml:"needs"`
	Outputs map[string]string `yaml:"outputs"`
	Steps   []ciStep          `yaml:"steps"`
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
	t.Run("build and release wiring", func(t *testing.T) { checkExtensionsWiring(t, wf) })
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
	} {
		if up.With[k] != v {
			t.Errorf("%s upload with.%s = %q, want %q", browser, k, up.With[k], v)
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

// check-browser-ext-zips reads exo zip --json: every declared target zipped,
// under a name its upload glob matches, with LICENSE and
// THIRD_PARTY_NOTICES.txt at the zip root, chrome always among them, and no
// target the workflow has no upload for. GITHUB_OUTPUT gets <browser>=true
// or false for each uploaded browser.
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

	t.Run("chrome only", func(t *testing.T) {
		checkBrowserExtZipsPass(t, script, []zipTarget{chrome}, "chrome=true\n", "firefox=false\n")
	})
	t.Run("chrome and firefox", func(t *testing.T) {
		checkBrowserExtZipsPass(t, script, []zipTarget{chrome, firefox}, "chrome=true\n", "firefox=true\n")
	})
	for name, tc := range map[string]struct {
		targets []zipTarget
		want    string
	}{
		"firefox failed":       {[]zipTarget{chrome, {"firefox", "x.zip", false, false, nil}}, "firefox"},
		"firefox zip missing":  {[]zipTarget{chrome, {"firefox", firefox.file, true, false, nil}}, "firefox"},
		"name misses the glob": {[]zipTarget{chrome, {"firefox", "ctxt-browser-0.1.0-ff.zip", true, true, nil}}, "ctxt-browser-*-firefox*.zip"},
		"no chrome":            {[]zipTarget{firefox}, "chrome"},
		"no upload for target": {[]zipTarget{chrome, {"edge", "ctxt-browser-0.1.0-edge.zip", true, true, nil}}, "edge"},
		"no targets":           {nil, "no targets"},
		"no LICENSE":           {[]zipTarget{chrome, firefoxWith("manifest.json", "THIRD_PARTY_NOTICES.txt")}, "firefox zip lacks LICENSE"},
		"no notices":           {[]zipTarget{chrome, firefoxWith("manifest.json", "LICENSE")}, "firefox zip lacks THIRD_PARTY_NOTICES.txt"},
		"LICENSE not at root":  {[]zipTarget{chrome, firefoxWith("manifest.json", "public/LICENSE", "THIRD_PARTY_NOTICES.txt")}, "firefox zip lacks LICENSE"},
		"not a zip":            {[]zipTarget{chrome, firefoxWith([]string{}...)}, "not a readable zip"},
	} {
		t.Run(name, func(t *testing.T) { checkBrowserExtZipsFail(t, script, tc.targets, tc.want) })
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

// runBrowserExtZips writes targets' zips and their exo zip --json, runs
// script on it, and returns its output and what it wrote to GITHUB_OUTPUT.
func runBrowserExtZips(t *testing.T, script string, targets []zipTarget) (string, string, error) {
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
	gho := filepath.Join(dir, "github_output")
	out, err := runIn(t, dir, "", []string{"GITHUB_OUTPUT=" + gho}, script, js)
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

func checkBrowserExtZipsPass(t *testing.T, script string, targets []zipTarget, wantLines ...string) {
	t.Helper()
	out, gho, err := runBrowserExtZips(t, script, targets)
	if err != nil {
		t.Fatalf("refused: %v\n%s", err, out)
	}
	for _, line := range wantLines {
		if !strings.Contains(gho, line) {
			t.Errorf("GITHUB_OUTPUT = %q", gho)
			return
		}
	}
}

func checkBrowserExtZipsFail(t *testing.T, script string, targets []zipTarget, want string) {
	t.Helper()
	out, _, err := runBrowserExtZips(t, script, targets)
	if err == nil {
		t.Fatalf("passed:\n%s", out)
	}
	if !strings.Contains(out, "::error") || !strings.Contains(out, want) {
		t.Errorf("failure is not an annotation naming %q:\n%s", want, out)
	}
}

// An absent or malformed zip.json, or none at all, fails the script.
func checkBrowserExtZipsBadInput(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if out, err := runIn(t, dir, "", nil, script, filepath.Join(dir, "absent.json")); err == nil {
		t.Errorf("absent zip.json passed:\n%s", out)
	}
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte("- Preparing...\n["), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := runIn(t, dir, "", nil, script, bad); err == nil {
		t.Errorf("malformed zip.json passed:\n%s", out)
	}
	if out, err := runIn(t, dir, "", nil, script); err == nil {
		t.Errorf("no arguments passed:\n%s", out)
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
