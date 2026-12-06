package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/citation"
	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/cli/cliformat"
	"github.com/ideacrafterslabs/ctxt/internal/content"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"hop.top/kit/go/console/output"
)

// contentTimeout bounds one generation call: a model on a laptop is slow.
const contentTimeout = 15 * time.Minute

// formatsAnnotation lists the --format values a command accepts beyond the
// formats every command does (see cliformat.ValidateActive).
const formatsAnnotation = cliformat.ExtraFormatsAnnotation

var contentCmd = &cobra.Command{
	Use:     "content [type | instruction]",
	Aliases: []string{"compose"},
	Short:   "Generate content from knowledge",
	Long: `Generate content from a scope of your knowledge: a named type, a free
instruction, or a template. compose is a permanent alias.

The text is written on the dpkms instance ctxt resolves (--server,
--instance, CTXT_INSTANCE, ctxt instance use, then config), by the model of
providers.content (providers.llm when unset). Every claim cites its source
as [ref:ID]; a citation to anything outside the scope is stripped, and text
that cites nothing is refused.

Modes:
  ctxt content brief|plan|summary|draft [scope]   a named type
  ctxt content "<instruction>" [scope]            a free instruction
  ctxt content --template <file> [scope]          fill a template
  --prompt                                        read the positional as an
                                                  instruction even if it is a
                                                  type word

A template is a text file with slots: {{name}} (required), {{name?}}
(optional), {{name: hint for the writer}} and {{?name}} (optional, and its
line is dropped when unfilled); \{{ is a literal. The rest is copied as it
is. A slot is filled only with a value from one object of the scope plus a
quote that occurs in that object's text (whitespace and case aside);
anything else stays [[UNFILLED: name]] and the command still exits 0.
--strict exits 2 instead when a required slot is unfilled. --format json
lists each slot with its source and quote. A template may open with
front matter between --- lines: format: markdown|slides|email and a
description.

Types:
  brief   - decisions and open items
  plan    - ordered actions with owners
  summary - faithful condensation
  draft   - publish-ready prose

With no usable model a named type lists its sources instead (the output is
marked degraded); an instruction or a template fails with exit 70. --no-llm asks for that
listing on purpose.

Scope. Flags AND together; an empty scope is a usage error:
  --tagged     tags: a comma list, a repeated flag, or both; any listed tag
               matches. A leading + requires a tag (+a,+b,+c needs all three;
               +a,b,+c needs a and c, and b only ranks). Quote a tag that
               holds spaces.
  --mention    one mention (@ns.slug or a ctxt:// URI)
  --since, --until   creation range
  --source     a watched folder path prefix, an adapter name or a source-key
               prefix
  --session    one session
  --id         explicit objects (repeatable)
  --query      narrow the rest to full-text hits
Objects are ranked (tags matched, relevance to --query, newest) and packed
to the model's budget; the note on stderr says how many were left out.
Objects this command saved are left out unless --include-generated.

Output. --format selects markdown (the default), slides (one slide per
--- block), email (Subject: line and plain text) or json (title, topics,
body, citations and sources as one document). With no --format an
instruction that says slides or email picks it. --titled asks for a title
and at most two justified topics; json implies it.

--save stores the result as a private generated object linked to the
sources it cites, classed as the union of theirs, with no tag but those
given by --tag; the same input again reinforces it (--new forces another).
A hosted model is never sent personal-class or encrypted objects unless
providers.content.egress allows them.`,
	Args: cobra.MaximumNArgs(1),
	RunE: runContent,
	Annotations: map[string]string{
		formatsAnnotation: strings.Join([]string{content.FormatSlides, content.FormatEmail}, ","),
	},
}

