package cmd

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/cli/cliformat"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

var collectionCmd = &cobra.Command{
	Use:     "collection",
	Aliases: []string{"collections"},
	Short:   "Manage collections and their items",
	Long: `Create, list, inspect, update membership, and delete collections.

Examples:
  # Create a selection collection
  ctxt collection create "Favorite Episodes" --medium podcast

  # List all collections
  ctxt collection list

  # Inspect a collection and its items
  ctxt collection show col_12345678

  # Add an object to a collection
  ctxt collection add col_12345678 obj_abcdef01 --key ep:1

  # Remove an item from a collection
  ctxt collection remove col_12345678 ep:1

  # Delete a collection
  ctxt collection delete col_12345678 --confirm-token=<sha>`,
}

var collectionCreateCmd = &cobra.Command{
	Use:   "create <name>",
	Short: "Create a selection collection",
	Long:  `Create a new hand-picked selection collection.`,
	Args:  cobra.ExactArgs(1),
	RunE:  runCollectionCreate,
}

var collectionListCmd = &cobra.Command{
	Use:   "list",
	Short: "List collections",
	Long:  `List feed and selection collections.`,
	Args:  cobra.NoArgs,
	RunE:  runCollectionList,
}

var collectionShowCmd = &cobra.Command{
	Use:   "show <name-or-id>",
	Short: "Show a collection and its items",
	Long:  `Display a collection's metadata, settings, and member items.`,
	Args:  cobra.ExactArgs(1),
	RunE:  runCollectionShow,
}

var collectionAddCmd = &cobra.Command{
	Use:   "add <name-or-id> <url-or-object-id>...",
	Short: "Add objects or episode URLs to a collection",
	Long:  `Add one or more existing knowledge objects or episode URLs to a collection.`,
	Args:  cobra.MinimumNArgs(2),
	RunE:  runCollectionAdd,
}

var collectionRemoveCmd = &cobra.Command{
	Use:   "remove <name-or-id> <item-key>",
	Short: "Remove an item from a collection",
	Long:  `Unlink an item key from a collection without deleting the underlying object.`,
	Args:  cobra.ExactArgs(2),
	RunE:  runCollectionRemove,
}

var collectionDeleteCmd = &cobra.Command{
	Use:   "delete <name-or-id>",
	Short: "Delete a collection",
	Long:  "Delete a collection and its membership rows (objects stay).\n\n" + cliconv.DestructiveTokenHelp,
	Args:  cobra.ExactArgs(1),
	RunE:  runCollectionDelete,
}

