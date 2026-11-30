// Command xlang-eval measures whether an English pivot layer improves
// cross-language retrieval. Subcommands run in order:
//
//	fetch      download the public corpus (Wikipedia) into the work dir
//	validate   check queries against the fetched text (exact terms present)
//	translate  translate French docs and queries to English (local Ollama)
//	run        index, query, score and print the report
//
// The corpus text never enters the repo: fixtures hold titles and a lock
// file of URL, revision and hash. See docs/analysis for the findings.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

type config struct {
	work     string
	fixtures string
	ollama   string
	model    string
	embed    string
	lock     bool
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: xlang-eval <fetch|validate|translate|run> [flags]")
		os.Exit(2)
	}
	cache, _ := os.UserCacheDir()
	var c config
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	fs.StringVar(&c.work, "work", filepath.Join(cache, "xlang-eval"), "work dir for fetched text, translations and results")
	fs.StringVar(&c.fixtures, "fixtures", "", "fixtures dir (default: package fixtures)")
	fs.StringVar(&c.ollama, "ollama", "http://127.0.0.1:11435", "Ollama base URL")
	fs.StringVar(&c.model, "model", "qwen3:4b-instruct-2507-q4_K_M", "translation model")
	fs.StringVar(&c.embed, "embed", "snowflake-arctic-embed2", "embedding model")
	fs.BoolVar(&c.lock, "lock", false, "fetch: rewrite corpus.lock.json")
	_ = fs.Parse(os.Args[2:])
	var err error
	switch os.Args[1] {
	case "fetch":
		err = fetch(c)
	case "validate":
		err = validate(c)
	case "translate":
		err = translate(c)
	case "run":
		err = run(c)
	default:
		err = fmt.Errorf("unknown subcommand %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "xlang-eval:", err)
		os.Exit(1)
	}
}
