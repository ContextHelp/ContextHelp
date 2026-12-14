package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/contentenc"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/steps"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"hop.top/kit/go/console/output"
)

var apiClient *APIClient

var pipelineCmd = &cobra.Command{
	Use:   "pipeline",
	Short: "Manage ingestion pipelines",
}

var pipelineCreateCmd = &cobra.Command{
	Use:     "create [flags] <file>",
	Aliases: []string{"add"},
	Short:   "Create a custom pipeline from config file",
	Args:    cobra.ExactArgs(1),
	RunE:    runPipelineCreate,
}

var pipelineRemoveCmd = &cobra.Command{
	Use:     "remove <name>",
	Aliases: []string{"del"},
	Short:   "Delete a custom pipeline",
	Args:    cobra.ExactArgs(1),
	RunE:    runPipelineRemove,
}

var pipelineListCmd = &cobra.Command{
	Use:     "list [flags]",
	Aliases: []string{"ls", "all"},
	Short:   "List pipelines with optional filters",
	Args:    cobra.NoArgs,
	RunE:    runPipelineList,
}

var pipelineShowCmd = &cobra.Command{
	Use:     "show <name>",
	Aliases: []string{"view"},
	Short:   "Show pipeline details",
	Args:    cobra.ExactArgs(1),
	RunE:    runPipelineShow,
}

var pipelineArchiveCmd = &cobra.Command{
	Use:     "archive <name>",
	Aliases: []string{"disable"},
	Short:   "Archive a pipeline",
	Args:    cobra.ExactArgs(1),
	RunE:    runPipelineArchive,
}

var pipelineUnarchiveCmd = &cobra.Command{
	Use:     "unarchive <name>",
	Aliases: []string{"enable"},
	Short:   "Unarchive a pipeline",
	Args:    cobra.ExactArgs(1),
	RunE:    runPipelineUnarchive,
}

var pipelineEnqueueCmd = &cobra.Command{
	Use:     "enqueue [flags] [content|file|-]",
	Aliases: []string{"push"},
	Short:   "Enqueue content for processing",
	Args:    cobra.MaximumNArgs(1),
	RunE:    runPipelineEnqueue,
}

var stepCmd = &cobra.Command{
	Use:   "step",
	Short: "Manage pipeline steps",
}

var stepListCmd = &cobra.Command{
	Use:   "list [flags]",
	Short: "List available steps",
	Args:  cobra.NoArgs,
	RunE:  runStepList,
}

var stepShowCmd = &cobra.Command{
	Use:   "show <name>",
	Short: "Show one installed step",
	Args:  cobra.ExactArgs(1),
	RunE:  runStepShow,
}

var stepInstallCmd = &cobra.Command{
	Use:   "install <name> (--path <dir> | --registry <url>)",
	Short: "Install a step from a local directory or a registry",
	Long: `Install a step the pipelines can insert (pipelines.overrides.<pipeline>.insert_steps).

--path packs a local step directory (SKILL.md at its root, plus the
executable it names) and sends it to the server, which copies it into
its steps directory. --registry installs from a registry listed under
registries in dpkms.yaml: an untrusted registry (the default) is
refused, a sandboxed one installs the step for container isolation only,
and the archive must match the sha256 the registry manifest declares.

Restart dpkms serve after adding the step to pipelines.overrides.`,
	Args: cobra.ExactArgs(1),
	RunE: runStepInstall,
}

var stepUninstallCmd = &cobra.Command{
	Use:   "uninstall <name>",
	Short: "Uninstall a step and delete its files",
	Long: `Uninstall a step: its directory under the server's steps directory and
its record are deleted. A step pipelines.overrides still inserts is
refused; remove it from dpkms.yaml first.`,
	Args: cobra.ExactArgs(1),
	RunE: runStepUninstall,
}

var stepRegistryCmd = &cobra.Command{
	Use:   "registry",
	Short: "Manage step registries",
}

var stepRegistryAddCmd = &cobra.Command{
	Use:   "add <name> <url>",
	Short: "Add a registry",
	Args:  cobra.ExactArgs(2),
	RunE:  runStepRegistryAdd,
}

