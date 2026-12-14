package http

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// messageTextSites finds, in this package's non-test files, every
// handler function that puts error text in a 500 body: a call passing
// http.StatusInternalServerError with an argument that holds error text
// (an .Error() call, a value assigned from one or from fmt.Sprintf over
// an error in the same function, or a call that takes the error and
// builds the message elsewhere). It adds Search when its 400 still
// carries internal text. Each site is a file and its function.
func messageTextSites(t *testing.T) []MessageTextSite {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	fset := token.NewFileSet()
	parsed := map[string]*ast.File{}
	var paths []string
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		parsed[path] = f
		paths = append(paths, path)
	}
	// Helpers that return the 500 status (stepErrorStatus): a status a
	// caller takes from one may be the 500.
	statusFuncs := map[string]bool{}
	for _, path := range paths {
		for _, d := range parsed[path].Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil && returnsStatus(fd) {
				statusFuncs[fd.Name.Name] = true
			}
		}
	}
	seen := map[MessageTextSite]bool{}
	var out []MessageTextSite
	for _, path := range paths {
		f := parsed[path]
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			status := "StatusInternalServerError"
			if fd.Name.Name == "Search" && path == "handlers_search.go" {
				status = "StatusBadRequest"
			}
			if funcSendsErrorText(fd, status, statusFuncs) {
				site := MessageTextSite{File: path, Func: fd.Name.Name}
				if !seen[site] {
					seen[site] = true
					out = append(out, site)
				}
			}
		}
	}
	return out
}

// returnsStatus reports whether fd returns http.StatusInternalServerError.
func returnsStatus(fd *ast.FuncDecl) bool {
	found := false
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		if ret, ok := n.(*ast.ReturnStmt); ok {
			for _, r := range ret.Results {
				if exprText(r) == "http.StatusInternalServerError" {
					found = true
				}
			}
		}
		return !found
	})
	return found
}

// funcSendsErrorText reports whether fd makes a call passing http.status
// (directly, or through a variable set from it or from a helper that
// returns the 500) together with an argument that carries error text.
func funcSendsErrorText(fd *ast.FuncDecl, status string, statusFuncs map[string]bool) bool {
	textVars, statusVars := map[string]bool{}, map[string]bool{}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for i, rhs := range as.Rhs {
			if call, ok := rhs.(*ast.CallExpr); ok && statusFuncs[lastName(call.Fun)] {
				for _, l := range as.Lhs {
					if id, ok := l.(*ast.Ident); ok {
						statusVars[id.Name] = true
					}
				}
			}
			if i >= len(as.Lhs) {
				continue
			}
			id, ok := as.Lhs[i].(*ast.Ident)
			if !ok {
				continue
			}
			if exprText(rhs) == "http."+status {
				statusVars[id.Name] = true
			}
			if carriesErrorText(rhs, nil) {
				textVars[id.Name] = true
			}
		}
		return true
	})
	found := false
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || found {
			return !found
		}
		hasStatus := false
		for _, a := range call.Args {
			if exprText(a) == "http."+status {
				hasStatus = true
			}
			if id, ok := a.(*ast.Ident); ok && statusVars[id.Name] {
				hasStatus = true
			}
		}
		if !hasStatus {
			return true
		}
		for _, a := range call.Args {
			if carriesErrorText(a, textVars) {
				found = true
			}
		}
		return true
	})
	return found
}

// carriesErrorText reports whether e holds error text: an .Error()
// call, a variable known to hold it, fmt.Sprintf/Errorf over an error,
// or a call that is handed an error to build a message from.
func carriesErrorText(e ast.Expr, textVars map[string]bool) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			if cs, ok := x.Fun.(*ast.SelectorExpr); ok && cs.Sel.Name == "Error" && len(x.Args) == 0 {
				found = true
			}
			if lastName(x.Fun) == "internalErrorMessage" {
				return false
			}
			for _, a := range x.Args {
				if id, ok := a.(*ast.Ident); ok && errLike.MatchString(id.Name) {
					found = true
				}
			}
		case *ast.Ident:
			if textVars[x.Name] {
				found = true
			}
		}
		return !found
	})
	return found
}

// The message-text waiver (ADR-093 Attachment B) pins every handler
// that still sends error text in a 500 body, and the search 400: a new
// site fails, and a pinned site that no longer sends it fails (delete
// the pin in the same commit), so the list only shrinks.
func TestMessageTextWaiver(t *testing.T) {
	found := messageTextSites(t)
	t.Logf("%d handler functions still send error text", len(found))
	pinned := map[MessageTextSite]bool{}
	for _, s := range messageTextWaiver.Sites {
		if pinned[s] {
			t.Errorf("%s %s pinned twice", s.File, s.Func)
		}
		pinned[s] = true
	}
	var unpinned []string
	for _, s := range found {
		if !pinned[s] {
			unpinned = append(unpinned, fmt.Sprintf("{File: %q, Func: %q},", s.File, s.Func))
		}
		delete(pinned, s)
	}
	if len(unpinned) > 0 {
		t.Errorf("%d new site(s) send error text in a 500 body; answer through an errorTable instead:\n%s",
			len(unpinned), strings.Join(unpinned, "\n"))
	}
	for s := range pinned {
		t.Errorf("stale pin: %s %s no longer sends error text; delete it from messageTextWaiver.Sites", s.File, s.Func)
	}
}

// The string backstop stays while the waiver has sites: a 500 whose
// message carries a restricted-viewer refusal is answered 403
// NOT_SHARED, unless the refusal is for want of any viewer.
func TestWriteErrorStringBackstop(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"restricted", fmt.Errorf("x: %w", storage.ErrRestrictedViewer), http.StatusForbidden, CodeNotShared},
		{"no viewer", fmt.Errorf("x: %w: %w", storage.ErrNoViewer, storage.ErrRestrictedViewer), http.StatusInternalServerError, "INTERNAL_ERROR"},
		{"other", fmt.Errorf("x: boom"), http.StatusInternalServerError, "INTERNAL_ERROR"},
	}
	for _, c := range cases {
		rr := httptest.NewRecorder()
		WriteError(rr, http.StatusInternalServerError, "INTERNAL_ERROR", c.err.Error())
		var env ErrorEnvelope
		_ = json.Unmarshal(rr.Body.Bytes(), &env)
		if rr.Code != c.status || env.Error.Code != c.code {
			t.Errorf("%s: got %d %s, want %d %s", c.name, rr.Code, env.Error.Code, c.status, c.code)
		}
	}
}
