package cmd

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/schemaevolution"
	"github.com/spf13/cobra"
)

var profileSchemaCmd = &cobra.Command{
	Use:   "schema",
	Short: "Read a profile's schema vocabulary",
	Long: `Read the entity types, topic vocabulary, and classification rules
of a focus profile's metadata extraction schema, as the instance
defines it, and suggest additions from recent ingestions. The operator
edits the schema on the instance with dpkms profile schema.

Examples:
  ctxt profile schema show founder
  ctxt profile schema evolve founder
  dpkms profile schema add-type founder decision`,
}

var schemaShowCmd = &cobra.Command{
	Use:   "show <profile>",
	Short: "Display current schema for a profile",
	Long: `Print the entity types, topic vocabulary, classification rules,
and version stamp of the named profile's metadata extraction schema, as
the instance defines it. Exit 3 when the instance defines no such
profile; exit 5 for a principal other than the owner. Read-only.`,
	Args: cobra.ExactArgs(1),
	RunE: runSchemaShow,
}

// schemaMovedCmd is a ctxt schema verb that used to edit the definition:
// it writes nothing and points at its dpkms counterpart.
func schemaMovedCmd(verb string, args int) *cobra.Command {
	use := map[string]string{
		"add-type":     "add-type <profile> <type>",
		"add-topic":    "add-topic <profile> <topic>",
		"add-rule":     "add-rule <profile> <pattern> <type>",
		"remove-type":  "remove-type <profile> <type>",
		"remove-topic": "remove-topic <profile> <topic>",
	}[verb]
	return &cobra.Command{
		Use:   use,
		Short: "Moved: dpkms profile schema " + verb,
		Long: `Profile definitions live on the instance. This command writes
nothing and exits 2, naming the dpkms command to run there.`,
		Args: cobra.ExactArgs(args),
		RunE: func(_ *cobra.Command, a []string) error {
			return movedToInstance("schema " + verb + " " + strings.Join(a, " "))
		},
	}
}

var (
	schemaAddTypeCmd     = schemaMovedCmd("add-type", 2)
	schemaAddTopicCmd    = schemaMovedCmd("add-topic", 2)
	schemaAddRuleCmd     = schemaMovedCmd("add-rule", 3)
	schemaRemoveTypeCmd  = schemaMovedCmd("remove-type", 2)
	schemaRemoveTopicCmd = schemaMovedCmd("remove-topic", 2)
)

var schemaEvolveCmd = &cobra.Command{
	Use:   "evolve <profile>",
	Short: "Suggest schema improvements from recent ingestions",
	Long: `Analyse the 100 most recently created objects of the dpkms
instance ctxt resolves and suggest new entity types or topics worth
adding to the profile's schema, as the instance defines it. The
analysis runs locally and changes nothing; suggestions are printed
alongside the exact 'dpkms profile schema add-*' invocations that would
apply them on the instance.`,
	Args: cobra.ExactArgs(1),
	RunE: runSchemaEvolve,
}

func init() {
	profileCmd.AddCommand(profileSchemaCmd)
	profileSchemaCmd.AddCommand(schemaShowCmd)
	profileSchemaCmd.AddCommand(schemaAddTypeCmd)
	profileSchemaCmd.AddCommand(schemaAddTopicCmd)
	profileSchemaCmd.AddCommand(schemaAddRuleCmd)
	profileSchemaCmd.AddCommand(schemaRemoveTypeCmd)
	profileSchemaCmd.AddCommand(schemaRemoveTopicCmd)
	profileSchemaCmd.AddCommand(schemaEvolveCmd)

	cliconv.WithSideEffect(schemaShowCmd, cliconv.SideEffectRead)
	cliconv.WithExamples(schemaShowCmd, []cliconv.Example{
		{Title: "Show schema for a profile", Command: "ctxt profile schema show founder"},
		{Title: "Show schema as JSON", Command: "ctxt profile schema show founder --format json"},
	})

	// The moved verbs write nothing.
	for _, c := range []*cobra.Command{schemaAddTypeCmd, schemaAddTopicCmd, schemaAddRuleCmd, schemaRemoveTypeCmd, schemaRemoveTopicCmd} {
		cliconv.WithSideEffect(c, cliconv.SideEffectRead)
		cliconv.WithIdempotency(c, cliconv.IdempotencyYes)
		verb := strings.Fields(c.Use)[0]
		args := strings.TrimPrefix(c.Use, verb)
		cliconv.WithExamples(c, []cliconv.Example{
			{Title: "Run it on the instance instead", Command: "dpkms profile schema " + verb + args},
		})
	}

	cliconv.WithSideEffect(schemaEvolveCmd, cliconv.SideEffectRead)
	cliconv.WithIdempotency(schemaEvolveCmd, cliconv.IdempotencyYes)
	cliconv.WithExamples(schemaEvolveCmd, []cliconv.Example{
		{Title: "Suggest schema improvements", Command: "ctxt profile schema evolve founder"},
		{Title: "Emit suggestions as JSON", Command: "ctxt profile schema evolve founder --format json"},
	})
	cliconv.WithNextSteps(schemaEvolveCmd, []cliconv.NextStep{
		{When: "for each suggested type", Suggest: "dpkms profile schema add-type <profile> <type>", Reason: "apply a recommended entity type on the instance"},
		{When: "for each suggested topic", Suggest: "dpkms profile schema add-topic <profile> <topic>", Reason: "apply a recommended topic on the instance"},
	})
}

