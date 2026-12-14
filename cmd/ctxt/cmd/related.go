package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

var relatedCmd = &cobra.Command{
	Use:   "related <object-id> | --draft",
	Short: "List objects related to an object, or to a capture draft",
	Long: `List related objects, in one of two forms that never mix.

ctxt related <object-id> lists the objects that share a mention with the
object, up to --depth hops away (GET /api/v1/objects/{id}/related). It sends
no text anywhere.

ctxt related --draft lists the objects related to text you are about to
capture (POST /api/v1/related): same page URL first, then shared mentions,
then similar content, and whether you captured the URL before. The draft's
URL comes from --url (or --url-file F), its title from --title-file F, its
text from --content-file F or --stdin, its entities from --mention. Only
this form sends text, and only to the embedder dpkms uses for similar
content.

Hosted embedders are refused unless --allow-hosted is given: the draft
carries no_hosted_embedding, so dpkms skips the similar leg rather than send
the text to a hosted (third-party) embedder. With --allow-hosted the CLI
first asks dpkms which model and embedder a draft would reach and prints
them to stderr, then sends the draft.

A positional argument is always an object id, even one named "draft".

` + urlHistoryNote + `

Examples:
  ctxt related obj_123
  ctxt related --draft --url https://example.com/post --content-file draft.md
  pbpaste | ctxt related --draft --url https://example.com/post --stdin --mention @person.ada`,
	Args: cobra.ArbitraryArgs,
	RunE: runRelated,
}

