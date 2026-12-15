package cmd

import (
	"fmt"
	"os"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/cli/cliformat"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"hop.top/kit/go/console/output"
)

var entitiesCmd = &cobra.Command{
	Use:   "entity",
	Short: "Query and inspect entities",
	Long: `Query and inspect canonical entities (concepts).

Entities represent canonical concepts that can be referenced across
knowledge objects using the @entity.slug notation.

Examples:
  # List all entities
  ctxt entity list

  # Show entity details
  ctxt entity show ui.best-practice

  # Search for entities
  ctxt entity search "checkout"

  # Show entity backlinks
  ctxt entity backlinks ui.best-practice

  # How your objects on an entity divide by stance
  ctxt entity stance ui.best-practice`,
}

var entitiesListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all entities",
	Long: `Print the canonical entities of the dpkms instance, by slug.

The table reports slug, title, and namespace. Use --namespace to filter and
--limit to bound the result set. JSON output (--format json) emits the
full entity record for each row.`,
	RunE: runEntitiesList,
}

var entitiesShowCmd = &cobra.Command{
	Use:   "show <slug>",
	Short: "Show entity details",
	Long: `Print the full record for a single canonical entity.

Looks up <slug> exactly on the dpkms instance and prints title, namespace,
description, creation time, and the list of aliases. JSON output emits
the raw entity object. An unknown slug exits 3.`,
	Args: cobra.ExactArgs(1),
	RunE: runEntitiesShow,
}

var entitiesSearchCmd = &cobra.Command{
	Use:   "search <query>",
	Short: "Search for entities",
	Long: `Search entities by free-text query.

Returns up to 50 entities whose slug, title, or an alias contains <query>,
ignoring ASCII case.
The result table reports slug, title, and namespace; JSON output emits
each hit as a full entity record.`,
	Args: cobra.ExactArgs(1),
	RunE: runEntitiesSearch,
}

var entitiesBacklinksCmd = &cobra.Command{
	Use:   "backlinks <slug>",
	Short: "Show entity backlinks",
	Long: `List every knowledge object that references the named entity.

Returns the set of objects with a mention edge to the entity. The table reports object ID, type, and creation time; JSON
output emits the full object records.`,
	Args: cobra.ExactArgs(1),
	RunE: runEntitiesBacklinks,
}

var entitiesStanceCmd = &cobra.Command{
	Use:   "stance <slug>",
	Short: "Show how your objects on an entity divide by stance",
	Long: `Count the active objects that mention the entity by your stance on
them: agree, lean-agree, neutral, lean-disagree, disagree, and none for
the objects without a stance, with their total. --profile narrows the
count to one focus profile's objects.

The stance is the instance owner's alone: any other principal is refused
(exit 5) and no count is printed. An unknown entity exits 3. The read is
never kept in your search history. JSON output (--format json) is the
spread as the instance answers it: total and by_stance.`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 1 {
			return output.UsageError("give one entity: ctxt entity stance <slug>")
		}
		return nil
	},
	RunE: runEntitiesStance,
}

