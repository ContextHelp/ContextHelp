package http

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The logging rule (ADR-093 §4) as a static guard over this package's
// non-test files: no error- or warn-level log call carries an error
// value or the raw request path. There is no exemption list; error text
// goes to a debug record, the route as its pattern.
//
// The guard reads syntax, not types, so it knows an error value by its
// name. The naming rule it enforces: in this package a variable or
// field holding an error is named err, cause, or ends in err or Err
// (ferr, werr, e.Err). An error held under any other name escapes the
// guard; review keeps new code to these names. A call whose level is
// not a literal (slog.Log(ctx, level, ...)) is checked as above debug.
func TestLogNoErrorTextAboveDebug(t *testing.T) {
	sites := logSitesAboveDebug(t, ".")
	if len(sites) < 10 {
		t.Fatalf("found %d error/warn log calls; the finder is broken", len(sites))
	}
	for _, s := range sites {
		if s.errText {
			t.Errorf("%s: %s-level log %q carries error text; log it at debug only", s.pos, s.level, s.msg)
		}
		if s.rawPath {
			t.Errorf("%s: %s-level log %q carries the raw request path; log the route pattern", s.pos, s.level, s.msg)
		}
	}
}

// The guard sees through the forms a call can take.
func TestLogGuardFlags(t *testing.T) {
	src := `package x
func f() {
	slog.Error("a", "err", err)
	slog.WarnContext(ctx, "b", "route", r.URL.Path)
	logger.Error("c", "error", e.Err)
	s.log.Warn("d", slog.Any("cause", err.Error()))
	slog.Log(ctx, slog.LevelError, "e", "q", r.URL.RawQuery)
	slog.Debug("ok", "err", err)
	slog.Error("ok", "route", logRoute(r), "err_type", fmt.Sprintf("%T", err))
	slog.Warn("ok", "err_type", feedbackErrType(err))
	slog.Warn("f", "err_type", describe(err))
	slog.Info("ok", "err", err)
	slog.Log(ctx, level, "g", "err", err)
	slog.Error("h", "cause", cause)
	slog.Warn("i", "e", ferr)
	slog.Error("ok", "class", errClass(err))
	slog.Log(ctx, slog.LevelDebug, "dbg", "err", err)
}`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range logSitesIn(fset, f) {
		got = append(got, fmt.Sprintf("%s:%v:%v", s.msg, s.errText, s.rawPath))
	}
	want := "a:true:false b:false:true c:true:false d:true:false e:false:true ok:false:false ok:false:false f:true:false g:true:false h:true:false i:true:false ok:false:false"
	if strings.Join(got, " ") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, " "), want)
	}
}

type logSite struct {
	pos, level, msg  string
	errText, rawPath bool
}

func logSitesAboveDebug(t *testing.T, dir string) []logSite {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	fset := token.NewFileSet()
	var out []logSite
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, logSitesIn(fset, f)...)
	}
	return out
}

var logLevels = map[string]string{"Error": "error", "ErrorContext": "error", "Warn": "warn", "WarnContext": "warn"}

// errorClassifiers map an error to a fixed label (never its text), so an
// error passed to one is not error text.
var errorClassifiers = map[string]bool{"feedbackErrType": true, "errClass": true}

// errLike names a value that holds an error: err, cause, ferr, e.Err.
var errLike = regexp.MustCompile(`^(err|cause|.*[eE]rr)$`)

// logSitesIn returns every error- or warn-level slog call in f: on the
// slog package, or on a receiver whose name says it is a logger.
func logSitesIn(fset *token.FileSet, f *ast.File) []logSite {
	var out []logSite
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		level, args, ok := logCall(call)
		if !ok {
			return true
		}
		s := logSite{pos: fset.Position(call.Pos()).String(), level: level, msg: exprText(args[0])}
		if lit, ok := args[0].(*ast.BasicLit); ok {
			if v, err := strconv.Unquote(lit.Value); err == nil {
				s.msg = v
			}
		}
		s.checkAttrs(args[1:])
		out = append(out, s)
		return true
	})
	return out
}