var stepRegistryListCmd = &cobra.Command{
	Use:   "list",
	Short: "List registries",
	Args:  cobra.NoArgs,
	RunE:  runStepRegistryList,
}

var stepRegistryUpdateCmd = &cobra.Command{
	Use:   "update <url>",
	Short: "Update registry manifest",
	Args:  cobra.ExactArgs(1),
	RunE:  runStepRegistryUpdate,
}

var stepRegistryAutoUpdateCmd = &cobra.Command{
	Use:   "autoupdate <url> [--enable|--disable]",
	Short: "Configure registry auto-update",
	Args:  cobra.ExactArgs(1),
	RunE:  runStepRegistryAutoUpdate,
}

var (
	pipelineNameFilter      string
	pipelineIncludeArchived bool
	pipelineOnlyArchived    bool
	pipelineShowRaw         bool

	// pipelineNote holds the --note|-n flag value for state-changing
	// pipeline subcommands (create / remove / archive / unarchive). It
	// is forwarded to the daemon via the X-Ctxt-Note header on the
	// outgoing HTTP request, where the policy engine reads it as
	// context.note. The default policy bundle requires a non-empty
	// value for archive + delete; create + unarchive accept empty.
	pipelineNote string
)

var (
	pipelineType     string
	pipelinePipeline string
	pipelineWait     bool
)

var (
	stepSource   string
	stepRegistry string
	stepPath     string
)

var (
	registryAutoUpdateEnable  bool
	registryAutoUpdateDisable bool
)

