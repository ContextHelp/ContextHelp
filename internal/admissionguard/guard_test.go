// Package admissionguard holds the guard that no job is created without
// admission: every call that creates or re-pends a job, resolved by type
// over every non-test file under internal/ and cmd/, is in the one
// admission file, in an excluded implementation, or on the allow-list
// with its reason.
package admissionguard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const module = "github.com/ideacrafterslabs/ctxt"

// creators are the functions that create or re-pend a job, by
// types.Func.FullName.
var creators = map[string]bool{
	"(*" + module + "/internal/jobs.Queue).Enqueue":          true,
	"(*" + module + "/internal/jobs.Queue).EnqueueTask":      true,
	"(*" + module + "/internal/jobs.Queue).EnqueueReprocess": true,
	"(*" + module + "/internal/jobs.Queue).EnqueueIngestJob": true,
	"(*" + module + "/internal/jobs.Queue).Retry":            true,
	"(" + module + "/internal/storage.JobStore).Create":      true,
	"(" + module + "/internal/storage.JobStore).Replay":      true,
	"(" + module + "/internal/storage.JobStore).Retry":       true,
}

// excludedFiles implement the creators or are the one place admitted
// creation happens; excludedPackages implement storage.JobStore.
var (
	excludedFiles = map[string]string{
		"internal/jobs/queue.go":           "the bodies of Enqueue, Retry and EnqueueIngestJob",
		"internal/service/admission.go":    "the one place admitted creation happens",
		"internal/storageutil/testutil.go": "test-support helpers in a production package; imported only by tests",
	}
	excludedPackages = map[string]string{
		module + "/internal/storage/sqlite":   "implements storage.JobStore",
		module + "/internal/storage/postgres": "implements storage.JobStore",
	}
	// testSupport are packages only tests may import.
	testSupport = map[string]bool{
		module + "/internal/storage/storagetest": true,
		module + "/internal/sharing/leaktest":    true,
	}
)

// allowed is a creator call outside admission, with its reason.
type allowed struct {
	file, fn, reason string
}

var allowList = []allowed{
	{"internal/service/service_inbox.go", "(*Service).recordInboxKey",
		"an idempotency record created completed, never run"},
	{"internal/jobs/worker.go", "(*WorkerPool).fanOutItems",
		"children of an admitted feed.sync or importer:<kind> job; no caller to refuse; counted by the instance pending count"},
	{"internal/jobs/tasks.go", "(*Queue).EnqueueTask",
		"the body of a listed creator; every caller of EnqueueTask is itself checked"},
	{"internal/jobs/release_watcher.go", "(*ReleaseWatcher).enqueue",
		"nothing constructs a ReleaseWatcher outside its own file (checked below), so it creates no job"},
	{"internal/jobs/reprocess.go", "(*Queue).EnqueueReprocess",
		"the body of the reprocess constructor; its only caller is enqueueReprocessAdmitted in admission.go"},
	{"internal/jobs/reproject.go", "ScheduleReprojection",
		"local dpkms reproject; enqueues only when no reprojection is pending or running"},
	{"internal/rederive/schedule.go", "(*Job).Schedule",
		"local dpkms rederive; enqueues only when no rederive is pending or running"},
	{"cmd/ctxt/cmd/embeddings_migrate.go", "runEmbeddingsMigrate",
		"local ctxt embeddings migrate; at most one active job per model"},
	{"internal/embeddings/migrate/repair.go", "enqueue",
		"upkeep after an admitted capture, a re-derive, or objects a pull or a federation peer stored, no caller to refuse; objects join the model's pending repair job, so pending ones stay a few per model; counted by the instance pending count"},
	{"cmd/dpkms/cmd/backup.go", "runBackup",
		"local backup task on the local store, no provider call, no server entry"},
}

// ticketGates take an admitTicket as their second argument.
var ticketGates = map[string]bool{
	"enqueueAdmitted": true, "enqueueReprocessAdmitted": true, "rerunAdmitted": true,
	"admitStore": true, "analyzeAdmitted": true, "syncFeedAdmitted": true, "captureItem": true,
}

type listedPackage struct {
	ImportPath string
	Dir        string
	GoFiles    []string
	CgoFiles   []string
	Export     string
	Standard   bool
	ImportMap  map[string]string
	Imports    []string
}

// finding is one creator call: where, in which function, calling what.
type finding struct {
	file, fn, callee string
	pos              token.Position
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

// loadPackages runs go list -export -deps over internal/ and cmd/.
func loadPackages(t *testing.T, root string) []listedPackage {
	t.Helper()
	cmd := exec.Command("go", "list", "-e", "-export", "-deps", "-json", "-tags", "fts5",
		"./internal/...", "./cmd/...")
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, stderr.String())
	}
	var pkgs []listedPackage
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p listedPackage
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		pkgs = append(pkgs, p)
	}
	return pkgs
}