// instanceSchema is the schema of the instance's profile name: exit 3
// when the instance defines no such profile.
func instanceSchema(cmd *cobra.Command, name string) (config.ProfileSchema, error) {
	p, ok, err := instanceProfile(cmd, name)
	if err != nil {
		return config.ProfileSchema{}, err
	}
	if !ok {
		return config.ProfileSchema{}, profileNotFound(name)
	}
	return p.Schema, nil
}

func runSchemaShow(cmd *cobra.Command, args []string) error {
	name := args[0]
	s, err := instanceSchema(cmd, name)
	if err != nil {
		return err
	}
	if isJSONOutput() {
		return outputJSON(os.Stdout, map[string]any{
			"profile": name,
			"schema":  s,
		})
	}

	fmt.Printf("Schema for profile %q (version %d):\n\n", name, s.Version)

	fmt.Println("  Entity Types:")
	if len(s.EntityTypes) == 0 {
		fmt.Println("    (none — uses global defaults)")
	} else {
		sorted := make([]string, len(s.EntityTypes))
		copy(sorted, s.EntityTypes)
		sort.Strings(sorted)
		for _, t := range sorted {
			fmt.Printf("    - %s\n", t)
		}
	}

	fmt.Println()
	fmt.Println("  Topic Vocabulary:")
	if len(s.TopicVocabulary) == 0 {
		fmt.Println("    (none — unconstrained)")
	} else {
		sorted := make([]string, len(s.TopicVocabulary))
		copy(sorted, s.TopicVocabulary)
		sort.Strings(sorted)
		for _, t := range sorted {
			fmt.Printf("    - %s\n", t)
		}
	}

	fmt.Println()
	fmt.Println("  Classification Rules:")
	if len(s.ClassificationRules) == 0 {
		fmt.Println("    (none)")
	} else {
		for _, r := range s.ClassificationRules {
			fmt.Printf("    - %s -> %s\n", r.Pattern, r.Type)
		}
	}

	return nil
}

func runSchemaEvolve(cmd *cobra.Command, args []string) error {
	name := args[0]
	schema, err := instanceSchema(cmd, name)
	if err != nil {
		return err
	}

	// The most recently created objects come from the instance; the
	// frequency analysis runs here.
	client, err := newDpkmsClient(cmd, dpkmsclient.DefaultTimeout)
	if err != nil {
		return err
	}
	objects, _, err := client.ListObjects(cmdContext(cmd), dpkmsclient.ObjectFilter{
		Limit: schemaevolution.ScanLimit,
		Sort:  "created_at",
		Dir:   "desc",
	})
	if err != nil {
		return err
	}
	suggestions := schemaevolution.Suggest(name, schema, objects)

	if isJSONOutput() {
		return outputJSON(os.Stdout, suggestions)
	}

	if len(suggestions.NewTypes) == 0 &&
		len(suggestions.NewTopics) == 0 {
		fmt.Printf("No schema suggestions for profile %q.\n", name)
		return nil
	}

	fmt.Printf("Schema evolution suggestions for profile %q:\n\n", name)

	if len(suggestions.NewTypes) > 0 {
		fmt.Println("  Suggested entity types:")
		for _, s := range suggestions.NewTypes {
			fmt.Printf("    - %s (seen %d times)\n", s.Value, s.Count)
		}
	}

	if len(suggestions.NewTopics) > 0 {
		fmt.Println("  Suggested topics:")
		for _, s := range suggestions.NewTopics {
			fmt.Printf("    - %s (seen %d times)\n", s.Value, s.Count)
		}
	}

	fmt.Println()
	fmt.Println("  Apply on the instance with:")
	for _, s := range suggestions.NewTypes {
		fmt.Printf("    dpkms profile schema add-type %s %s\n", name, s.Value)
	}
	for _, s := range suggestions.NewTopics {
		fmt.Printf("    dpkms profile schema add-topic %s %s\n", name, s.Value)
	}

	return nil
}
