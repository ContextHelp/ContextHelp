// Command consolidation-eval measures whether the answer surfaces return
// the consolidated knowledge on a topic when it is split across languages.
// Subcommands run in order:
//
//	fetch     download the public corpus into the work dir, write handwritten notes
//	validate  check the ground truth against the fetched text
//	run       start a scratch instance, ingest, ask every request through the surfaces
//	score     score saved responses against the bar, with the judge when configured
//	controls  check the judge on handwritten good and bad responses
//	linkprobe ask the claim linker's judge about the expected relations, pair by pair
//
// The corpus text never enters the repo: fixtures hold titles, URLs and
// ground-truth anchors, plus a lock file of revision and hash. See
// docs/analysis for the findings.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type config struct {
	work     string
	fixtures string
	lock     bool

	// run
	label         string
	instanceLabel string
	ctxtBin       string
	dpkmsBin      string
	server        string // use an existing scratch instance instead of starting one
	ollama        string
	llmModel      string
	embedModel    string
	embedDim      int
	ingestTries   int
	ingestTimeout time.Duration
	surfaces      string
	custom        multi
	limit         int
	instanceCfg   string
	ingestOnly    bool
	skipIngest    bool
	only          string
	askTimeout    time.Duration
	instanceLangs string

	// score
	judgeEndpoint string
	judgeModel    string
	judgeModel2   string
	judgeKeyEnv   string
	judgePerMin   int
	judgeParallel int
	noJudge       bool
	instances     string
	minCosine     float64
	structCosine  float64
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: consolidation-eval <fetch|validate|run|score|controls|linkprobe> [flags]")
		os.Exit(2)
	}
	cache, _ := os.UserCacheDir()
	var c config
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	fs.StringVar(&c.work, "work", filepath.Join(cache, "consolidation-eval"), "work dir for fetched text, instances and results")
	fs.StringVar(&c.fixtures, "fixtures", "", "fixtures dir (default: package fixtures)")
	fs.BoolVar(&c.lock, "lock", false, "fetch: rewrite corpus.lock.json")

	fs.StringVar(&c.label, "label", "baseline", "run label; results go to <work>/runs/<label>")
	fs.StringVar(&c.instanceLabel, "instance-label", "", "run: the scratch instance under <work>/instances to use (default: the run label), so several runs can ask one ingested instance")
	fs.StringVar(&c.ctxtBin, "ctxt", "ctxt", "ctxt binary")
	fs.StringVar(&c.dpkmsBin, "dpkms", "dpkms", "dpkms binary")
	fs.StringVar(&c.server, "server", "", "use this already-ingested scratch instance (never a live one); skips start and ingest")
	fs.StringVar(&c.ollama, "ollama", "http://127.0.0.1:11435", "Ollama base URL for the scratch instance")
	fs.StringVar(&c.llmModel, "llm-model", "qwen3:4b-instruct-2507-q4_K_M", "model the scratch instance derives knowledge with")
	fs.StringVar(&c.embedModel, "embed-model", "snowflake-arctic-embed2", "embedding model of the scratch instance")
	fs.IntVar(&c.ingestTries, "ingest-tries", 3, "run: attempts per document before giving up")
	fs.DurationVar(&c.ingestTimeout, "ingest-timeout", 100*time.Second, "run: longest a document job may take before the scratch daemon is restarted and the document retried")
	fs.IntVar(&c.embedDim, "embed-dim", 1024, "embedding dimension of -embed-model")
	fs.StringVar(&c.surfaces, "surfaces", "find,compose", "built-in surfaces to ask: find, compose")
	fs.Var(&c.custom, "surface", "extra surface as name=args, ctxt arguments with {query} {lang} {instance} {server} {tags} {structure}; repeatable")
	fs.IntVar(&c.limit, "limit", 10, "find: result limit")
	fs.StringVar(&c.instanceCfg, "instance-config", "", "dpkms serve -c override with {lang}, e.g. key={lang}; asks each instance language on its own restart. Empty: no such setting exists, runs are scored against both instance languages")
	fs.BoolVar(&c.ingestOnly, "ingest-only", false, "run: ingest and stop")
	fs.BoolVar(&c.skipIngest, "skip-ingest", false, "run: reuse the scratch instance data of this label")
	fs.StringVar(&c.instanceLangs, "instance-langs", "en,fr", "run: instance languages -instance-config asks, in order")
	fs.DurationVar(&c.askTimeout, "ask-timeout", 5*time.Minute, "run: longest one request may take (a slower writer model needs more)")
	fs.StringVar(&c.only, "only", "", "run: comma list of request ids to ask")

	fs.StringVar(&c.judgeEndpoint, "judge-endpoint", "", "OpenAI-compatible API root of the judge")
	fs.StringVar(&c.judgeModel, "judge-model", "", "judge model (main)")
	fs.StringVar(&c.judgeModel2, "judge-model2", "", "second judge model, for agreement")
	fs.StringVar(&c.judgeKeyEnv, "judge-key-env", "", "environment variable holding the judge key")
	fs.IntVar(&c.judgePerMin, "judge-per-min", 18, "judge calls per minute per model")
	fs.IntVar(&c.judgeParallel, "judge-parallel", 6, "judge calls in flight per model (the per-minute ceiling still applies)")
	fs.BoolVar(&c.noJudge, "no-judge", false, "score: deterministic checks only")
	fs.StringVar(&c.instances, "instances", "en,fr", "score: instance languages the runs are scored against")
	fs.Float64Var(&c.minCosine, "min-cosine", 0.75, "linkprobe: the claim linker's prefilter cosine")
	fs.Float64Var(&c.structCosine, "structure-min-cosine", 0.5, "linkprobe: the cosine floor of a pair that states different values of one measurement")
	_ = fs.Parse(os.Args[2:])
	var err error
	switch os.Args[1] {
	case "fetch":
		err = fetch(c)
	case "validate":
		err = validate(c)
	case "run":
		err = run(c)
	case "score":
		err = score(c)
	case "controls":
		err = controls(c)
	case "linkprobe":
		err = linkprobe(c)
	default:
		err = fmt.Errorf("unknown subcommand %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "consolidation-eval:", err)
		os.Exit(1)
	}
}