func init() {
	rootCmd.AddCommand(pipelineCmd)
	pipelineCmd.AddCommand(pipelineCreateCmd)
	pipelineCmd.AddCommand(pipelineRemoveCmd)
	pipelineCmd.AddCommand(pipelineListCmd)
	pipelineCmd.AddCommand(pipelineShowCmd)
	pipelineCmd.AddCommand(pipelineArchiveCmd)
	pipelineCmd.AddCommand(pipelineUnarchiveCmd)
	pipelineCmd.AddCommand(pipelineEnqueueCmd)

	pipelineCmd.AddCommand(stepCmd)
	stepCmd.AddCommand(stepListCmd)
	stepCmd.AddCommand(stepShowCmd)
	stepCmd.AddCommand(stepInstallCmd)
	stepCmd.AddCommand(stepUninstallCmd)
	stepCmd.AddCommand(stepRegistryCmd)
	stepRegistryCmd.AddCommand(stepRegistryAddCmd)
	stepRegistryCmd.AddCommand(stepRegistryListCmd)
	stepRegistryCmd.AddCommand(stepRegistryUpdateCmd)
	stepRegistryCmd.AddCommand(stepRegistryAutoUpdateCmd)

	pipelineListCmd.Flags().StringVar(&pipelineNameFilter, "name", "", "filter by name")
	pipelineListCmd.Flags().BoolVar(&pipelineIncludeArchived, "include-archived", false, "include archived pipelines")
	pipelineListCmd.Flags().BoolVar(&pipelineOnlyArchived, "only-archived", false, "show only archived pipelines")

	pipelineShowCmd.Flags().BoolVar(&pipelineShowRaw, "raw", false, "output raw JSON")

	pipelineEnqueueCmd.Flags().StringVar(&pipelineType, "type", "text", "content type")
	pipelineEnqueueCmd.Flags().StringVar(&pipelinePipeline, "pipeline", "", "pipeline name")
	pipelineEnqueueCmd.Flags().BoolVar(&pipelineWait, "wait", false, "wait for job completion")

	// State-changing subcommands accept --note|-n. Forwarded to the
	// daemon via X-Ctxt-Note so the policy engine can read it as
	// context.note. Required for archive + delete by the default
	// policy bundle.
	pipelineCreateCmd.Flags().StringVarP(&pipelineNote, "note", "n", "", "note explaining the change (recorded for audit + policy)")
	pipelineRemoveCmd.Flags().StringVarP(&pipelineNote, "note", "n", "", "note explaining the deletion (required by default policy)")
	pipelineArchiveCmd.Flags().StringVarP(&pipelineNote, "note", "n", "", "note explaining the archive (required by default policy)")
	pipelineUnarchiveCmd.Flags().StringVarP(&pipelineNote, "note", "n", "", "note explaining the unarchive")

	stepListCmd.Flags().StringVar(&stepSource, "source", "", "filter by source")
	stepShowCmd.Flags().BoolVar(&pipelineShowRaw, "raw", false, "output raw JSON")

	stepInstallCmd.Flags().StringVar(&stepRegistry, "registry", "", "install from this registry URL (listed under registries in dpkms.yaml)")
	stepInstallCmd.Flags().StringVar(&stepPath, "path", "", "install from this local step directory")

	stepRegistryAutoUpdateCmd.Flags().BoolVar(&registryAutoUpdateEnable, "enable", false, "enable auto-update")
	stepRegistryAutoUpdateCmd.Flags().BoolVar(&registryAutoUpdateDisable, "disable", false, "disable auto-update")

	// Read-only queries against the daemon.
	cliconv.WithSideEffect(pipelineListCmd, cliconv.SideEffectRead)
	cliconv.WithSideEffect(pipelineShowCmd, cliconv.SideEffectRead)
	cliconv.WithSideEffect(stepListCmd, cliconv.SideEffectRead)
	cliconv.WithSideEffect(stepShowCmd, cliconv.SideEffectRead)
	cliconv.WithSideEffect(stepRegistryListCmd, cliconv.SideEffectRead)

	// Reversible mutations: create is undone by remove, archive by
	// unarchive, enqueue adds a queue entry that can be canceled, and
	// the registry verbs are re-runnable. Write.
	cliconv.WithSideEffect(pipelineCreateCmd, cliconv.SideEffectWrite)
	cliconv.WithSideEffect(pipelineArchiveCmd, cliconv.SideEffectWrite)
	cliconv.WithSideEffect(pipelineUnarchiveCmd, cliconv.SideEffectWrite)
	cliconv.WithSideEffect(pipelineEnqueueCmd, cliconv.SideEffectWrite)
	cliconv.WithSideEffect(stepInstallCmd, cliconv.SideEffectWrite)
	cliconv.WithSideEffect(stepRegistryAddCmd, cliconv.SideEffectWrite)
	cliconv.WithSideEffect(stepRegistryUpdateCmd, cliconv.SideEffectWrite)
	cliconv.WithSideEffect(stepRegistryAutoUpdateCmd, cliconv.SideEffectWrite)

	// remove deletes the pipeline definition, uninstall removes the step
	// from disk. Neither has an inverse that restores the prior state.
	// Destructive.
	cliconv.WithSideEffect(pipelineRemoveCmd, cliconv.SideEffectDestructive)
	cliconv.WithSideEffect(stepUninstallCmd, cliconv.SideEffectDestructive)
}

func initPipelineClient(ep dpkmsclient.Endpoint) {
	apiClient = newEndpointClient(ep)
}

func runPipelineCreate(cmd *cobra.Command, args []string) error {
	filePath := args[0]

	var req service.CreatePipelineRequest
	ext := strings.ToLower(filepath.Ext(filePath))

	content, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}

	var config map[string]any
	switch ext {
	case ".json":
		err = json.Unmarshal(content, &config)
	case ".yaml", ".yml":
		err = yaml.Unmarshal(content, &config)
	case ".toml":
		err = toml.Unmarshal(content, &config)
	default:
		return fmt.Errorf("unsupported config format: %s", ext)
	}
	if err != nil {
		return err
	}
	name, ok := config["name"].(string)
	if !ok {
		return fmt.Errorf("pipeline config %s: name must be a string, got %T", filePath, config["name"])
	}
	req.Name = name
	req.Description, _ = config["description"].(string) // optional
	stepsJSON, _ := json.Marshal(config["steps"])
	req.Steps = string(stepsJSON)

	if pipelineShowRaw {
		return printJSON(req)
	}

	id, err := apiClient.CreatePipeline(cmd.Context(), req, pipelineNote)
	if err != nil {
		return err
	}

	return printJSON(map[string]string{"id": id})
}