// scan type-checks every module package under internal/ and cmd/ and
// reports its creator calls, the ticket-rule breaks, the ReleaseWatcher
// uses outside its file and the test-support imports.
type scan struct {
	creators       []finding
	ticketBreaks   []string
	watcherUses    []string
	supportImports []string
}

func runScan(t *testing.T) scan {
	t.Helper()
	root := moduleRoot(t)
	pkgs := loadPackages(t, root)
	exports := map[string]string{}
	for _, p := range pkgs {
		if p.Export != "" {
			exports[p.ImportPath] = p.Export
		}
	}
	var s scan
	fset := token.NewFileSet()
	for _, p := range pkgs {
		if p.Standard || !inScope(p.ImportPath) {
			continue
		}
		rel := strings.TrimPrefix(p.ImportPath, module+"/")
		if !testSupport[p.ImportPath] {
			for _, imp := range p.Imports {
				if testSupport[imp] {
					s.supportImports = append(s.supportImports, rel+" imports "+imp)
				}
			}
		}
		if _, skip := excludedPackages[p.ImportPath]; skip || testSupport[p.ImportPath] {
			continue
		}
		var files []*ast.File
		for _, name := range append(append([]string{}, p.GoFiles...), p.CgoFiles...) {
			f, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, f)
		}
		importMap := p.ImportMap
		lookup := func(path string) (io.ReadCloser, error) {
			if m, ok := importMap[path]; ok {
				path = m
			}
			exp, ok := exports[path]
			if !ok {
				return nil, fmt.Errorf("no export data for %s", path)
			}
			return os.Open(exp)
		}
		info := &types.Info{Uses: map[*ast.Ident]types.Object{}, Defs: map[*ast.Ident]types.Object{}}
		conf := types.Config{Importer: importer.ForCompiler(fset, "gc", lookup), FakeImportC: true}
		if _, err := conf.Check(p.ImportPath, fset, files, info); err != nil {
			t.Fatalf("type-check %s: %v", p.ImportPath, err)
		}
		for _, f := range files {
			file, _ := filepath.Rel(root, fset.Position(f.Pos()).Filename)
			file = filepath.ToSlash(file)
			s.scanFile(fset, info, f, file, rel)
		}
	}
	return s
}

func inScope(path string) bool {
	return strings.HasPrefix(path, module+"/internal/") || strings.HasPrefix(path, module+"/cmd/")
}

func (s *scan) scanFile(fset *token.FileSet, info *types.Info, f *ast.File, file, pkg string) {
	_, fileExcluded := excludedFiles[file]
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		s.scanFunc(funcScan{
			fset: fset, info: info, file: file, pkg: pkg, fn: funcName(fd),
			ticketVars: ticketSources(info, fd), fileExcluded: fileExcluded,
		}, fd.Body)
	}
	if file == "internal/jobs/release_watcher.go" {
		return
	}
	s.scanWatcherUses(fset, info, f)
}

// funcScan is what the checks on one function's body need to know.
type funcScan struct {
	fset         *token.FileSet
	info         *types.Info
	file, pkg    string
	fn           string
	ticketVars   map[types.Object]bool
	fileExcluded bool
}

func (s *scan) scanFunc(c funcScan, body *ast.BlockStmt) {
	ast.Inspect(body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			s.scanCall(c, x)
		case *ast.CompositeLit:
			if tv := c.info.Uses[typeIdent(x.Type)]; tv != nil && tv.Name() == "admitTicket" && c.file != "internal/service/admission.go" {
				s.ticketBreaks = append(s.ticketBreaks, fmt.Sprintf("%s: %s builds an admitTicket", c.fset.Position(x.Pos()), c.fn))
			}
		}
		return true
	})
}

func (s *scan) scanCall(c funcScan, x *ast.CallExpr) {
	callee := calledFunc(c.info, x)
	if callee == nil {
		return
	}
	if creators[callee.FullName()] && !c.fileExcluded {
		s.creators = append(s.creators, finding{file: c.file, fn: c.fn, callee: callee.FullName(), pos: c.fset.Position(x.Pos())})
	}
	if c.pkg == "internal/service" && c.file != "internal/service/admission.go" && ticketGates[callee.Name()] &&
		callee.Pkg() != nil && callee.Pkg().Path() == module+"/internal/service" {
		if !ticketOK(c.info, x, c.ticketVars) {
			s.ticketBreaks = append(s.ticketBreaks, fmt.Sprintf("%s: %s passes %s a ticket not from admitLookup or a parameter", c.fset.Position(x.Pos()), c.fn, callee.Name()))
		}
	}
}

