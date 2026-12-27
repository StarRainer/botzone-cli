package cli

import (
	"github.com/spf13/cobra"

	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

func writeFlags(cmd *cobra.Command, recoverable bool) {
	flagOnce(cmd.Flags(), "apply", "Preview first, then submit once with the verified ACCOUNT_ID")
	if recoverable {
		cmd.Flags().Bool("reconcile", false, "Check the pending result without resubmitting")
	}
}
func writeOptions(cmd *cobra.Command, confirmation string) (opstate.WriteOptions, error) {
	w := opstate.WriteOptions{Apply: value(cmd, "apply"), Reconcile: enabled(cmd, "reconcile"), Confirmation: confirmation}
	if cmd.Flags().Changed("apply") {
		if e := id(w.Apply); e != nil {
			return w, e
		}
	}
	if w.Apply != "" && w.Reconcile {
		return w, Usage("Do not combine --reconcile and --apply.")
	}
	if confirmation != "" && w.Apply == "" {
		return w, Usage("Use a confirmation code only with --apply ACCOUNT_ID.")
	}
	return w, nil
}