func runPipelineRemove(cmd *cobra.Command, args []string) error {
	name := args[0]
	return apiClient.DeletePipeline(cmd.Context(), name, pipelineNote)
}

func runPipelineList(cmd *cobra.Command, _ []string) error {
	filter := storage.PipelineFilter{
		Name:            pipelineNameFilter,
		IncludeArchived: pipelineIncludeArchived,
		OnlyArchived:    pipelineOnlyArchived,
	}

	pipelines, _, err := apiClient.ListPipelines(cmd.Context(), filter)
	if err != nil {
		return err
	}

	if pipelineShowRaw {
		return printJSON(pipelines)
	}

	return printTable(pipelines)
}

func runPipelineShow(cmd *cobra.Command, args []string) error {
	name := args[0]
	pipeline, err := apiClient.GetPipeline(cmd.Context(), name)
	if err != nil {
		return err
	}

	if pipelineShowRaw {
		return printJSON(pipeline)
	}

	return printPipelineDetails(pipeline)
}

func runPipelineArchive(cmd *cobra.Command, args []string) error {
	name := args[0]
	return apiClient.ArchivePipeline(cmd.Context(), name, pipelineNote)
}

func runPipelineUnarchive(cmd *cobra.Command, args []string) error {
	name := args[0]
	return apiClient.UnarchivePipeline(cmd.Context(), name, pipelineNote)
}

func runPipelineEnqueue(cmd *cobra.Command, args []string) error {
	var content string
	if len(args) > 0 {
		if args[0] == "-" {
			b, err := io.ReadAll(os.Stdin)
			if err != nil {
				return err
			}
			content = string(b)
		} else {
			b, err := os.ReadFile(args[0])
			if err != nil {
				return err
			}
			content = string(b)
		}
	} else {
		b, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		content = string(b)
	}

	wire, encoding := contentenc.Encode(content)
	req := service.AnalyzeRequest{
		Content:         wire,
		ContentEncoding: encoding,
		Type:            pipelineType,
		Pipeline:        pipelinePipeline,
	}

	jobID, err := apiClient.Enqueue(cmd.Context(), req)
	if err != nil {
		return err
	}

	if pipelineWait {
		return waitForJob(cmd.Context(), jobID)
	}

	return printJSON(map[string]string{"job_id": jobID})
}

func runStepList(cmd *cobra.Command, _ []string) error {
	steps, _, err := apiClient.ListSteps(cmd.Context(), stepSource)
	if err != nil {
		return err
	}

	if pipelineShowRaw {
		return printJSON(steps)
	}

	return printStepTable(steps)
}

func runStepShow(cmd *cobra.Command, args []string) error {
	step, err := apiClient.GetStep(cmd.Context(), args[0])
	if err != nil {
		return err
	}
	if pipelineShowRaw {
		return printJSON(step)
	}
	return printStepTable([]*storage.RegisteredStep{step})
}

func runStepInstall(cmd *cobra.Command, args []string) error {
	name := args[0]
	switch {
	case stepRegistry != "" && stepPath != "":
		return fmt.Errorf("give --path or --registry, not both")
	case stepRegistry != "":
		return apiClient.InstallStep(cmd.Context(), name, stepRegistry, nil)
	case stepPath != "":
		archive, err := steps.PackDir(stepPath)
		if err != nil {
			return fmt.Errorf("pack %s: %w", stepPath, err)
		}
		return apiClient.InstallStep(cmd.Context(), name, "", archive)
	default:
		return fmt.Errorf("--path or --registry is required")
	}
}

func runStepUninstall(cmd *cobra.Command, args []string) error {
	name := args[0]
	return apiClient.UninstallStep(cmd.Context(), name)
}

func runStepRegistryAdd(cmd *cobra.Command, args []string) error {
	url := args[1]
	return apiClient.FetchRegistry(cmd.Context(), url)
}

