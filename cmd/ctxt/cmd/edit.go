package cmd

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"
)

var editCmd = &cobra.Command{
	Use:   "edit <id> | edit --page <url>",
	Short: "Modify knowledge object metadata or a page's set note",
	Long: `Edit metadata for a knowledge object on the dpkms instance.

Editable fields are title, summary, tags, mentions, subtype, stance, note
and highlight colour.
The title is the object's first summary: --title replaces the summaries
with the new title, --summary replaces the first summary and keeps the
others, so the two can't be combined.

--stance sets your stance on the object (agree, lean-agree, neutral,
lean-disagree, disagree); --clear-stance removes it. Each change is kept
in the object's stance history. The stance is the instance owner's
alone: any other principal is refused (exit 5) and nothing is written.

--note replaces the object's note (the note given at capture);
--clear-note removes it. --color sets the colour a highlight is painted
in (` + storage.HighlightColorNames() + `); --clear-color removes it. Only a
highlight (a selection captured with its anchor) takes a colour; the
instance refuses it on any other object (exit 2). The note and the
colour are the instance owner's alone, like the stance: any other
principal is refused (exit 5) and nothing is written. The note of an
encrypted object is sealed with it and is not edited (exit 2).

--page URL edits the set note of a page instead of an object: the one
note on all the highlights captured from that page (ctxt capture
highlights prints it). Give the page's canonical URL, as capture
highlights takes it, and no id; --note replaces the set note and
--clear-note removes it, and no other field goes with --page. --page-file
F reads the URL from file F (- for stdin), keeping it out of shell
history. --if-version N applies the edit only while the set note is
still at version N (capture highlights prints it); otherwise nothing is
written and the command exits 4 naming the current version. A page
with no highlight takes no set note (exit 3). The set note is the
instance owner's alone: any other principal is refused (exit 5) and
nothing is written. On a page with an encrypted capture the instance
seals the set note, and it stays sealed after those highlights are
gone. Without the instance's key an edit of a sealed set note, a
--clear-note too, fails, nothing is written, and the command exits 70
saying to restore the key and run it again. While the page or any
capture of it is under an active hold, the set note is held with it:
--note and --clear-note are refused, nothing is written, and the
command exits 4 saying to see the hold with ctxt hold list and release
it first. The edit goes through PATCH /api/v1/captures/note
(write:objects); with --format json it prints the set note as the
instance answers it.

--if-version N applies the edit only while the object is still at
version N (ctxt show prints it); if someone changed it since, nothing is
written and the command exits 4 naming the current version. The version
is the instance owner's: any other principal's --if-version is refused
(exit 5) and nothing is written.

The edit goes to the instance through PATCH /api/v1/objects/{id} and
needs a token with write:objects (the writer or admin role). With
--format json it prints the updated object as the instance answers it.

Examples:
  # Update title
  ctxt edit obj_12345678 --title "New title"

  # Update tags
  ctxt edit obj_12345678 --tags "ux,onboarding,critical"

  # Update mentions
  ctxt edit obj_12345678 --mention "@ui.best-practice @ux.onboarding"

  # Update multiple fields
  ctxt edit obj_12345678 --title "New title" --tags "ux" --subtype "article"

  # Set your stance, only if nobody changed the object since version 3
  ctxt edit obj_12345678 --stance lean-agree --if-version 3

  # Clear your stance
  ctxt edit obj_12345678 --clear-stance

  # Edit a highlight's note and colour
  ctxt edit obj_12345678 --note "the key claim" --color cyan

  # Set, then clear, the set note of a page's highlights
  ctxt edit --page https://example.com/post --note "why these matter"
  ctxt edit --page https://example.com/post --clear-note`,
	Args: cobra.MaximumNArgs(1),
	RunE: runEdit,
}

