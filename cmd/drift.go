package cmd

import (
	"github.com/spf13/cobra"
)

var driftCmd = &cobra.Command{
	Use:   "drift [plan.json|-]",
	Short: "Narrate what changed outside of Terraform (drift)",
	Long: `Detect and narrate configuration drift.

With no argument, runs 'plan -refresh-only' in --chdir and explains the
resource_drift it finds. You can also pass a plan JSON file or '-' for
stdin (any plan JSON containing resource_drift works).`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		plan, err := acquirePlan(args, true)
		if err != nil {
			return err
		}
		return explainPlan(plan, true)
	},
}