func init() {
	rootCmd.AddCommand(contentCmd)
	cliconv.WithSideEffect(contentCmd, cliconv.SideEffectWrite)
	cliconv.WithExamples(contentCmd, []cliconv.Example{
		{Title: "Generate a brief from tagged knowledge", Command: "ctxt content brief --tagged ux"},
		{Title: "Brief of the last 30 days: a and c required, b ranks first", Command: "ctxt content brief --tagged +a,b,+c --since 30d"},
		{Title: "A free instruction over a scope", Command: `ctxt content "into a 10 slide presentation" --tagged launch --since 1w`},
		{Title: "Fill a template from research in a watched folder", Command: "ctxt content --template cold-email.md --source /notes/research/ --strict"},
		{Title: "Write from a watched folder, as an email", Command: `ctxt content "a cold email to the CTO" --source /notes/research/ --format email`},
		{Title: "Store the result with its sources linked", Command: `ctxt content "merge into one piece" --id a --id b --format json --save`},
		{Title: "Write a draft to a file", Command: "ctxt content draft --tagged launch --output-file launch.md"},
	})
	cliconv.WithNextSteps(contentCmd, []cliconv.NextStep{
		{When: "on success", Suggest: "ctxt show <id>", Reason: "review a saved result or a cited source"},
		{When: "if results miss context", Suggest: "ctxt find <topic>", Reason: "verify what knowledge was available"},
	})
	// LLM-backed generation is non-deterministic: the same inputs may
	// produce different outputs across runs.
	cliconv.WithIdempotency(contentCmd, cliconv.IdempotencyNo)

	f := contentCmd.Flags()
	// Scope.
	f.String("mention", "", "focus on one mention (@ns.slug or ctxt:// URI)")
	addTaggedFlag(contentCmd)
	f.String("since", "", sinceFlagUsage)
	f.String("until", "", untilFlagUsage)
	f.String("collection", "", "members of a collection (reserved until collections ship)")
	f.String("source", "", "a watched folder path prefix, an adapter name or a source-key prefix")
	f.String("session", "", "one session")
	f.StringArray("id", nil, "an explicit object; repeat for several")
	f.String("query", "", "narrow the scope to objects matching this full-text query")
	f.Bool("include-generated", false, "include objects this command saved earlier")

	// Mode and generation.
	f.Bool("prompt", false, "read the argument as an instruction even if it is a type word")
	f.String("template", "", "fill the slots of this template file (- reads stdin)")
	f.Bool("strict", false, "with --template: exit 2 when a required slot stays unfilled")
	f.Bool("no-llm", false, "list the sources deterministically; call no model (named types)")
	f.Bool("titled", false, "ask for a title and at most two justified topics")

	// Output. -o is reserved by kit's --output (write path), so
	// --output-file is long-name only.
	f.String("output-file", "", "write to file")
	f.Bool("no-citations", false, "leave the inline [ref:ID] markers and the reference table out")
	f.String("export", formatMarkdown, "legacy output: markdown, or json for the original document shape")

	// Storage.
	f.Bool("save", false, "store the result as a private generated object linked to its sources")
	f.Bool("new", false, "with --save: store a new object even if this input was saved before")
	f.StringArray("tag", nil, "with --save: a tag for the saved object (never added for you)")

	for _, name := range []string{
		"mention", "tagged", "since", "until", "collection", "source", "session", "id", "query",
		"include-generated", "prompt", "template", "strict", "no-llm", "titled", "output-file", "no-citations", "export",
		"save", "new", "tag",
	} {
		_ = viper.BindPFlag("content."+name, f.Lookup(name))
	}
}

// contentFormat maps the active --format to the generation format and
// whether it is a document of its own (json, yaml) printed whole.
func contentFormat() (format string, document bool, err error) {
	switch f := cliformat.Active(); f {
	case cliformat.Table, "":
		return "", false, nil
	case output.JSON:
		return content.FormatJSON, true, nil
	case output.YAML:
		return content.FormatJSON, true, nil
	case cliformat.Markdown, cliformat.MarkdownShort:
		return content.FormatMarkdown, false, nil
	case content.FormatSlides, content.FormatEmail:
		return f, false, nil
	default:
		return "", false, output.UsageError(fmt.Sprintf("--format %s: content writes markdown, slides, email or json", f))
	}
}

