package steps

import (
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// labelSafe are the calls a draft's source, or a value made from it, may
// be passed to: none opens it as a file. A source is a label the caller
// chose. A step that needs a file takes one holding the submitted bytes
// (see submittedFile).
var labelSafe = []string{
	"filepath.Ext", "strings.ToLower", "strings.TrimSpace", "strings.HasPrefix", "strings.EqualFold",
	"isHTTPURL", "url.Parse", "github.ParseRepoURL", "safefetch.LogURL", "pipeline.FetchHost",
	"fmt.Errorf", "log.Printf", "slog.Warn", "slog.Debug", "h.URLCheck", "strings.HasSuffix", "strings.Contains",
	"storageutil.ContentHash", "storageutil.KeyedContentHash",
	// Network fetchers: http and https only.
	"s.guard.CheckURL", "http.NewRequestWithContext", "stampAuthors", "stampHeadAuthors",
}

// TestNoStepOpensTheSource fails when a step hands draft.Source to
// anything that could open it.
func TestNoStepOpensTheSource(t *testing.T) {
	fset := token.NewFileSet()
	for _, f := range stepSources(t, fset) {
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil {
				checkSourceUse(t, fset, fn)
			}
		}
	}
}

// stepSources parses the package's non-test files.
func stepSources(t *testing.T, fset *token.FileSet) map[string]*ast.File {
	t.Helper()
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	out := map[string]*ast.File{}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, file, nil, 0)
		require.NoError(t, err)
		out[file] = f
	}
	return out
}

// sourceTaint follows the source through one function: the draft's Source
// and the strings made from it (not what was fetched or computed with it).
type sourceTaint struct {
	t       *testing.T
	fset    *token.FileSet
	tainted map[string]bool
}

func (s sourceTaint) text(n ast.Node) string {
	var b strings.Builder
	require.NoError(s.t, printer.Fprint(&b, s.fset, n))
	return b.String()
}

func (s sourceTaint) from(e ast.Expr) bool {
	switch v := e.(type) {
	case *ast.SelectorExpr:
		x, ok := v.X.(*ast.Ident)
		return ok && x.Name == "draft" && v.Sel.Name == "Source"
	case *ast.Ident:
		return s.tainted[v.Name]
	case *ast.BinaryExpr:
		return s.from(v.X) || s.from(v.Y)
	case *ast.CallExpr:
		callee := s.text(v.Fun)
		carries := callee == "string" || callee == "providers.FileSource" ||
			strings.HasPrefix(callee, "strings.") ||
			(strings.HasPrefix(callee, "filepath.") && callee != "filepath.Ext")
		return carries && slices.ContainsFunc(v.Args, s.from)
	}
	return false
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
			if id, ok := l.(*ast.Ident); ok && !slices.Contains([]string{"err", "_", "ok"}, id.Name) {
				s.tainted[id.Name] = true
			}
		}
	}
}

func checkSourceUse(t *testing.T, fset *token.FileSet, fn *ast.FuncDecl) {
	t.Helper()
	s := sourceTaint{t: t, fset: fset, tainted: map[string]bool{}}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.AssignStmt:
			s.assign(v)
		case *ast.CallExpr:
			if slices.ContainsFunc(v.Args, s.from) {
				callee := s.text(v.Fun)
				assert.Contains(t, labelSafe, callee, "%s: %s passes the source to %s, which may open it",
					fset.Position(v.Pos()), fn.Name.Name, callee)
			}
		}
		return true
	})
}

// opensByName are the calls that read a file a string names.
var opensByName = []string{
	"os.Open", "os.OpenFile", "os.ReadFile", "os.ReadDir", "os.Stat", "os.Lstat",
	"slack.ParseExportDir", "discord.ParseExportFile",
}

// fileReaders are the step files allowed to, and why.
var fileReaders = map[string]string{
	"frame_ocr.go": "frames the run's own scratch dir holds",
	// The two importers check pipeline.ServerPathsAllowed.
	"slack_parser.go":   "pipeline.ServerPathsAllowed",
	"discord_parser.go": "pipeline.ServerPathsAllowed",
}

// A step that opens a file by name must say why the name is not a
// caller's.
func TestStepsOpenOnlyServerNamedFiles(t *testing.T) {
	for file, f := range stepSources(t, token.NewFileSet()) {
		calls := packageCalls(f)
		var opens []string
		for _, c := range calls {
			if slices.Contains(opensByName, c) {
				opens = append(opens, c)
			}
		}
		if len(opens) == 0 {
			continue
		}
		why, ok := fileReaders[file]
		if assert.True(t, ok, "%s opens files (%s): a step reads submitted bytes (submittedFile), never a path a caller can set", file, opens) &&
			why == "pipeline.ServerPathsAllowed" {
			assert.Contains(t, calls, why, "%s must check %s before reading", file, why)
		}
	}
}

// packageCalls lists f's calls of the form x.Name(...).
func packageCalls(f *ast.File) []string {
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
				if x, ok := sel.X.(*ast.Ident); ok {
					out = append(out, x.Name+"."+sel.Sel.Name)
				}
			}
		}
		return true
	})
	return out
}