func init() {
	rootCmd.AddCommand(collectionCmd)
	collectionCmd.AddCommand(
		collectionCreateCmd,
		collectionListCmd,
		collectionShowCmd,
		collectionAddCmd,
		collectionRemoveCmd,
		collectionDeleteCmd,
	)

	collectionCreateCmd.Flags().String("medium", "", "collection medium (feed|podcast|youtube)")
	collectionCreateCmd.Flags().String("pipeline", "", "override pipeline for items in the collection")
	collectionCreateCmd.Flags().String("language", "", "BCP-47 language hint for items in the collection")

	collectionListCmd.Flags().String("kind", "", "filter by kind (feed|selection)")
	collectionListCmd.Flags().Int("limit", 0, "maximum collections to return")
	collectionListCmd.Flags().Int("offset", 0, "pagination offset")

	collectionAddCmd.Flags().String("key", "", "item key within the collection (default: object ID)")
	collectionAddCmd.Flags().Bool("home", false, "mark this collection as the item's home collection")
	collectionAddCmd.Flags().Int("position", 0, "1-based position in the collection (0 appends)")

	cliconv.WithSideEffect(collectionCreateCmd, cliconv.SideEffectWrite)
	cliconv.WithExamples(collectionCreateCmd, []cliconv.Example{
		{Title: "Create a selection", Command: `ctxt collection create "Reading List"`},
		{Title: "Create a podcast selection with language hint", Command: `ctxt collection create "French Podcasts" --medium podcast --language fr`},
	})
	cliconv.WithNextSteps(collectionCreateCmd, []cliconv.NextStep{
		{When: "on success", Suggest: "ctxt collection add <collection-id> <object-id>", Reason: "add an object to the new collection"},
	})

	cliconv.WithSideEffect(collectionListCmd, cliconv.SideEffectRead)
	cliconv.WithExamples(collectionListCmd, []cliconv.Example{
		{Title: "List all collections", Command: "ctxt collection list"},
		{Title: "List only selections", Command: "ctxt collection list --kind selection"},
	})

	cliconv.WithSideEffect(collectionShowCmd, cliconv.SideEffectRead)
	cliconv.WithExamples(collectionShowCmd, []cliconv.Example{
		{Title: "Show a collection", Command: "ctxt collection show col_12345678"},
	})

	cliconv.WithSideEffect(collectionAddCmd, cliconv.SideEffectWrite)
	cliconv.WithIdempotency(collectionAddCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(collectionAddCmd, []cliconv.Example{
		{Title: "Add an object to a collection", Command: "ctxt collection add col_12345678 obj_abcdef01"},
		{Title: "Add with an explicit key", Command: "ctxt collection add col_12345678 obj_abcdef01 --key ep:42"},
		{Title: "Add episodes by URL to a named selection", Command: `ctxt collection add "sleep notes" https://youtu.be/dQw4w9WgXcQ`},
	})
	cliconv.WithNextSteps(collectionAddCmd, []cliconv.NextStep{
		{When: "after add", Suggest: "ctxt collection show <collection-id>", Reason: "inspect updated collection membership"},
	})

	cliconv.WithSideEffect(collectionRemoveCmd, cliconv.SideEffectWrite)
	cliconv.WithIdempotency(collectionRemoveCmd, cliconv.IdempotencyNo)
	cliconv.WithExamples(collectionRemoveCmd, []cliconv.Example{
		{Title: "Remove an item by key", Command: "ctxt collection remove col_12345678 ep:42"},
	})
	cliconv.WithNextSteps(collectionRemoveCmd, []cliconv.NextStep{
		{When: "after remove", Suggest: "ctxt collection show <collection-id>", Reason: "verify the item is no longer in the collection"},
	})

	cliconv.WithSideEffect(collectionDeleteCmd, cliconv.SideEffectDestructive)
	cliconv.WithDestructiveToken(collectionDeleteCmd)
	cliconv.WithExamples(collectionDeleteCmd, []cliconv.Example{
		{Title: "Delete a collection", Command: "ctxt collection delete col_12345678 --confirm-token=<sha>"},
	})
	cliconv.WithNextSteps(collectionDeleteCmd, []cliconv.NextStep{
		{When: "after delete", Suggest: "ctxt collection list", Reason: "verify the collection no longer appears"},
	})
}

type collectionRow struct {
	ID       string `table:"ID"`
	Kind     string `table:"Kind"`
	Name     string `table:"Name"`
	Medium   string `table:"Medium"`
	Pipeline string `table:"Pipeline"`
	Language string `table:"Language"`
}

func runCollectionCreate(cmd *cobra.Command, args []string) error {
	client, err := newDpkmsClient(cmd, 0)
	if err != nil {
		return err
	}
	medium, _ := cmd.Flags().GetString("medium")
	pipe, _ := cmd.Flags().GetString("pipeline")
	lang, _ := cmd.Flags().GetString("language")

	req := dpkmsclient.CollectionCreate{
		Name:    strings.TrimSpace(args[0]),
		Kind:    storage.CollectionKindSelection,
		Medium:  strings.TrimSpace(medium),
		Profile: explicitProfileName(cmd),
	}
	if pipe != "" || lang != "" {
		req.Settings = &storage.CollectionSettings{Pipeline: pipe, Language: lang}
	}
	col, err := client.CreateCollection(cmd.Context(), req)
	if err != nil {
		return fmt.Errorf("create collection: %w", err)
	}

	formatFlag, _ := cmd.Flags().GetString("format")
	if formatFlag == formatJSON || isJSONOutput() {
		return outputJSON(cmd.OutOrStdout(), col)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Collection ID: %s\n", col.ID)
	return nil
}

func runCollectionList(cmd *cobra.Command, _ []string) error {
	client, err := newDpkmsClient(cmd, 0)
	if err != nil {
		return err
	}
	kind, _ := cmd.Flags().GetString("kind")
	limit, _ := cmd.Flags().GetInt("limit")
	offset, _ := cmd.Flags().GetInt("offset")

	cols, err := client.ListCollections(cmd.Context(), dpkmsclient.CollectionQuery{
		Profile: explicitProfileName(cmd),
		Kind:    kind,
		Limit:   limit,
		Offset:  offset,
	})
	if err != nil {
		return fmt.Errorf("list collections: %w", err)
	}

	formatFlag, _ := cmd.Flags().GetString("format")
	if formatFlag == formatJSON || isJSONOutput() {
		return outputJSON(cmd.OutOrStdout(), map[string]any{"collections": cols, "total": len(cols)})
	}

	cr := make([]collectionRow, 0, len(cols))
	for _, c := range cols {
		cr = append(cr, collectionRow{
			ID:       c.ID,
			Kind:     c.Kind,
			Name:     c.Name,
			Medium:   c.Medium,
			Pipeline: c.Settings.Pipeline,
			Language: c.Settings.Language,
		})
	}
	if cliformat.Rows() {
		return cliformat.DispatchRows(cmd, cmd.OutOrStdout(), cr)
	}

	headers := []string{"ID", "KIND", "NAME", "MEDIUM", "PIPELINE", "LANGUAGE"}
	rows := make([][]string, 0, len(cr))
	for _, r := range cr {
		rows = append(rows, []string{r.ID, r.Kind, r.Name, r.Medium, r.Pipeline, r.Language})
	}
	printTable(cmd.OutOrStdout(), headers, rows)
	return nil
}

func runCollectionShow(cmd *cobra.Command, args []string) error {
	client, err := newDpkmsClient(cmd, 0)
	if err != nil {
		return err
	}
	colID, err := resolveCollectionTarget(cmd, client, args[0], explicitProfileName(cmd))
	if err != nil {
		return err
	}
	detail, err := client.GetCollection(cmd.Context(), colID)
	if err != nil {
		return fmt.Errorf("show collection %s: %w", colID, err)
	}

	formatFlag, _ := cmd.Flags().GetString("format")
	if formatFlag == formatJSON || isJSONOutput() {
		return outputJSON(cmd.OutOrStdout(), detail)
	}

	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "ID:       %s\n", detail.ID)
	fmt.Fprintf(out, "Name:     %s\n", detail.Name)
	fmt.Fprintf(out, "Kind:     %s\n", detail.Kind)
	fmt.Fprintf(out, "Medium:   %s\n", detail.Medium)
	if detail.ProfileID != "" {
		fmt.Fprintf(out, "Profile:  %s\n", detail.ProfileID)
	}
	if detail.FeedID != "" {
		fmt.Fprintf(out, "Feed ID:  %s\n", detail.FeedID)
	}
	if detail.Settings.Pipeline != "" {
		fmt.Fprintf(out, "Pipeline: %s\n", detail.Settings.Pipeline)
	}
	if detail.Settings.Language != "" {
		fmt.Fprintf(out, "Language: %s\n", detail.Settings.Language)
	}
	fmt.Fprintf(out, "Items:    %d\n", len(detail.Items))
	if len(detail.Items) > 0 {
		headers := []string{"POS", "ITEM KEY", "OBJECT ID", "HOME"}
		rows := make([][]string, 0, len(detail.Items))
		for _, it := range detail.Items {
			home := ""
			if it.Home {
				home = confirmYes
			}
			rows = append(rows, []string{strconv.Itoa(it.Position), it.ItemKey, it.ObjectID, home})
		}
		printTable(out, headers, rows)
	}
	return nil
}

type collectionAddEntry struct {
	Target   string `json:"target"`
	ObjectID string `json:"object_id,omitempty"`
	JobID    string `json:"job_id,omitempty"`
	ItemKey  string `json:"item_key,omitempty"`
	Added    bool   `json:"added,omitempty"`
	Status   string `json:"status"`
}

func isCollectionItemURL(raw string) bool {
	s := strings.TrimSpace(raw)
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

func runCollectionAdd(cmd *cobra.Command, args []string) error {
	client, err := newDpkmsClient(cmd, 0)
	if err != nil {
		return err
	}
	key, _ := cmd.Flags().GetString("key")
	home, _ := cmd.Flags().GetBool("home")
	pos, _ := cmd.Flags().GetInt("position")

	items := args[1:]
	if len(items) > 1 && (key != "" || pos > 0) {
		return output.UsageError("--key and --position require a single item argument")
	}

	profile := explicitProfileName(cmd)
	colID, err := resolveCollectionTarget(cmd, client, args[0], profile)
	if err != nil {
		return err
	}

	// Preserve exact legacy 2-arg object-ID output shape.
	if len(items) == 1 && !isCollectionItemURL(items[0]) {
		return runCollectionAddSingleObject(cmd, client, colID, items[0], key, home, pos)
	}

	results := make([]collectionAddEntry, 0, len(items))
	for _, target := range items {
		entry, err := addCollectionTarget(cmd, client, colID, target, profile, key, home, pos)
		if err != nil {
			return err
		}
		results = append(results, entry)
	}

	formatFlag, _ := cmd.Flags().GetString("format")
	if formatFlag == formatJSON || isJSONOutput() {
		return outputJSON(cmd.OutOrStdout(), map[string]any{
			"collection_id": colID,
			"results":       results,
		})
	}
	for _, r := range results {
		printCollectionAddEntry(cmd, colID, r)
	}
	return nil
}

func runCollectionAddSingleObject(
	cmd *cobra.Command,
	client *dpkmsclient.Client,
	colID, objID, key string,
	home bool,
	pos int,
) error {
	res, err := client.AddCollectionItem(cmd.Context(), colID, dpkmsclient.CollectionItemAdd{
		ObjectID: objID,
		ItemKey:  key,
		Home:     home,
		Position: pos,
	})
	if err != nil {
		return fmt.Errorf("add item to collection %s: %w", colID, err)
	}

	formatFlag, _ := cmd.Flags().GetString("format")
	if formatFlag == formatJSON || isJSONOutput() {
		return outputJSON(cmd.OutOrStdout(), res)
	}
	if res.Added {
		fmt.Fprintf(cmd.OutOrStdout(), "Added %s to collection %s (key: %s)\n", objID, colID, res.Item.ItemKey)
	} else {
		fmt.Fprintf(cmd.OutOrStdout(), "Item %s already in collection %s\n", objID, colID)
	}
	return nil
}

func addCollectionTarget(
	cmd *cobra.Command,
	client *dpkmsclient.Client,
	colID, target, profile, key string,
	home bool,
	pos int,
) (collectionAddEntry, error) {
	if isCollectionItemURL(target) {
		body := map[string]any{
			"content":    target,
			"type":       "url",
			"source":     target,
			"collection": colID,
		}
		if profile != "" {
			body["profile"] = profile
		}
		var res dpkmsclient.AnalyzeResult
		if err := client.Post(cmd.Context(), "/api/v1/analyze", body, &res); err != nil {
			return collectionAddEntry{}, fmt.Errorf("capture %s into collection %s: %w", target, colID, err)
		}
		if res.JobID != "" {
			return collectionAddEntry{Target: target, JobID: res.JobID, Status: "enqueued"}, nil
		}
		return collectionAddEntry{Target: target, ObjectID: res.ObjectID, Added: true, Status: "linked"}, nil
	}

	res, err := client.AddCollectionItem(cmd.Context(), colID, dpkmsclient.CollectionItemAdd{
		ObjectID: target,
		ItemKey:  key,
		Home:     home,
		Position: pos,
	})
	if err != nil {
		return collectionAddEntry{}, fmt.Errorf("add item %s to collection %s: %w", target, colID, err)
	}
	status := "already_in_collection"
	if res.Added {
		status = "added"
	}
	itemKey := ""
	if res.Item != nil {
		itemKey = res.Item.ItemKey
	}
	return collectionAddEntry{
		Target:   target,
		ObjectID: target,
		ItemKey:  itemKey,
		Added:    res.Added,
		Status:   status,
	}, nil
}

func printCollectionAddEntry(cmd *cobra.Command, colID string, r collectionAddEntry) {
	out := cmd.OutOrStdout()
	switch r.Status {
	case "enqueued":
		fmt.Fprintf(out, "Enqueued %s for collection %s (job: %s)\n", r.Target, colID, r.JobID)
	case "linked":
		fmt.Fprintf(out, "Linked existing object %s to collection %s (%s)\n", r.ObjectID, colID, r.Target)
	case "added":
		fmt.Fprintf(out, "Added %s to collection %s (key: %s)\n", r.ObjectID, colID, r.ItemKey)
	default:
		fmt.Fprintf(out, "Item %s already in collection %s\n", r.ObjectID, colID)
	}
}

func runCollectionRemove(cmd *cobra.Command, args []string) error {
	client, err := newDpkmsClient(cmd, 0)
	if err != nil {
		return err
	}
	colID, err := resolveCollectionTarget(cmd, client, args[0], explicitProfileName(cmd))
	if err != nil {
		return err
	}
	if err := client.RemoveCollectionItem(cmd.Context(), colID, args[1]); err != nil {
		return fmt.Errorf("remove item %s from collection %s: %w", args[1], colID, err)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Removed %s from collection %s\n", args[1], colID)
	return nil
}

func runCollectionDelete(cmd *cobra.Command, args []string) error {
	client, err := newDpkmsClient(cmd, 0)
	if err != nil {
		return err
	}
	colID, err := resolveCollectionTarget(cmd, client, args[0], explicitProfileName(cmd))
	if err != nil {
		return err
	}
	if err := client.DeleteCollection(cmd.Context(), colID); err != nil {
		return fmt.Errorf("delete collection %s: %w", colID, err)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Collection %s deleted\n", colID)
	return nil
}
