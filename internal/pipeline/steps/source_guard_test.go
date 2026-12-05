package steps

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const storagePath = "github.com/ideacrafterslabs/ctxt/internal/storage"

// guardImporter resolves the storage package from source, so a value of
// its KnowledgeObject type is known for what it is; every other import is
// an empty stand-in, enough to type the code that names it.
type guardImporter struct {
	fset *token.FileSet
	pkgs map[string]*types.Package
}

func (g *guardImporter) Import(p string) (*types.Package, error) {
	if pkg, ok := g.pkgs[p]; ok {
		return pkg, nil
	}
	pkg := types.NewPackage(p, path.Base(p))
	if p == storagePath {
		g.pkgs[p] = pkg // a cycle in the real tree must not recurse
		files, err := parseDir(g.fset, "../../storage")
		if err != nil {
			return nil, err
		}
		conf := types.Config{Importer: g, Error: func(error) {}, FakeImportC: true}
		checked, _ := conf.Check(p, g.fset, files, nil)
		g.pkgs[p] = checked
		return checked, nil
	}
	pkg.MarkComplete()
	g.pkgs[p] = pkg
	return pkg, nil
}

func parseDir(fset *token.FileSet, dir string) ([]*ast.File, error) {
	names, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, err
	}
	var files []*ast.File
	for _, n := range names {
		if strings.HasSuffix(n, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, n, nil, 0)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, nil
}

// sourceReaders are the steps that read draft.Source as a label: a file
// extension, a URL to match or fetch, a name to show, text for a log line
// or a hash. Each is named by file and function, and none opens it as a
// path. A step that reads Source anywhere else fails
// TestNoStepReadsDraftSource until it reads its media through
// pipeline.MediaPath, or, if it only needs the label, is named here with
// what it does with it.
var sourceReaders = map[string]string{
	"content_type_router.go:Run":                 "extension and URL matching",
	"csv_parser.go:Run":                          "extension (.tsv)",
	"enclosure_fetcher.go:enclosureURLFromDraft": "the enclosure URL to fetch",
	"externalize.go:Run":                         "dedup hash label",
	"feed_fetcher.go:Run":                        "the feed URL",
	"filereader.go:originalName":                 "display name",
	"formatdetector.go:Run":                      "extension",
	"github_repo_fetcher.go:Run":                 "repository URL, error text",
	"htmlcleaner.go:Run":                         "log text",
	"ibr_fetcher.go:Run":                         "the URL to fetch",
	"language_detector.go:Run":                   "extension",
	"structured_metadata.go:inferSourceType":     "extension and URL matching",
	"subtitle_importer.go:Run":                   "subtitle file extension hint",
	"url_fetcher.go:Run":                         "the URL to fetch, log text",
	"youtube_captions.go:youtubeURLFromDraft":    "the YouTube video URL to fetch captions for",
}

