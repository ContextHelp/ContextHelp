package steps

import (
	"bytes"
	"encoding/json"
	"errors"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The guards read the packages that run over a draft and its files, with
// types, so no variable or import name hides a use.
var guardedDirs = []string{".", "../../providers"}

// labelSafe are the calls a draft's source, or a string made from it, may
// be passed to: none opens it as a file. A source is a label the caller
// chose. A step that needs a file takes one holding the submitted bytes
// (see submittedFile).
var labelSafe = []string{
	"filepath.Ext", "strings.ToLower", "strings.TrimSpace", "strings.HasPrefix", "strings.HasSuffix",
	"strings.Contains", "strings.EqualFold", "isHTTPURL", "url.Parse", "github.ParseRepoURL",
	"safefetch.LogURL", "pipeline.FetchHost", "fmt.Errorf", "log.Printf", "slog.Warn", "slog.Debug",
	"h.URLCheck", "storageutil.ContentHash", "storageutil.KeyedContentHash",
	// Network fetchers: http and https only.
	"s.guard.CheckURL", "http.NewRequestWithContext", "stampAuthors", "stampHeadAuthors",
}

// opensByName are the calls, by full name, that read what a string names.
var opensByName = []string{
	"os.Open", "os.OpenFile", "os.ReadFile", "os.ReadDir", "os.Stat", "os.Lstat", "os.Readlink",
	"os.OpenRoot", "os.OpenInRoot", "os.DirFS", "io/ioutil.ReadFile", "io/ioutil.ReadDir",
	"path/filepath.Walk", "path/filepath.WalkDir", "path/filepath.Glob", "archive/zip.OpenReader",
	"net/http.ServeFile", "(*os.Root).Open", "(*os.Root).OpenFile", "(*os.Root).ReadFile",
	"github.com/ideacrafterslabs/ctxt/internal/importer/slack.ParseExportDir",
	"github.com/ideacrafterslabs/ctxt/internal/importer/discord.ParseExportFile",
}

// serverPathsCheck is what a step reading a server path must call first.
const serverPathsCheck = "github.com/ideacrafterslabs/ctxt/internal/pipeline.ServerPathsAllowed"

// fileReaders are the functions allowed to open a file by name, and why the
// name is not a caller's.
var fileReaders = map[string]string{
	"steps/frame_ocr.go:Run":      "frames the run's own scratch dir holds",
	"steps/slack_parser.go:Run":   serverPathsCheck,
	"steps/discord_parser.go:Run": serverPathsCheck,

	// Providers get their paths from the steps, which the guard above holds
	// to the submitted bytes.
	"providers/document_docx.go:extractDocxText":   "the document the caller made",
	"providers/media_container.go:ffmpegInputArgs": "the media file the caller made",
	"providers/frames.go:Open":                     "FileSource, made only from such a file",
	"providers/shellutil.go:LookupToolContext":     "a tool's own install path",
	"providers/factory.go:whisperModelError":       "the model path in the operator's config",
}

type guardedFile struct {
	name string // <package dir>/<file>
	ast  *ast.File
	info *types.Info
}

// guardedFiles type-checks the non-test files of guardedDirs, importing
// their dependencies from the build cache.
func guardedFiles(t *testing.T, fset *token.FileSet) []guardedFile {
	t.Helper()
	args := append([]string{"list", "-export", "-deps", "-tags", "fts5", "-json=Dir,ImportPath,Export,GoFiles"}, guardedDirs...)
	var stderr bytes.Buffer
	cmd := exec.Command("go", args...) // #nosec G204 -- fixed arguments
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	require.NoError(t, err, stderr.String())

	type listed struct {
		Dir, ImportPath, Export string
		GoFiles                 []string
	}
	exports := map[string]string{}
	byDir := map[string]listed{}
	for dec := json.NewDecoder(bytes.NewReader(out)); ; {
		var p listed
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else {
			require.NoError(t, err)
		}
		exports[p.ImportPath] = p.Export
		byDir[p.Dir] = p
	}
	imports := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		return os.Open(exports[path])
	})

	var files []guardedFile
	for _, dir := range guardedDirs {
		abs, err := filepath.Abs(dir)
		require.NoError(t, err)
		p, ok := byDir[abs]
		require.True(t, ok, "go list did not list %s", abs)
		info := &types.Info{
			Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{},
			Defs: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{},
		}
		var parsed []*ast.File
		for _, name := range p.GoFiles {
			f, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, 0)
			require.NoError(t, err)
			parsed = append(parsed, f)
			files = append(files, guardedFile{filepath.Base(p.Dir) + "/" + name, f, info})
		}
		_, err = (&types.Config{Importer: imports}).Check(p.ImportPath, fset, parsed, info)
		require.NoError(t, err)
	}
	require.NotEmpty(t, files)
	return files
}