// contentRequest builds the API request the flags and argument name.
func contentRequest(cmd *cobra.Command, args []string) (content.Request, error) {
	req, err := contentMode(cmd, args)
	if err != nil {
		return req, err
	}
	tags, err := parseTaggedFlag(cmd)
	if err != nil {
		return req, err
	}
	sc := &req.Scope
	sc.Tagged = tags.String()
	sc.Mention = viper.GetString("content.mention")
	sc.Collection = viper.GetString("content.collection")
	sc.Source = viper.GetString("content.source")
	sc.Session = viper.GetString("content.session")
	sc.Query = viper.GetString("content.query")
	sc.IDs = viper.GetStringSlice("content.id")
	if sc.Since, sc.Until, err = dateRange(viper.GetString("content.since"), viper.GetString("content.until")); err != nil {
		return req, err
	}

	format, _, err := contentFormat()
	if err != nil {
		return req, err
	}
	export := viper.GetString("content.export")
	switch export {
	case formatMarkdown, formatJSON, "":
	default:
		return req, output.UsageError(fmt.Sprintf("unknown export format: %s (expected markdown or json)", export))
	}
	o := &req.Options
	o.Format = format
	o.Titled = viper.GetBool("content.titled")
	o.NoLLM = viper.GetBool("content.no-llm")
	o.NoCitations = viper.GetBool("content.no-citations")
	o.IncludeGenerated = viper.GetBool("content.include-generated")
	o.Save = viper.GetBool("content.save")
	o.New = viper.GetBool("content.new")
	o.Tags = viper.GetStringSlice("content.tag")
	o.Strict = viper.GetBool("content.strict")
	if (o.New || len(o.Tags) > 0) && !o.Save {
		return req, output.UsageError("--new and --tag only apply with --save")
	}
	if req.Mode == content.ModeType && !content.IsType(req.Type) {
		return req, output.UsageError(fmt.Sprintf("unknown composition type: %s (expected %s)", req.Type, strings.Join(content.Types, "|")))
	}
	return req, nil
}

// contentMode reads the mode and its input from the argument and
// --template: a type word, an instruction, or a template file.
func contentMode(cmd *cobra.Command, args []string) (content.Request, error) {
	if path := viper.GetString("content.template"); path != "" {
		if len(args) > 0 {
			return content.Request{}, output.UsageError("give a template or a type or an instruction, not both")
		}
		text, err := readTemplate(cmd, path)
		if err != nil {
			return content.Request{}, err
		}
		return content.Request{Mode: content.ModeTemplate, Template: text}, nil
	}
	if len(args) == 0 {
		e := output.UsageError("nothing to generate: give a type (brief, plan, summary, draft), an instruction or --template")
		e.SuggestedFix = `for example: ctxt content brief --tagged ux, or ctxt content "into 5 slides" --since 1w`
		return content.Request{}, e
	}
	if arg := args[0]; viper.GetBool("content.prompt") || !content.IsType(arg) {
		return content.Request{Mode: content.ModePrompt, Instruction: arg}, nil
	}
	return content.Request{Mode: content.ModeType, Type: args[0]}, nil
}

// maxTemplateFile bounds a template read from disk or stdin; the server
// refuses a larger template anyway.
const maxTemplateFile = 1 << 20

// readTemplate reads the template file at path, or stdin for "-".
func readTemplate(cmd *cobra.Command, path string) (string, error) {
	r := cmd.InOrStdin()
	if path != "-" {
		f, err := os.Open(path) // #nosec G304 -- the operator names their own template file
		if err != nil {
			e := output.UsageError("--template: " + err.Error())
			return "", e
		}
		defer f.Close()
		r = f
	}
	b, err := io.ReadAll(io.LimitReader(r, maxTemplateFile))
	if err != nil {
		return "", fmt.Errorf("read template: %w", err)
	}
	return string(b), nil
}