// readsOfDraftSource type-checks files (name -> source, parsed already as
// asts) and returns "file:func" for every function that reads the Source
// field of a storage.KnowledgeObject, a pointer to one, or a value of it,
// whatever the variable is called and whatever it is passed to or stored
// in. Assigning to the field is not a read.
func readsOfDraftSource(fset *token.FileSet, files map[string]*ast.File) []string {
	var asts []*ast.File
	var names []string
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		asts = append(asts, files[n])
	}
	info := &types.Info{Selections: map[*ast.SelectorExpr]*types.Selection{}}
	conf := types.Config{Importer: &guardImporter{fset: fset, pkgs: map[string]*types.Package{}}, Error: func(error) {}, FakeImportC: true}
	_, _ = conf.Check("steps", fset, asts, info) // errors from the stand-in imports are expected

	found := map[string]bool{}
	for _, n := range names {
		for _, decl := range files[n].Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			if funcReadsDraftSource(info, fn.Body) {
				found[fmt.Sprintf("%s:%s", filepath.Base(n), fn.Name.Name)] = true
			}
		}
	}
	var out []string
	for k := range found {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func isDraftSourceSelector(info *types.Info, se *ast.SelectorExpr) bool {
	sel := info.Selections[se]
	if sel == nil || sel.Kind() != types.FieldVal || se.Sel.Name != "Source" {
		return false
	}
	recv := sel.Recv()
	if ptr, ok := recv.(*types.Pointer); ok {
		recv = ptr.Elem()
	}
	named, ok := recv.(*types.Named)
	return ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == storagePath && named.Obj().Name() == "KnowledgeObject"
}

func funcReadsDraftSource(info *types.Info, body *ast.BlockStmt) bool {
	written := map[ast.Expr]bool{}
	ast.Inspect(body, func(node ast.Node) bool {
		if as, ok := node.(*ast.AssignStmt); ok && as.Tok == token.ASSIGN {
			for _, l := range as.Lhs {
				written[l] = true
			}
		}
		return true
	})
	reads := false
	ast.Inspect(body, func(node ast.Node) bool {
		if se, ok := node.(*ast.SelectorExpr); ok && !written[se] && isDraftSourceSelector(info, se) {
			reads = true
			return false
		}
		return true
	})
	return reads
}

func parseSources(t *testing.T, fset *token.FileSet, srcs map[string]string) map[string]*ast.File {
	t.Helper()
	files := map[string]*ast.File{}
	for name, src := range srcs {
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		files[name] = f
	}
	return files
}

// TestNoStepReadsDraftSource: draft.Source is the human-readable origin
// of a capture; media is read through pipeline.MediaPath. The guard
// resolves the field by type, so it finds the read however the draft is
// named, and wherever the value goes next: a call's argument, a composite
// literal, a variable initialiser. Only the steps in sourceReaders may
// read it, each as a label.
func TestNoStepReadsDraftSource(t *testing.T) {
	fset := token.NewFileSet()
	asts, err := parseDir(fset, ".")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]*ast.File{}
	for _, f := range asts {
		files[fset.Position(f.Pos()).Filename] = f
	}
	got := readsOfDraftSource(fset, files)
	for _, k := range got {
		if _, ok := sourceReaders[k]; !ok {
			t.Errorf("%s reads draft.Source: read the media through pipeline.MediaPath, or add it to sourceReaders with what it uses the label for", k)
		}
	}
	have := map[string]bool{}
	for _, k := range got {
		have[k] = true
	}
	for k := range sourceReaders {
		if !have[k] {
			t.Errorf("sourceReaders names %s, which no longer reads draft.Source: remove it", k)
		}
	}
}

// The forms the guard is for, each of which an earlier version missed or
// passed: a composite literal, a variable initialiser, a call hidden in a
// string helper, a draft under another name or held by value.
func TestSourceGuardCatchesEveryForm(t *testing.T) {
	const header = `package x
import (
	"os"
	"path/filepath"
	"strings"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)
type target struct{ path string }
`
	for name, body := range map[string]string{
		"composite literal":      `func f(draft *storage.KnowledgeObject) { _ = target{path: draft.Source} }`,
		"variable initialiser":   `func f(draft *storage.KnowledgeObject) { var p = draft.Source; _ = p }`,
		"wrapped in strings":     `func f(draft *storage.KnowledgeObject) { os.Open(strings.TrimSpace(draft.Source)) }`,
		"wrapped in filepath":    `func f(draft *storage.KnowledgeObject) { os.Open(filepath.Clean(draft.Source)) }`,
		"another receiver name":  `func f(k *storage.KnowledgeObject) { os.Stat(k.Source) }`,
		"a value, not a pointer": `func f(o storage.KnowledgeObject) { filepath.Abs(o.Source) }`,
		"a field of a struct":    `type h struct{ d *storage.KnowledgeObject }; func (x h) f() { os.ReadFile(x.d.Source) }`,
	} {
		t.Run(name, func(t *testing.T) {
			fset := token.NewFileSet()
			files := parseSources(t, fset, map[string]string{"new_step.go": header + body})
			if got := readsOfDraftSource(fset, files); len(got) != 1 || got[0] != "new_step.go:f" {
				t.Errorf("readsOfDraftSource = %v, want [new_step.go:f]", got)
			}
		})
	}
	t.Run("writes, other types and unrelated fields pass", func(t *testing.T) {
		fset := token.NewFileSet()
		files := parseSources(t, fset, map[string]string{"ok.go": header + `
type other struct{ Source string }
func f(draft *storage.KnowledgeObject, o other) { draft.Source = "x"; _ = o.Source; _ = draft.RawContent }`})
		if got := readsOfDraftSource(fset, files); len(got) != 0 {
			t.Errorf("readsOfDraftSource = %v, want none", got)
		}
	})
}