func init() {
	rootCmd.AddCommand(entitiesCmd)

	// Add subcommands
	entitiesCmd.AddCommand(entitiesListCmd)
	entitiesCmd.AddCommand(entitiesShowCmd)
	entitiesCmd.AddCommand(entitiesSearchCmd)
	entitiesCmd.AddCommand(entitiesBacklinksCmd)
	entitiesCmd.AddCommand(entitiesStanceCmd)

	// 12fcc conformance: side-effect annotations. All four entity
	// leaves are pure read operations (list, show, search, backlinks:
	// the latter is an inbound-edge query, not a write).
	cliconv.WithSideEffect(entitiesListCmd, cliconv.SideEffectRead)
	cliconv.WithSideEffect(entitiesShowCmd, cliconv.SideEffectRead)
	cliconv.WithSideEffect(entitiesSearchCmd, cliconv.SideEffectRead)
	cliconv.WithSideEffect(entitiesBacklinksCmd, cliconv.SideEffectRead)
	cliconv.WithSideEffect(entitiesStanceCmd, cliconv.SideEffectRead)

	// Kit verb defaults cover list/show/search (Yes). "backlinks" is
	// not in the default table; tag explicitly.
	cliconv.WithIdempotency(entitiesBacklinksCmd, cliconv.IdempotencyYes)
	cliconv.WithIdempotency(entitiesStanceCmd, cliconv.IdempotencyYes)

	// 12fcc strict-gate: examples on every leaf (all four are reads,
	// so no next-steps required).
	cliconv.WithExamples(entitiesListCmd, []cliconv.Example{
		{Title: "List all entities", Command: "ctxt entity list"},
		{Title: "Filter by namespace", Command: "ctxt entity list --namespace ui --limit 100"},
	})
	cliconv.WithExamples(entitiesShowCmd, []cliconv.Example{
		{Title: "Show entity details", Command: "ctxt entity show ui.best-practice"},
		{Title: "JSON dump", Command: "ctxt entity show ui.best-practice --format json"},
	})
	cliconv.WithExamples(entitiesSearchCmd, []cliconv.Example{
		{Title: "Search by free-text", Command: "ctxt entity search \"checkout\""},
		{Title: "JSON for scripting", Command: "ctxt entity search \"checkout\" --format json"},
	})
	cliconv.WithExamples(entitiesBacklinksCmd, []cliconv.Example{
		{Title: "List objects referencing the entity", Command: "ctxt entity backlinks ui.best-practice"},
		{Title: "JSON for scripting", Command: "ctxt entity backlinks ui.best-practice --format json"},
	})
	cliconv.WithExamples(entitiesStanceCmd, []cliconv.Example{
		{Title: "Stance spread of an entity", Command: "ctxt entity stance ui.best-practice"},
		{Title: "Narrowed to one focus profile", Command: "ctxt entity stance ui.best-practice --profile work --format json"},
	})

	// List flags
	entitiesListCmd.Flags().Int("limit", 50, "maximum results")
	entitiesListCmd.Flags().String("namespace", "", "filter by namespace")
	entitiesListCmd.Flags().String("identity-key", "", "only the entity promoted from a lateral candidate with this identity key (e.g. x/profile/jack)")

	// Bind flags to viper
	viper.BindPFlag("entities.limit", entitiesListCmd.Flags().Lookup("limit"))
	viper.BindPFlag("entities.namespace", entitiesListCmd.Flags().Lookup("namespace"))
	viper.BindPFlag("entities.identity_key", entitiesListCmd.Flags().Lookup("identity-key"))
}

// newEntityClient returns the dpkms client the entity leaves use.
func newEntityClient(cmd *cobra.Command) (*dpkmsclient.Client, error) {
	return newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
}

func runEntitiesList(cmd *cobra.Command, args []string) error {
	client, err := newEntityClient(cmd)
	if err != nil {
		return err
	}
	entities, err := client.ListEntities(cmd.Context(), dpkmsclient.EntityQuery{
		Namespace:   viper.GetString("entities.namespace"),
		IdentityKey: viper.GetString("entities.identity_key"),
		Limit:       viper.GetInt("entities.limit"),
	})
	if err != nil {
		return fmt.Errorf("list entities: %w", err)
	}

	if isJSONOutput() {
		return outputJSON(os.Stdout, entities)
	}

	er := make([]entityRow, 0, len(entities))
	for _, e := range entities {
		er = append(er, entityRow{Slug: e.Slug, Title: e.Title, Namespace: e.Namespace})
	}
	if cliformat.Rows() {
		return cliformat.DispatchRows(cmd, cmd.OutOrStdout(), er)
	}

	fmt.Printf("Entities (%d)\n\n", len(entities))
	headers := []string{"Slug", "Title", "Namespace"}
	rows := make([][]string, 0, len(er))
	for _, e := range er {
		rows = append(rows, []string{e.Slug, e.Title, e.Namespace})
	}
	printTable(os.Stdout, headers, rows)
	return nil
}

