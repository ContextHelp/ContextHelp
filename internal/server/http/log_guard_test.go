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
	"time"
)

// The logging rule (ADR-093 §4) as a static guard over the non-test
// files of this package and of internal/service, whose methods run on
// the request path: no error- or warn-level log call carries an error
// value or the raw request path. This package has no exemption list;
// the service package's sites that predate the guard are on a dated
// waiver (serviceLogWaiver) that only shrinks. Error text goes to a
// debug record, the route as its pattern.
//
// The guard reads syntax, not types, so it knows an error value by its
// name. The naming rule it enforces: a variable or field holding an
// error is named err, cause, or ends in err or Err (ferr, werr, e.Err).
// An error held under any other name escapes the guard, so new code
// keeps to these names. A call whose level is not a literal
// (slog.Log(ctx, level, ...)) is checked as above debug.
func TestLogNoErrorTextAboveDebug(t *testing.T) {
	t.Run("server", func(t *testing.T) {
		sites := logSitesAboveDebug(t, ".")
		if len(sites) < 10 {
			t.Fatalf("found %d error/warn log calls; the finder is broken", len(sites))
		}
		for _, s := range sites {
			s.report(t)
		}
	})
	t.Run("service", func(t *testing.T) {
		sites := logSitesAboveDebug(t, filepath.Join("..", "..", "service"))
		if len(sites) < 10 {
			t.Fatalf("found %d error/warn log calls; the finder is broken", len(sites))
		}
		used := map[waivedLogSite]bool{}
		for _, s := range sites {
			k := waivedLogSite{file: filepath.Base(s.file), msg: s.msg}
			if serviceLogWaiver.sites[k] && (s.errText || s.rawPath) {
				used[k] = true
				continue
			}
			s.report(t)
		}
		for k := range serviceLogWaiver.sites {
			if !used[k] {
				t.Errorf("waived log site %s %q no longer carries error text: drop it from the waiver", k.file, k.msg)
			}
		}
		for _, why := range checkWaiver(serviceLogWaiver.until, serviceLogWaiver.followUp, time.Now()) {
			t.Errorf("service log waiver %s", why)
		}
	})
}

// report fails t for each way s breaks the logging rule.
func (s logSite) report(t *testing.T) {
	t.Helper()
	if s.errText {
		t.Errorf("%s: %s-level log %q carries error text; log it at debug only", s.pos, s.level, s.msg)
	}
	if s.rawPath {
		t.Errorf("%s: %s-level log %q carries the raw request path; log the route pattern", s.pos, s.level, s.msg)
	}
}

// waivedLogSite names a log call by its file and message, not its line,
// so the waiver survives edits around it.
type waivedLogSite struct{ file, msg string }

// serviceLogWaiver lists the warn-level log calls of internal/service
// that carry error text and predate the guard's reach into the package.
// Most run off the request path (sweepers, audit appends, fan-out after
// a write is answered); each still moves its error to a debug record.
// No site is added: a new one logs a class label at warn and the error
// at debug.
var serviceLogWaiver = struct {
	until    time.Time
	followUp string
	sites    map[waivedLogSite]bool
}{
	until:    time.Date(2027, 1, 31, 0, 0, 0, 0, time.UTC),
	followUp: "log a class label at warn and the error at debug for each waived service log site",
	sites: map[waivedLogSite]bool{
		{"duplicates.go", "dedup: audit append (non-fatal)"}:                           true,
		{"erase.go", "erase: audit append (non-fatal)"}:                                true,
		{"expiry.go", "expiry sweep: erase failed"}:                                    true,
		{"expiry.go", "expiry sweep: selective redaction failed"}:                      true,
		{"expiry.go", "expiry sweeper: initial sweep failed"}:                          true,
		{"expiry.go", "expiry sweeper: sweep failed"}:                                  true,
		{"holds.go", "hold: audit append (non-fatal)"}:                                 true,
		{"page.go", "delete object: retract from entity page failed"}:                  true,
		{"reanalyze_draft.go", "reanalyze: stale mention edges not dropped"}:           true,
		{"reanalyze_draft.go", "reanalyze: mention edges not written"}:                 true,
		{"reanalyze_draft.go", "reanalyze: fan-out failed"}:                            true,
		{"reanalyze_draft.go", "reanalyze: embeddings not stored"}:                     true,
		{"reanalyze_draft.go", "reanalyze: vectors of a replaced body not deleted"}:    true,
		{"replace_body.go", "replace body: partial derivation signature not recorded"}: true,
		{"replace_body.go", "replace body: derivation signature not stamped"}:          true,
		{"replace_body.go", "replace body: vectors of the old body not deleted"}:       true,
		{"service.go", `op + ": orphan blob left behind"`}:                             true,
		{"service.go", "search history not recorded"}:                                  true,
	},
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
	pos, file, level, msg string
	errText, rawPath      bool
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
var errorClassifiers = map[string]bool{"feedbackErrType": true, "errClass": true, "ErrorClass": true}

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
		at := fset.Position(call.Pos())
		s := logSite{pos: at.String(), file: at.Filename, level: level, msg: exprText(args[0])}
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
	case *ast.BinaryExpr:
		return exprText(x.X) + " " + x.Op.String() + " " + exprText(x.Y)
	}
	return fmt.Sprintf("%T", e)
}