// calleeName is the full name of the function call calls, "" for a
// conversion or a function value.
func calleeName(info *types.Info, call *ast.CallExpr) string {
	var id *ast.Ident
	switch f := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		id = f
	case *ast.SelectorExpr:
		id = f.Sel
	default:
		return ""
	}
	if fn, ok := info.Uses[id].(*types.Func); ok {
		return fn.FullName()
	}
	return ""
}

// isObjectSource reports whether sel reads storage.KnowledgeObject.Source.
func isObjectSource(info *types.Info, sel *ast.SelectorExpr) bool {
	s, ok := info.Selections[sel]
	if !ok || sel.Sel.Name != "Source" {
		return false
	}
	recv := s.Recv()
	if p, ok := recv.(*types.Pointer); ok {
		recv = p.Elem()
	}
	return strings.HasSuffix(recv.String(), "/internal/storage.KnowledgeObject")
}

// sourceTaint follows the source through one function: every object's
// Source and the strings made from it (not what was fetched or computed
// with it).
type sourceTaint struct {
	info    *types.Info
	tainted map[types.Object]bool
}

func (s sourceTaint) from(e ast.Expr) bool {
	switch v := ast.Unparen(e).(type) {
	case *ast.SelectorExpr:
		return isObjectSource(s.info, v)
	case *ast.Ident:
		return s.tainted[s.info.Uses[v]]
	case *ast.BinaryExpr:
		return s.from(v.X) || s.from(v.Y)
	case *ast.CallExpr:
		name := calleeName(s.info, v)
		carries := s.info.Types[v.Fun].IsType() || strings.HasPrefix(name, "strings.") ||
			(strings.HasPrefix(name, "path/filepath.") && name != "path/filepath.Ext")
		return carries && slices.ContainsFunc(v.Args, s.from)
	}
	return false
}

func (s sourceTaint) mark(lhs ast.Expr) {
	id, ok := lhs.(*ast.Ident)
	if !ok || id.Name == "_" || id.Name == "err" || id.Name == "ok" {
		return
	}
	if o := s.info.ObjectOf(id); o != nil {
		s.tainted[o] = true
	}
}

// assign taints the variables an assignment gives the source to.
func (s sourceTaint) assign(a *ast.AssignStmt) {
	for i, rhs := range a.Rhs {
		if !s.from(rhs) {
			continue
		}
		lhs := a.Lhs
		if len(a.Lhs) == len(a.Rhs) {
			lhs = a.Lhs[i : i+1]
		}
		for _, l := range lhs {
			s.mark(l)
		}
	}
}

// opens reports whether call, given the source, could open it: any call not
// known safe, and a conversion to a file source.
func (s sourceTaint) opens(call *ast.CallExpr) (string, bool) {
	if !slices.ContainsFunc(call.Args, s.from) {
		return "", false
	}
	callee := types.ExprString(call.Fun)
	if s.info.Types[call.Fun].IsType() {
		return callee, strings.HasSuffix(callee, "FileSource")
	}
	return callee, !slices.Contains(labelSafe, callee)
}

// TestNoStepOpensTheSource fails when a step or a provider hands an
// object's Source to anything that could open it.
func TestNoStepOpensTheSource(t *testing.T) {
	fset := token.NewFileSet()
	for _, f := range guardedFiles(t, fset) {
		s := sourceTaint{info: f.info, tainted: map[types.Object]bool{}}
		ast.Inspect(f.ast, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.AssignStmt:
				s.assign(v)
			case *ast.ValueSpec:
				if slices.ContainsFunc(v.Values, s.from) {
					for _, name := range v.Names {
						s.mark(name)
					}
				}
			case *ast.CallExpr:
				callee, opens := s.opens(v)
				assert.False(t, opens, "%s passes the source to %s, which may open it", fset.Position(v.Pos()), callee)
			}
			return true
		})
	}
}

// A step or provider that opens a file by name must say why the name is not
// a caller's.
func TestStepsOpenOnlyServerNamedFiles(t *testing.T) {
	fset := token.NewFileSet()
	used := map[string]bool{}
	for _, f := range guardedFiles(t, fset) {
		for _, decl := range f.ast.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue // package values are set before any request
			}
			opens, calls := fileCalls(f.info, fn)
			if len(opens) == 0 {
				continue
			}
			key := f.name + ":" + fn.Name.Name
			used[key] = true
			why, ok := fileReaders[key]
			if assert.True(t, ok, "%s opens files (%s): steps and providers read submitted bytes, never a path a caller can set", key, opens) &&
				why == serverPathsCheck {
				assert.Contains(t, calls, why, "%s must check ServerPathsAllowed before reading", key)
			}
		}
	}
	for key := range fileReaders {
		assert.True(t, used[key], "fileReaders lists %s, which opens nothing", key)
	}
}

// fileCalls lists fn's calls that open by name, and all its calls.
func fileCalls(info *types.Info, fn *ast.FuncDecl) (opens, calls []string) {
	ast.Inspect(fn, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			name := calleeName(info, call)
			calls = append(calls, name)
			if slices.Contains(opensByName, name) {
				opens = append(opens, name)
			}
		}
		return true
	})
	return opens, calls
}