func init() {
	rootCmd.AddCommand(editCmd)
	cliconv.WithSideEffect(editCmd, cliconv.SideEffectWrite)
	cliconv.WithExamples(editCmd, []cliconv.Example{
		{Title: "Update the title", Command: "ctxt edit obj_12345678 --title \"New title\""},
		{Title: "Replace tags", Command: "ctxt edit obj_12345678 --tags ux,onboarding,critical"},
		{Title: "Update multiple fields", Command: "ctxt edit obj_12345678 --title \"X\" --subtype article"},
		{Title: "Set your stance at a known version", Command: "ctxt edit obj_12345678 --stance agree --if-version 3"},
		{Title: "Edit a highlight's note and colour", Command: "ctxt edit obj_12345678 --note \"the key claim\" --color cyan"},
		{Title: "Set the set note of a page's highlights", Command: "ctxt edit --page https://example.com/post --note \"why these matter\""},
	})
	cliconv.WithNextSteps(editCmd, []cliconv.NextStep{
		{When: "on success", Suggest: "ctxt show <id>", Reason: "confirm the updated metadata"},
	})
	// "edit" is in kit's defaultIdempotency table (yes); the verb default
	// matches the field-update semantics (re-applying the same update
	// converges), so no override needed.

	editCmd.Flags().String("title", "", "replace the summaries with this title")
	editCmd.Flags().String("summary", "", "replace the first summary")
	editCmd.Flags().String("tags", "", "replace tags; separated by commas or spaces, a leading # is optional, case is kept, and a tag differing only in case from a stored one keeps the stored spelling")
	editCmd.Flags().StringArray("mention", nil, "replace mentions with @namespace.slug; repeatable, comma- or space-separated (e.g. --mention @client.acme,@project.foo)")
	editCmd.Flags().String("subtype", "", "update subtype")
	editCmd.Flags().String("stance", "", "set your stance: "+storage.StanceNames()+" (the owner's only)")
	editCmd.Flags().Bool("clear-stance", false, "remove your stance (the owner's only)")
	editCmd.Flags().String("note", "", "replace the note (the owner's only)")
	editCmd.Flags().Bool("clear-note", false, "remove the note (the owner's only)")
	editCmd.Flags().String("color", "", "set a highlight's colour: "+storage.HighlightColorNames()+" (the owner's only)")
	editCmd.Flags().Bool("clear-color", false, "remove a highlight's colour (the owner's only)")
	editCmd.Flags().String("page", "", "edit the set note of this page's highlights (its canonical URL) instead of an object; with --note or --clear-note only")
	editCmd.Flags().String("page-file", "", "read the --page URL from file F (- for stdin)")
	editCmd.Flags().Int64("if-version", 0, "apply only while the object is at this version (ctxt show prints it); otherwise exit 4")
}

// editField is one edited field, in the order edit reports them.
type editField struct{ name, value string }

func runEdit(cmd *cobra.Command, args []string) error {
	if cmd.Flags().Changed("page") || cmd.Flags().Changed("page-file") {
		return runEditPage(cmd, args)
	}
	if len(args) != 1 {
		return output.UsageError("give one object id (ctxt edit <id>), or --page <url> to edit a page's set note")
	}
	id := args[0]
	flag := func(name string) string {
		v, _ := cmd.Flags().GetString(name)
		return v
	}

	var patch dpkmsclient.ObjectPatch
	var fields []editField
	if v := flag("title"); v != "" {
		patch.Title = &v
		fields = append(fields, editField{"title", v})
	}
	if v := flag("summary"); v != "" {
		patch.Summary = &v
		fields = append(fields, editField{"summary", v})
	}
	if v := flag("tags"); v != "" {
		tags, err := taglabel.Parse([]string{v})
		if err != nil {
			return output.UsageError("--tags: " + err.Error())
		}
		if len(tags) == 0 {
			// "#" or "+" names no tag: refuse rather than clear every tag.
			return output.UsageError(fmt.Sprintf("--tags %s names no tag; to keep the tags, leave --tags out", strconv.QuoteToASCII(v)))
		}
		tags = typedForms(tags)
		patch.Tags = &tags
		fields = append(fields, editField{"tags", v})
	}
	ms, err := parseMentionList(listFlag(cmd, "mention", ""))
	if err != nil {
		return err
	}
	if len(ms) > 0 {
		patch.Mentions = &ms
		fields = append(fields, editField{"mentions", strings.Join(ms, " ")})
	}
	if v := flag("subtype"); v != "" {
		patch.Subtype = &v
		fields = append(fields, editField{"subtype", v})
	}
	clearStance, _ := cmd.Flags().GetBool("clear-stance")
	if cmd.Flags().Changed("stance") && clearStance {
		return output.UsageError("--stance and --clear-stance cannot be combined")
	}
	if cmd.Flags().Changed("stance") {
		st, err := storage.ParseStance(flag("stance"))
		if err != nil {
			return output.UsageError("--stance: " + err.Error())
		}
		patch.Stance = storage.OptionalStance{Set: true, Value: &st}
		fields = append(fields, editField{"stance", string(st)})
	}
	if clearStance {
		patch.Stance = storage.OptionalStance{Set: true}
		fields = append(fields, editField{"stance", "(cleared)"})
	}
	noteFields, err := editNoteFlags(cmd, &patch)
	if err != nil {
		return err
	}
	fields = append(fields, noteFields...)
	if cmd.Flags().Changed("if-version") {
		v, _ := cmd.Flags().GetInt64("if-version")
		if v < 1 {
			return output.UsageError(fmt.Sprintf("--if-version %d: want a version >= 1, as ctxt show prints it", v))
		}
		patch.IfVersion = v
	}
	if len(fields) == 0 {
		e := output.UsageError("no fields to update")
		e.SuggestedFix = "pass at least one of --title, --summary, --tags, --mention, --subtype, --stance, --clear-stance, --note, --clear-note, --color, --clear-color"
		return e
	}

	client, err := newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
	if err != nil {
		return err
	}
	obj, err := client.UpdateObject(cmd.Context(), id, patch)
	if err != nil {
		return err
	}

	w := cmd.OutOrStdout()
	if isJSONOutput() {
		return outputJSON(w, obj)
	}
	fmt.Fprintf(w, "Updated %s\n", id)
	for _, f := range fields {
		fmt.Fprintf(w, "  %s: %s\n", f.name, f.value)
	}
	if obj.Version > 0 {
		fmt.Fprintf(w, "  version: %d\n", obj.Version)
	}
	return nil
}