// logCall returns the level of call and its arguments from the message
// on; ok is false unless call is an error-, warn- or run-time-level slog
// call with a message.
func logCall(call *ast.CallExpr) (level string, args []ast.Expr, ok bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", nil, false
	}
	recv := strings.ToLower(lastName(sel.X))
	if recv != "slog" && !strings.Contains(recv, "log") {
		return "", nil, false
	}
	args = call.Args
	level, ok = logLevels[sel.Sel.Name]
	switch {
	case ok:
		if strings.HasSuffix(sel.Sel.Name, "Context") {
			if len(args) == 0 {
				return "", nil, false
			}
			args = args[1:]
		}
	case sel.Sel.Name == "Log" || sel.Sel.Name == "LogAttrs":
		if len(args) < 3 {
			return "", nil, false
		}
		switch lastName(args[1]) {
		case "LevelError":
			level = "error"
		case "LevelWarn":
			level = "warn"
		case "LevelDebug", "LevelInfo":
			return "", nil, false
		default:
			// A level chosen at run time may be above debug.
			level = "variable"
		}
		args = args[2:]
	default:
		return "", nil, false
	}
	if len(args) == 0 {
		return "", nil, false
	}
	return level, args, true
}

// checkAttrs checks the attributes after a log message: slog.X(key, v)
// calls and key, value pairs.
func (s *logSite) checkAttrs(rest []ast.Expr) {
	for i := 0; i < len(rest); i++ {
		key, vals := "?", []ast.Expr{rest[i]}
		if c, ok := rest[i].(*ast.CallExpr); ok && lastName(c.Fun) != "" && len(c.Args) >= 2 {
			if cs, ok := c.Fun.(*ast.SelectorExpr); ok && lastName(cs.X) == "slog" {
				key, vals = keyText(c.Args[0]), c.Args[1:]
			}
		} else if lit, ok := rest[i].(*ast.BasicLit); ok && lit.Kind == token.STRING && i+1 < len(rest) {
			key, vals = keyText(lit), []ast.Expr{rest[i+1]}
			i++
		}
		s.checkAttr(key, vals)
	}
}

func (s *logSite) checkAttr(key string, vals []ast.Expr) {
	for _, v := range vals {
		ast.Inspect(v, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				if errorClassifiers[lastName(x.Fun)] {
					return false
				}
				// fmt.Sprintf("%T", err) names the type, not the text.
				if lastName(x.Fun) == "Sprintf" && len(x.Args) > 0 {
					if lit, ok := x.Args[0].(*ast.BasicLit); ok && lit.Value == `"%T"` {
						return false
					}
				}
				if cs, ok := x.Fun.(*ast.SelectorExpr); ok && cs.Sel.Name == "Error" && len(x.Args) == 0 {
					s.errText = true
				}
			case *ast.Ident:
				if errLike.MatchString(x.Name) {
					s.errText = true
				}
			case *ast.SelectorExpr:
				if errLike.MatchString(x.Sel.Name) {
					s.errText = true
				}
				full := exprText(x)
				for _, raw := range []string{"URL.Path", "URL.RawPath", "URL.RawQuery", "RequestURI", "URL.String"} {
					if strings.HasSuffix(full, raw) {
						s.rawPath = true
					}
				}
				return false
			}
			return true
		})
	}
}

func lastName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return x.Sel.Name
	}
	return ""
}

func keyText(e ast.Expr) string {
	if lit, ok := e.(*ast.BasicLit); ok {
		if v, err := strconv.Unquote(lit.Value); err == nil {
			return v
		}
	}
	return exprText(e)
}

func exprText(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return exprText(x.X) + "." + x.Sel.Name
	case *ast.BasicLit:
		return x.Value
	case *ast.CallExpr:
		return exprText(x.Fun) + "()"
	}
	return fmt.Sprintf("%T", e)
}
