// Package cmd wires the tfwhy CLI.
package cmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

// Set by GoReleaser at build time.
var (
	Version = "dev"
	Commit  = "none"
)

var (
	flagProvider    string
	flagModel       string
	flagBinary      string
	flagChdir       string
	flagNoColor     bool
	flagOffline     bool
	flagJSON        bool
	flagLockTimeout string
)

var rootCmd = &cobra.Command{
	Use:   "tfwhy",
	Short: "Explains Terraform/OpenTofu plans, drift, and errors in plain English",
	Long: `tfwhy reads your Terraform/OpenTofu plan, drift, or error output and
explains what will actually happen and why — locally, with your own
LLM key (Anthropic / OpenAI / Ollama) or fully offline.

Nothing is sent anywhere unless you configure a cloud provider key.

Examples:
  tfwhy explain                      # plan the current directory and explain it
  tfwhy explain tfplan               # explain a saved binary plan file
  terraform show -json tfplan | tfwhy explain -
  tfwhy drift                        # narrate what changed outside terraform
  terraform apply 2>&1 | tfwhy error -`,
	SilenceUsage:  true,
	SilenceErrors: true,
}

// Execute runs the CLI.
func Execute() error {
	err := rootCmd.Execute()
	if err != nil {
		fmt.Fprintln(os.Stderr, "tfwhy:", err)
	}
	return err
}

func init() {
	pf := rootCmd.PersistentFlags()
	pf.StringVar(&flagProvider, "provider", "", "LLM provider: anthropic|openai|ollama|none (default: auto-detect from env)")
	pf.StringVar(&flagModel, "model", "", "model name override (or TFWHY_MODEL)")
	pf.StringVar(&flagBinary, "binary", "", "terraform/tofu binary to use (default: auto-detect)")
	pf.StringVarP(&flagChdir, "chdir", "C", ".", "terraform project directory")
	pf.BoolVar(&flagNoColor, "no-color", false, "disable colored output")
	pf.BoolVar(&flagOffline, "offline", false, "no LLM, and refuse to run `terraform plan` (which would contact your backend/providers); tfwhy itself makes zero network calls")
	pf.BoolVar(&flagJSON, "json", false, "emit machine-readable JSON instead of styled text")
	pf.StringVar(&flagLockTimeout, "lock-timeout", "", "passed to terraform as -lock-timeout when tfwhy runs plan (e.g. 30s)")

	rootCmd.AddCommand(explainCmd, driftCmd, errorCmd, mcpCmd, versionCmd)
}

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print tfwhy version",
	Run: func(cmd *cobra.Command, args []string) {
		fmt.Printf("tfwhy %s (%s)\n", Version, Commit)
	},
}