func runContent(cmd *cobra.Command, args []string) error {
	req, err := contentRequest(cmd, args)
	if err != nil {
		return err
	}
	if req.Scope.IsEmpty() {
		return contentScopeError()
	}

	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	client, err := newDpkmsClient(cmd, contentTimeout)
	if err != nil {
		return err
	}
	res, err := client.Content(ctx, req)
	if err != nil {
		return contentError(req, err)
	}
	return writeContent(cmd, res)
}

// contentScopeError is the usage error of a request with no scope.
func contentScopeError() error {
	e := output.UsageError("no scope: give --tagged, --mention, --since/--until, --source, --session, --id or --query")
	e.SuggestedFix = "name what to write from, for example: ctxt content brief --tagged ux, or --since 1w"
	return e
}

// contentError turns a request failure into the CLI's. A scope that
// selected nothing keeps the answer compose always gave a named type: a
// line on stdout and exit 0; an instruction has nothing to write from.
func contentError(req content.Request, err error) error {
	var re *dpkmsclient.RemoteError
	if errors.As(err, &re) && re.Code == dpkmsclient.CodeContentNoObjects && req.Mode == content.ModeType {
		fmt.Println("No matching objects found for composition.")
		return nil
	}
	return err
}

// writeContent prints res as the flags ask, and a note on stderr when the
// run was degraded or left objects out.
func writeContent(cmd *cobra.Command, res *content.Result) error {
	errw := cmd.ErrOrStderr()
	if res.Degraded {
		fmt.Fprintf(errw, "note: degraded: %s; listed the sources instead\n", orDefault(res.DegradedReason, "no usable model"))
	}
	if res.Dropped > 0 {
		fmt.Fprintf(errw, "note: %d objects used, %d left out (over the context budget or kept from a hosted model)\n", res.Used, res.Dropped)
	}
	if len(res.StrippedRefs) > 0 {
		fmt.Fprintf(errw, "note: removed citations to objects outside the scope: %s\n", strings.Join(res.StrippedRefs, ", "))
	}
	if len(res.Unfilled) > 0 {
		fmt.Fprintf(errw, "note: %d slots unfilled: %s\n", len(res.Unfilled), strings.Join(res.Unfilled, ", "))
	}
	if res.ObjectID != "" {
		fmt.Fprintf(errw, "saved as %s\n", res.ObjectID)
	}

	out, err := renderContent(res)
	if err != nil {
		return err
	}
	if outputFile := viper.GetString("content.output-file"); outputFile != "" {
		if err := os.WriteFile(outputFile, []byte(out), 0o600); err != nil {
			return fmt.Errorf("write file: %w", err)
		}
		fmt.Printf("Composition written to %s\n", outputFile)
		return nil
	}
	fmt.Print(out)
	return nil
}

// legacyContent is the document `--export json` always printed.
type legacyContent struct {
	Type        string              `json:"type"`
	Content     string              `json:"content"`
	Citations   []citation.Citation `json:"citations"`
	SourceIDs   []string            `json:"source_ids"`
	GeneratedAt time.Time           `json:"generated_at"`
}

// renderContent is the text to print: the whole result for --format
// json or yaml, the legacy document for --export json, else the body.
func renderContent(res *content.Result) (string, error) {
	var b strings.Builder
	if _, document, _ := contentFormat(); document {
		if err := cliformat.Encode(&b, res); err != nil {
			return "", fmt.Errorf("marshal: %w", err)
		}
		return b.String(), nil
	}
	if viper.GetString("content.export") == formatJSON {
		ids := make([]string, 0, len(res.Sources))
		for _, s := range res.Sources {
			ids = append(ids, s.ID)
		}
		doc, err := json.MarshalIndent(legacyContent{
			Type: res.Type, Content: res.Body, Citations: res.Citations, SourceIDs: ids, GeneratedAt: res.GeneratedAt,
		}, "", "  ")
		if err != nil {
			return "", fmt.Errorf("marshal: %w", err)
		}
		return string(doc), nil
	}
	return res.Body, nil
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