func (s *scan) scanWatcherUses(fset *token.FileSet, info *types.Info, f *ast.File) {
	for id, obj := range info.Uses {
		if fset.Position(id.Pos()).Filename != fset.Position(f.Pos()).Filename {
			continue
		}
		if tn, ok := obj.(*types.TypeName); ok && tn.Name() == "ReleaseWatcher" && tn.Pkg() != nil && tn.Pkg().Path() == module+"/internal/jobs" {
			s.watcherUses = append(s.watcherUses, fset.Position(id.Pos()).String())
		}
	}
}

func typeIdent(e ast.Expr) *ast.Ident {
	switch x := e.(type) {
	case *ast.Ident:
		return x
	case *ast.SelectorExpr:
		return x.Sel
	}
	return &ast.Ident{}
}

// calledFunc is the function a call resolves to by type: a method on an
// interface value resolves to the interface method.
func calledFunc(info *types.Info, call *ast.CallExpr) *types.Func {
	var id *ast.Ident
	switch fun := ast.Unparen(call.Fun).(type) {
	case *ast.SelectorExpr:
		id = fun.Sel
	case *ast.Ident:
		id = fun
	default:
		return nil
	}
	fn, _ := info.Uses[id].(*types.Func)
	return fn
}

func funcName(fd *ast.FuncDecl) string {
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return fd.Name.Name
	}
	recv := fd.Recv.List[0].Type
	if idx, ok := recv.(*ast.IndexExpr); ok {
		recv = idx.X
	}
	if star, ok := recv.(*ast.StarExpr); ok {
		return "(*" + typeIdent(star.X).Name + ")." + fd.Name.Name
	}
	return "(" + typeIdent(recv).Name + ")." + fd.Name.Name
}

// ticketSources are the variables of fd that may carry a ticket: its
// parameters, and variables assigned from a call to admitLookup.
func ticketSources(info *types.Info, fd *ast.FuncDecl) map[types.Object]bool {
	ok := map[types.Object]bool{}
	for _, field := range fd.Type.Params.List {
		for _, name := range field.Names {
			ok[info.Defs[name]] = true
		}
	}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		as, isAssign := n.(*ast.AssignStmt)
		if !isAssign || len(as.Rhs) != 1 {
			return true
		}
		call, isCall := as.Rhs[0].(*ast.CallExpr)
		if !isCall {
			return true
		}
		if fn := calledFunc(info, call); fn == nil || fn.Name() != "admitLookup" {
			return true
		}
		if id, isID := as.Lhs[0].(*ast.Ident); isID {
			if obj := info.Defs[id]; obj != nil {
				ok[obj] = true
			} else if obj := info.Uses[id]; obj != nil {
				ok[obj] = true
			}
		}
		return true
	})
	return ok
}

// ticketOK reports whether call's ticket argument (its second) is a
// ticket source of the enclosing function.
func ticketOK(info *types.Info, call *ast.CallExpr, sources map[types.Object]bool) bool {
	if len(call.Args) < 2 {
		return false
	}
	id, ok := ast.Unparen(call.Args[1]).(*ast.Ident)
	if !ok {
		return false
	}
	return sources[info.Uses[id]]
}

// TestEveryEnqueueIsAdmitted: every creator call is excluded or on the
// allow-list; every allow-list entry has a reason and still matches a
// call; tickets come only from admitLookup or a parameter; no
// ReleaseWatcher is used outside its file; no non-test file imports a
// test-support package. It runs under -short too, so the unit step in
// CI runs it: about 25 s with a cold build cache on a 16-core laptop,
// most of it the `go list -export` build.
func TestEveryEnqueueIsAdmitted(t *testing.T) {
	s := runScan(t)
	matched := make([]int, len(allowList))
	var unadmitted []string
	for _, c := range s.creators {
		hit := false
		for i, a := range allowList {
			if a.file == c.file && a.fn == c.fn {
				matched[i]++
				hit = true
			}
		}
		if !hit {
			unadmitted = append(unadmitted, fmt.Sprintf("%s: %s calls %s outside admission", c.pos, c.fn, c.callee))
		}
	}
	sort.Strings(unadmitted)
	for _, u := range unadmitted {
		t.Error(u)
	}
	for i, a := range allowList {
		if strings.TrimSpace(a.reason) == "" {
			t.Errorf("allow-list entry %s %s has no reason", a.file, a.fn)
		}
		if matched[i] == 0 {
			t.Errorf("allow-list entry %s %s matches no call: remove it", a.file, a.fn)
		}
	}
	for _, b := range s.ticketBreaks {
		t.Error(b)
	}
	for _, u := range s.watcherUses {
		t.Errorf("%s: jobs.ReleaseWatcher used outside release_watcher.go; wiring it needs admission", u)
	}
	for _, imp := range s.supportImports {
		t.Errorf("%s: a test-support package in a non-test file", imp)
	}
	t.Logf("%d creator calls outside the excluded files: %d allow-listed, %d unadmitted", len(s.creators), len(s.creators)-len(unadmitted), len(unadmitted))
}