// editNoteFlags sets the note and highlight colour of patch from
// --note, --clear-note, --color and --clear-color, and returns the
// fields they edit. A flag with its clear, an empty --note and a colour
// outside the set are usage errors.
func editNoteFlags(cmd *cobra.Command, patch *dpkmsclient.ObjectPatch) ([]editField, error) {
	var fields []editField
	clearNote, _ := cmd.Flags().GetBool("clear-note")
	switch {
	case cmd.Flags().Changed("note") && clearNote:
		return nil, output.UsageError("--note and --clear-note cannot be combined")
	case cmd.Flags().Changed("note"):
		v, _ := cmd.Flags().GetString("note")
		if v == "" {
			return nil, output.UsageError("--note is empty; to remove the note, pass --clear-note")
		}
		patch.Note = &v
		fields = append(fields, editField{"note", v})
	case clearNote:
		empty := ""
		patch.Note = &empty
		fields = append(fields, editField{"note", "(cleared)"})
	}
	clearColor, _ := cmd.Flags().GetBool("clear-color")
	switch {
	case cmd.Flags().Changed("color") && clearColor:
		return nil, output.UsageError("--color and --clear-color cannot be combined")
	case cmd.Flags().Changed("color"):
		v, _ := cmd.Flags().GetString("color")
		c, err := storage.ParseHighlightColor(v)
		if err != nil {
			return nil, output.UsageError("--color: " + err.Error())
		}
		patch.HighlightColor = storage.OptionalHighlightColor{Set: true, Value: &c}
		fields = append(fields, editField{"color", string(c)})
	case clearColor:
		patch.HighlightColor = storage.OptionalHighlightColor{Set: true}
		fields = append(fields, editField{"color", "(cleared)"})
	}
	return fields, nil
}

// objectOnlyEditFlags are the edit flags that change an object, never a
// page's set note.
var objectOnlyEditFlags = []string{"title", "summary", "tags", "mention", "subtype", "stance", "clear-stance", "color", "clear-color"}

// runEditPage sets or clears the set note of the page --page (or
// --page-file) names: no id, and no flag but --note or --clear-note
// and --if-version.
func runEditPage(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return output.UsageError("--page edits a page's set note, not an object: drop the id " + strconv.QuoteToASCII(args[0]))
	}
	for _, name := range objectOnlyEditFlags {
		if cmd.Flags().Changed(name) {
			return output.UsageError("--" + name + " edits an object; --page takes only --note or --clear-note, and --if-version")
		}
	}
	note, shown, err := pageNoteFlag(cmd)
	if err != nil {
		return err
	}
	var ifVersion int64
	if cmd.Flags().Changed("if-version") {
		if ifVersion, _ = cmd.Flags().GetInt64("if-version"); ifVersion < 1 {
			return output.UsageError(fmt.Sprintf("--if-version %d: want a version >= 1, as capture highlights prints it", ifVersion))
		}
	}
	source, err := flagOrFile(&textInputs{cmd: cmd}, "page", "page-file")
	if err != nil {
		return err
	}
	if source == "" {
		return output.UsageError("--page is empty: give the page's canonical URL")
	}
	client, err := newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
	if err != nil {
		return err
	}
	raw, err := client.SetPageNote(cmd.Context(), source, note, ifVersion)
	if err != nil {
		return err
	}
	var served struct {
		Version int64 `json:"version"`
	}
	if err := json.Unmarshal(raw, &served); err != nil {
		return fmt.Errorf("edit --page: decode answer: %w", err)
	}
	w := cmd.OutOrStdout()
	if isJSONOutput() {
		return outputServed(w, raw)
	}
	fmt.Fprintf(w, "Updated the set note of %s\n  note: %s\n  version: %d\n", source, shown, served.Version)
	return nil
}

// pageNoteFlag reads --note or --clear-note for a page's set note: the
// note to send ("" clears) and how edit reports it. Neither, both or an
// empty --note is a usage error.
func pageNoteFlag(cmd *cobra.Command) (note, shown string, err error) {
	clearNote, _ := cmd.Flags().GetBool("clear-note")
	switch {
	case cmd.Flags().Changed("note") && clearNote:
		return "", "", output.UsageError("--note and --clear-note cannot be combined")
	case cmd.Flags().Changed("note"):
		v, _ := cmd.Flags().GetString("note")
		if v == "" {
			return "", "", output.UsageError("--note is empty; to remove the set note, pass --clear-note")
		}
		return v, v, nil
	case clearNote:
		return "", "(cleared)", nil
	}
	e := output.UsageError("no set note to update")
	e.SuggestedFix = "pass --note TEXT or --clear-note with --page"
	return "", "", e
}