func init() {
	rootCmd.AddCommand(relatedCmd)
	f := relatedCmd.Flags()
	f.Int("depth", 0, "object form: mention hops to follow (default 1)")
	f.Int("limit", 0, fmt.Sprintf("at most N objects (draft form: 1 to %d, default %d)", service.RelatedMaxLimit, service.RelatedDefaultLimit))
	f.StringArray("mention", nil, "draft form: an entity the draft names, @namespace.name (repeatable)")
	addDraftFlags(relatedCmd)
	cliconv.WithSideEffect(relatedCmd, cliconv.SideEffectRead)
	cliconv.WithIdempotency(relatedCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(relatedCmd, []cliconv.Example{
		{Title: "Objects related to an object", Command: "ctxt related obj_123"},
		{Title: "Objects related to a draft", Command: "ctxt related --draft --url https://example.com/post --content-file draft.md"},
	})
}

func runRelated(cmd *cobra.Command, args []string) error {
	if err := refuseInlineText(cmd); err != nil {
		return err
	}
	draft, _ := cmd.Flags().GetBool("draft")
	switch {
	case len(args) > 1:
		return output.UsageError("give one object id")
	case draft && len(args) > 0:
		return output.UsageError("give an object id or --draft, not both")
	case !draft && len(args) == 0:
		return output.UsageError("give an object id, or --draft for a capture draft")
	case !draft && changed(cmd, append(draftFlagNames, "mention")...):
		return output.UsageError("draft flags need --draft")
	case draft && cmd.Flags().Changed("depth"):
		return output.UsageError("--depth applies to an object id, not a draft")
	}
	client, err := newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
	if err != nil {
		return err
	}
	if !draft {
		return relatedToObject(cmd, client, args[0])
	}
	return relatedToDraft(cmd, client)
}

// relatedToObject prints the objects sharing a mention with id.
func relatedToObject(cmd *cobra.Command, client *dpkmsclient.Client, id string) error {
	q := url.Values{}
	if d, _ := cmd.Flags().GetInt("depth"); d != 0 {
		q.Set("depth", strconv.Itoa(d))
	}
	if l, _ := cmd.Flags().GetInt("limit"); l != 0 {
		q.Set("limit", strconv.Itoa(l))
	}
	var raw json.RawMessage
	if err := client.Do(cmd.Context(), dpkmsclient.Request{
		Method: http.MethodGet, Path: "/api/v1/objects/" + url.PathEscape(id) + "/related", Query: q,
	}, &raw); err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if isJSONOutput() {
		return outputServed(out, raw)
	}
	var res struct {
		Data []*storage.KnowledgeObject `json:"data"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return fmt.Errorf("decode related objects: %w", err)
	}
	if len(res.Data) == 0 {
		fmt.Fprintln(out, "No related objects.")
		return nil
	}
	rows := make([][]string, 0, len(res.Data))
	for _, o := range res.Data {
		rows = append(rows, []string{o.ID, o.Type, service.ObjectTitle(o), o.CreatedAt.Format(time.RFC3339)})
	}
	printTable(out, []string{"ID", "Type", "Title", "Created"}, rows)
	return nil
}

// relatedDraftAnswer reads a served POST /related body. Stance is
// non-nil (possibly the JSON null) only on the owner's rows, which
// always carry the key.
type relatedDraftAnswer struct {
	Data []struct {
		ObjectID  string          `json:"object_id"`
		Title     string          `json:"title"`
		Type      string          `json:"type"`
		CreatedAt time.Time       `json:"created_at"`
		Reason    string          `json:"reason"`
		Stance    json.RawMessage `json:"stance"`
	} `json:"data"`
	SeenBefore *service.SeenBefore `json:"seen_before"`
	Embedding  string              `json:"embedding"`
}

// relatedToDraft sends the draft and prints the related objects.
func relatedToDraft(cmd *cobra.Command, client *dpkmsclient.Client) error {
	in := &textInputs{cmd: cmd}
	mentions, err := parseMentionList(listFlag(cmd, "mention", ""))
	if err != nil {
		return err
	}
	w := service.RelatedDraftWire{Mentions: mentions, Profile: activeProfileName(cmd)}
	w.Limit, _ = cmd.Flags().GetInt("limit")
	if w.URL, w.Title, w.Content, err = draftInputs(in); err != nil {
		return err
	}
	if w.URL == "" {
		return output.UsageError("a draft needs its page URL: --url U or --url-file F")
	}
	allow, _ := cmd.Flags().GetBool("allow-hosted")
	if allow {
		if err := discloseDraftReach(cmd, client); err != nil {
			return err
		}
	} else {
		w.NoHostedEmbedding = true
	}
	var raw json.RawMessage
	if err := client.Post(cmd.Context(), "/api/v1/related", w, &raw); err != nil {
		return err
	}
	var res relatedDraftAnswer
	if err := json.Unmarshal(raw, &res); err != nil {
		return fmt.Errorf("decode related objects: %w", err)
	}
	errOut := os.Stderr
	fmt.Fprintf(errOut, "embedding: %s\n", res.Embedding)
	if !allow {
		fmt.Fprintln(errOut, hostedRefusedLine)
	}
	out := cmd.OutOrStdout()
	if isJSONOutput() {
		return outputServed(out, raw)
	}
	if res.SeenBefore != nil {
		fmt.Fprintf(out, "Seen before: %d capture(s), newest %s (%s)\n", res.SeenBefore.Count, res.SeenBefore.ObjectID,
			res.SeenBefore.CapturedAt.Format(time.RFC3339))
	}
	if len(res.Data) == 0 {
		fmt.Fprintln(out, "No related objects.")
		return nil
	}
	// The owner's rows carry a stance key (null for none); nobody
	// else's do, and then the column is not shown.
	owner := false
	for _, r := range res.Data {
		if r.Stance != nil {
			owner = true
		}
	}
	headers := []string{"ID", "Reason", "Type", "Title"}
	if owner {
		headers = append(headers, "Stance")
	}
	rows := make([][]string, 0, len(res.Data))
	for _, r := range res.Data {
		row := []string{r.ObjectID, r.Reason, r.Type, r.Title}
		if owner {
			var s *storage.Stance
			_ = json.Unmarshal(r.Stance, &s)
			if s != nil {
				row = append(row, string(*s))
			} else {
				row = append(row, "")
			}
		}
		rows = append(rows, row)
	}
	printTable(out, headers, rows)
	return nil
}
