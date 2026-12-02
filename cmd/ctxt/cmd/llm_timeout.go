package cmd

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// llmTimeoutFlag is the flag that bounds each model call of one run.
const llmTimeoutFlag = "llm-timeout"

// llmTimeoutUsage is the --llm-timeout help text.
var llmTimeoutUsage = fmt.Sprintf(
	"bound each llm, vision and summarization call of this run (e.g. 45m, %s to %s); wins over providers.<role>.timeout (default %s)",
	config.MinLLMCallTimeout, config.MaxLLMCallTimeout, config.DefaultLLMCallTimeout)

// addLLMTimeoutFlag registers --llm-timeout on c.
func addLLMTimeoutFlag(c *cobra.Command) {
	c.Flags().Duration(llmTimeoutFlag, 0, llmTimeoutUsage)
}

// llmTimeoutRawMsg is the usage error of --llm-timeout with --raw.
const llmTimeoutRawMsg = "--llm-timeout does not apply with --raw: a raw capture runs no model"

// addEnqueueLLMTimeoutFlag registers --llm-timeout on a command that
// enqueues a job (analyze, capture), whose help says --raw refuses it.
func addEnqueueLLMTimeoutFlag(c *cobra.Command) {
	addLLMTimeoutFlag(c)
	c.Flags().Lookup(llmTimeoutFlag).Usage += "; refused with --raw (no model runs)"
}

// llmTimeout is the --llm-timeout value of cmd: 0 when not passed, a
// usage error when out of range. cobra already refuses a value that is
// not a duration.
func llmTimeout(cmd *cobra.Command) (time.Duration, error) {
	f := cmd.Flags().Lookup(llmTimeoutFlag)
	if f == nil || !f.Changed {
		return 0, nil
	}
	d, err := cmd.Flags().GetDuration(llmTimeoutFlag)
	if err != nil {
		return 0, output.UsageError(fmt.Sprintf("--%s: %v", llmTimeoutFlag, err))
	}
	if err := config.ValidateLLMCallTimeout(d); err != nil {
		return 0, output.UsageError(fmt.Sprintf("--%s: %v", llmTimeoutFlag, err))
	}
	return d, nil
}
