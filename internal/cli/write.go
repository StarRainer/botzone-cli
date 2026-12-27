package cli

import (
	"github.com/spf13/cobra"

	"github.com/StarRainer/botzone-cli/internal/state"
)

// writeFlags adds account approval and optional recovery instructions.
func writeFlags(cmd *cobra.Command, recoverable bool) {
	if cmd.Long == "" {
		cmd.Long = cmd.Short + "."
	}
	cmd.Long += `

Preview without --apply. Check the account with "botzone auth whoami".
After approval, add --apply ACCOUNT_ID to the same command in the same
terminal or task within 10 minutes.`
	flagOnce(cmd.Flags(), "apply", "Submit the approved preview for `ACCOUNT_ID`")
	if recoverable {
		cmd.Long += `

If the result is unclear, run "botzone bot pending" and follow next_command.
Use --reconcile without --apply to verify. Do not resubmit.`
		cmd.Flags().Bool("reconcile", false, "Verify a pending result without resubmitting")
	}
}

// writeOptions validates the account, confirmation and recovery flags together.
func writeOptions(cmd *cobra.Command, confirmation string) (state.WriteOptions, error) {
	options := state.WriteOptions{
		ApplyAccountID: value(cmd, "apply"),
		Reconcile:      enabled(cmd, "reconcile"),
		Confirmation:   confirmation,
	}
	if cmd.Flags().Changed("apply") {
		if err := validateID(options.ApplyAccountID); err != nil {
			return options, err
		}
	}
	if options.ApplyAccountID != "" && options.Reconcile {
		return options, Usage("Do not combine --reconcile and --apply.")
	}
	if confirmation != "" && options.ApplyAccountID == "" {
		return options, Usage("Use a confirmation code only with --apply ACCOUNT_ID.")
	}
	return options, nil
}