func runStepRegistryList(cmd *cobra.Command, _ []string) error {
	registries, _, err := apiClient.ListRegistries(cmd.Context())
	if err != nil {
		return err
	}

	if pipelineShowRaw {
		return printJSON(registries)
	}

	return printRegistryTable(registries)
}

func runStepRegistryUpdate(cmd *cobra.Command, args []string) error {
	url := args[0]
	return apiClient.UpdateRegistry(cmd.Context(), url)
}

func runStepRegistryAutoUpdate(cmd *cobra.Command, args []string) error {
	url := args[0]
	if registryAutoUpdateEnable {
		return apiClient.ConfigureAutoUpdate(url, true)
	}
	if registryAutoUpdateDisable {
		return apiClient.ConfigureAutoUpdate(url, false)
	}
	return fmt.Errorf("must specify --enable or --disable")
}

func printJSON(v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}

type pipelineRow struct {
	Name        string `table:"NAME"`
	Description string `table:"DESCRIPTION"`
	Steps       int    `table:"STEPS"`
	Archived    bool   `table:"ARCHIVED"`
}

func printTable(pipelines []*storage.Pipeline) error {
	ps := make([]pipelineRow, len(pipelines))
	for i, p := range pipelines {
		ps[i] = pipelineRow{
			Name:        p.Name,
			Description: p.Description,
			Steps:       len(p.Steps),
			Archived:    p.Archived,
		}
	}
	return output.Render(os.Stdout, output.Table, ps, output.WithTableStyle(root.TableStyle()))
}

func printPipelineDetails(p *storage.Pipeline) error {
	fmt.Printf("Name: %s\n", p.Name)
	fmt.Printf("Description: %s\n", p.Description)
	fmt.Printf("Archived: %t\n", p.Archived)
	fmt.Printf("Built-in: %t\n", p.IsBuiltIn)
	fmt.Println("Steps:")
	for _, step := range p.Steps {
		fmt.Printf("  - %s\n", step.Name)
	}
	return nil
}

type stepRow struct {
	Name    string `table:"NAME"`
	Source  string `table:"SOURCE"`
	Version string `table:"VERSION"`
}

func printStepTable(steps []*storage.RegisteredStep) error {
	ss := make([]stepRow, len(steps))
	for i, s := range steps {
		version := "1.0.0"
		if s.Metadata != nil && s.Metadata.Version != "" {
			version = s.Metadata.Version
		}
		ss[i] = stepRow{
			Name:    s.Name,
			Source:  s.Source,
			Version: version,
		}
	}
	return output.Render(os.Stdout, output.Table, ss, output.WithTableStyle(root.TableStyle()))
}

type registryRow struct {
	URL         string `table:"URL"`
	Version     string `table:"VERSION"`
	AutoUpdate  bool   `table:"AUTO-UPDATE"`
	LastFetched string `table:"LAST FETCHED"`
}

func printRegistryTable(registries []*storage.RegistryCache) error {
	rs := make([]registryRow, len(registries))
	for i, r := range registries {
		version := "unknown"
		if r.Manifest != nil && r.Manifest.Version != "" {
			version = r.Manifest.Version
		}
		rs[i] = registryRow{
			URL:         r.RegistryURL,
			Version:     version,
			AutoUpdate:  r.AutoUpdate,
			LastFetched: r.LastFetched.Format("2006-01-02 15:04"),
		}
	}
	return output.Render(os.Stdout, output.Table, rs, output.WithTableStyle(root.TableStyle()))
}

// waitForJob polls jobID until it settles. Each poll runs on ctx, so a
// cancelled command (Ctrl-C) ends the wait at the next request.
func waitForJob(ctx context.Context, jobID string) error {
	for {
		job, err := apiClient.GetJob(ctx, jobID)
		if err != nil {
			return err
		}
		if job.Status == storage.JobCompleted {
			return nil
		}
		if job.Status == storage.JobFailed {
			return fmt.Errorf("job failed: %s", job.Error)
		}
		time.Sleep(1 * time.Second)
	}
}
