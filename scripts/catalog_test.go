package scripts

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// catalogDirs are the contribution trees whose entries carry a catalog.json.
var catalogDirs = []string{"extensions", "skills"}

// sharedPackages holds code extensions share. It is no contribution itself, so
// it has no catalog.json (docs/catalog-spec.md).
var sharedPackages = filepath.Join("extensions", "packages")

// contributionDirs returns every <tree>/<slug> directory under the repo root.
func contributionDirs(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, tree := range catalogDirs {
		entries, err := os.ReadDir(filepath.Join("..", tree))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.IsDir() && filepath.Join(tree, e.Name()) != sharedPackages {
				out = append(out, filepath.Join("..", tree, e.Name()))
			}
		}
	}
	if len(out) == 0 {
		t.Fatal("no contributions found under extensions/ or skills/")
	}
	return out
}

// catalogSchema compiles .github/catalog.schema.json.
func catalogSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	f, err := os.Open(filepath.Join("..", ".github", "catalog.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	schemaDoc, err := jsonschema.UnmarshalJSON(f)
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("catalog.schema.json", schemaDoc); err != nil {
		t.Fatal(err)
	}
	schema, err := c.Compile("catalog.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	return schema
}

// TestCatalogEntriesMatchSchema validates every extensions/<slug>/catalog.json
// and skills/<slug>/catalog.json against .github/catalog.schema.json.
func TestCatalogEntriesMatchSchema(t *testing.T) {
	schema := catalogSchema(t)

	for _, dir := range contributionDirs(t) {
		p := filepath.Join(dir, "catalog.json")
		rel, _ := filepath.Rel("..", p)
		t.Run(filepath.ToSlash(rel), func(t *testing.T) {
			raw, err := os.Open(p) // #nosec G304 -- repo file
			if err != nil {
				t.Fatalf("every contribution needs a catalog.json: %v", err)
			}
			defer func() { _ = raw.Close() }()
			inst, err := jsonschema.UnmarshalJSON(raw)
			if err != nil {
				t.Fatal(err)
			}
			if err := schema.Validate(inst); err != nil {
				t.Fatalf("%s: %v", filepath.ToSlash(rel), err)
			}
		})
	}
}

// TestCatalogSchemaRejectsInvalidEntry guards the validator itself: a valid
// entry mutated to break the schema must fail, so a schema loosened by mistake
// cannot pass every real entry silently.
func TestCatalogSchemaRejectsInvalidEntry(t *testing.T) {
	schema := catalogSchema(t)
	valid := func() map[string]any {
		return map[string]any{
			"name":        "Example",
			"slug":        "example",
			"description": "Example entry.",
			"category":    "extensions",
			"author":      map[string]any{"name": "Example"},
			"version":     "1.0.0",
			"requires":    map[string]any{"ctxt": true},
			"tags":        []any{"example"},
		}
	}
	if err := schema.Validate(valid()); err != nil {
		t.Fatalf("baseline entry must be valid: %v", err)
	}
	cases := map[string]func(m map[string]any){
		"missing slug":     func(m map[string]any) { delete(m, "slug") },
		"unknown key":      func(m map[string]any) { m["entrypoint"] = "index.js" },
		"bad slug":         func(m map[string]any) { m["slug"] = "Not A Slug" },
		"bad version":      func(m map[string]any) { m["version"] = "1.0" },
		"ctxt not true":    func(m map[string]any) { m["requires"] = map[string]any{"ctxt": false} },
		"unknown category": func(m map[string]any) { m["category"] = "plugins" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			m := valid()
			mutate(m)
			if err := schema.Validate(m); err == nil {
				t.Fatal("schema accepted an invalid entry")
			}
		})
	}
}

// TestNoContributionManifestJSON fails if any file named manifest.json is
// left under extensions/ or skills/: the contribution format is catalog.json.
func TestNoContributionManifestJSON(t *testing.T) {
	for _, tree := range catalogDirs {
		found, err := findManifestJSON(filepath.Join("..", tree))
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range found {
			t.Errorf("%s: rename to catalog.json (docs/catalog-spec.md)", p)
		}
	}
}

// buildDirs are generated/dependency directory names never authored by hand.
var buildDirs = map[string]bool{"node_modules": true, "dist": true, "build": true}

// findManifestJSON lists manifest.json files under root, skipping dependency,
// build output and hidden tool directories (.exo, .output, ...).
func findManifestJSON(root string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && p != root && (buildDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
			return filepath.SkipDir
		}
		if !d.IsDir() && d.Name() == "manifest.json" {
			out = append(out, p)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk %s: %w", root, err)
	}
	return out, nil
}

// TestFindManifestJSONSkipsBuildOutput: build and dependency trees (a browser
// extension build emits a Chrome manifest.json) are ignored; a manifest.json
// in the contribution itself is still reported.
func TestFindManifestJSONSkipsBuildOutput(t *testing.T) {
	root := t.TempDir()
	write := func(rel string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("browser/manifest.json")
	write("browser/src/manifest.json")
	write("browser/node_modules/pkg/manifest.json")
	write("browser/.exo/dist-chrome-mv3-development/manifest.json")
	write("browser/.output/chrome-mv3/manifest.json")
	write("browser/dist/manifest.json")
	write("browser/build/manifest.json")

	got, err := findManifestJSON(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		filepath.Join(root, "browser", "manifest.json"),
		filepath.Join(root, "browser", "src", "manifest.json"),
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}