// entityRow is the row shape `entity list` projects for table, csv and
// text.
type entityRow struct {
	Slug      string `table:"Slug"`
	Title     string `table:"Title"`
	Namespace string `table:"Namespace"`
}

func runEntitiesShow(cmd *cobra.Command, args []string) error {
	slug := args[0]

	client, err := newEntityClient(cmd)
	if err != nil {
		return err
	}
	entity, err := client.GetEntity(cmd.Context(), slug)
	if err != nil {
		return fmt.Errorf("get entity: %w", err)
	}

	if isJSONOutput() {
		return outputJSON(os.Stdout, entity)
	}

	fmt.Printf("Entity: %s\n\n", entity.Slug)
	fmt.Printf("Title:       %s\n", entity.Title)
	fmt.Printf("Namespace:   %s\n", entity.Namespace)
	if entity.Description != "" {
		fmt.Printf("Description: %s\n", entity.Description)
	}
	fmt.Printf("Created:     %s\n", entity.CreatedAt.Format("2006-01-02 15:04:05"))
	if len(entity.Aliases) > 0 {
		fmt.Println("\nAliases:")
		for _, a := range entity.Aliases {
			fmt.Printf("  - %s\n", a)
		}
	}
	return nil
}

// entitySearchLimit caps entity search results.
const entitySearchLimit = 50

func runEntitiesSearch(cmd *cobra.Command, args []string) error {
	query := args[0]

	client, err := newEntityClient(cmd)
	if err != nil {
		return err
	}
	results, err := client.ListEntities(cmd.Context(), dpkmsclient.EntityQuery{Query: query, Limit: entitySearchLimit})
	if err != nil {
		return fmt.Errorf("search entities: %w", err)
	}

	if isJSONOutput() {
		return outputJSON(os.Stdout, results)
	}

	fmt.Printf("Entity search: %q (%d results)\n\n", query, len(results))
	headers := []string{"Slug", "Title", "Namespace"}
	rows := make([][]string, 0, len(results))
	for _, e := range results {
		rows = append(rows, []string{e.Slug, e.Title, e.Namespace})
	}
	printTable(os.Stdout, headers, rows)
	return nil
}

func runEntitiesBacklinks(cmd *cobra.Command, args []string) error {
	slug := args[0]

	client, err := newEntityClient(cmd)
	if err != nil {
		return err
	}
	objects, err := client.EntityBacklinks(cmd.Context(), slug)
	if err != nil {
		return fmt.Errorf("backlinks: %w", err)
	}

	if isJSONOutput() {
		return outputJSON(os.Stdout, objects)
	}

	fmt.Printf("Backlinks for %s (%d objects)\n\n", slug, len(objects))
	headers := []string{"ID", "Type", "Created"}
	rows := make([][]string, 0, len(objects))
	for _, obj := range objects {
		rows = append(rows, []string{
			obj.ID,
			obj.Type,
			obj.CreatedAt.Format("2006-01-02 15:04"),
		})
	}
	printTable(os.Stdout, headers, rows)
	return nil
}

// stanceSpreadNone is the by_stance key of the objects without a stance.
const stanceSpreadNone = "none"

func runEntitiesStance(cmd *cobra.Command, args []string) error {
	client, err := newEntityClient(cmd)
	if err != nil {
		return err
	}
	spread, err := client.EntityStanceSpread(cmd.Context(), args[0], explicitProfileName(cmd))
	if err != nil {
		return err
	}
	w := cmd.OutOrStdout()
	if isJSONOutput() {
		return outputJSON(w, spread)
	}
	fmt.Fprintf(w, "Stance spread: %s\n\n", args[0])
	for _, st := range storage.Stances {
		fmt.Fprintf(w, "  %-15s %d\n", st, spread.ByStance[string(st)])
	}
	fmt.Fprintf(w, "  %-15s %d\n", stanceSpreadNone, spread.ByStance[stanceSpreadNone])
	fmt.Fprintf(w, "  %-15s %d\n", "Total", spread.Total)
	return nil
}
