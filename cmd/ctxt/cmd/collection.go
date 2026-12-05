package cmd

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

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
	Use:   "show <id>",
	Short: "Show a collection and its items",
	Long:  `Display a collection's metadata, settings, and member items.`,
	Args:  cobra.ExactArgs(1),
	RunE:  runCollectionShow,
}

var collectionAddCmd = &cobra.Command{
	Use:   "add <collection-id> <object-id>",
	Short: "Add an object to a collection",
	Long:  `Add an existing knowledge object to a collection.`,
	Args:  cobra.ExactArgs(2),
	RunE:  runCollectionAdd,
}

var collectionRemoveCmd = &cobra.Command{
	Use:   "remove <collection-id> <item-key>",
	Short: "Remove an item from a collection",
	Long:  `Unlink an item key from a collection without deleting the underlying object.`,
	Args:  cobra.ExactArgs(2),
	RunE:  runCollectionRemove,
}

var collectionDeleteCmd = &cobra.Command{
	Use:   "delete <collection-id>",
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
	detail, err := client.GetCollection(cmd.Context(), args[0])
	if err != nil {
		return fmt.Errorf("show collection %s: %w", args[0], err)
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
				home = "yes"
			}
			rows = append(rows, []string{strconv.Itoa(it.Position), it.ItemKey, it.ObjectID, home})
		}
		printTable(out, headers, rows)
	}
	return nil
}

func runCollectionAdd(cmd *cobra.Command, args []string) error {
	client, err := newDpkmsClient(cmd, 0)
	if err != nil {
		return err
	}
	key, _ := cmd.Flags().GetString("key")
	home, _ := cmd.Flags().GetBool("home")
	pos, _ := cmd.Flags().GetInt("position")

	res, err := client.AddCollectionItem(cmd.Context(), args[0], dpkmsclient.CollectionItemAdd{
		ObjectID: args[1],
		ItemKey:  key,
		Home:     home,
		Position: pos,
	})
	if err != nil {
		return fmt.Errorf("add item to collection %s: %w", args[0], err)
	}

	formatFlag, _ := cmd.Flags().GetString("format")
	if formatFlag == formatJSON || isJSONOutput() {
		return outputJSON(cmd.OutOrStdout(), res)
	}
	if res.Added {
		fmt.Fprintf(cmd.OutOrStdout(), "Added %s to collection %s (key: %s)\n", args[1], args[0], res.Item.ItemKey)
	} else {
		fmt.Fprintf(cmd.OutOrStdout(), "Item %s already in collection %s\n", args[1], args[0])
	}
	return nil
}

func runCollectionRemove(cmd *cobra.Command, args []string) error {
	client, err := newDpkmsClient(cmd, 0)
	if err != nil {
		return err
	}
	if err := client.RemoveCollectionItem(cmd.Context(), args[0], args[1]); err != nil {
		return fmt.Errorf("remove item %s from collection %s: %w", args[1], args[0], err)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Removed %s from collection %s\n", args[1], args[0])
	return nil
}

func runCollectionDelete(cmd *cobra.Command, args []string) error {
	client, err := newDpkmsClient(cmd, 0)
	if err != nil {
		return err
	}
	if err := client.DeleteCollection(cmd.Context(), args[0]); err != nil {
		return fmt.Errorf("delete collection %s: %w", args[0], err)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Collection %s deleted\n", args[0])
	return nil
}
