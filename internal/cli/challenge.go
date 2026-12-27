package cli

import (
	"slices"

	"github.com/spf13/cobra"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/ladder"
)

func (a *app) challenge(g *cobra.Command) {
	selectTarget := func(cmd *cobra.Command, args []string) (any, error) {
		q := ladder.Request{Action: cmd.Name(), BotID: arg(args, 0), Choice: arg(args, 1), Game: value(cmd, "game")}
		if len(args) > 0 {
			if e := id(q.BotID); e != nil {
				return nil, e
			}
		}
		if len(args) > 1 && (q.Choice == q.BotID || !bz.ValidID(q.Choice) && !slices.Contains([]string{"highest", "lowest", "above", "below"}, q.Choice)) {
			return nil, Usage("Choose another Bot ID or highest, lowest, above or below.")
		}
		if q.Action == "opponents" {
			if cmd.Flags().Changed("game") && (q.BotID != "" || q.Game == "") {
				return nil, Usage("Specify your Bot ID or --game GAME.")
			}
			return ladder.Opponents(a.client, q)
		}
		w, e := writeOptions(cmd, "")
		if e != nil {
			return nil, e
		}
		q.WriteOptions = w
		if q.Reconcile != (len(args) == 1) {
			return nil, Usage("Specify an opponent or strategy for a challenge. Omit the target for --reconcile.")
		}
		if cmd.Flags().Changed("wait") {
			q.Wait, e = positive(value(cmd, "wait"))
			if e != nil {
				return nil, e
			}
		}
		return ladder.Challenge(a.client, q)
	}
	cmd := a.command(g, "opponents [BOT_ID] [TARGET]", "List eligible opponents and quota without starting a match", 0, 2, selectTarget)
	flagOnce(cmd.Flags(), "game", "Choose a game with exactly one owned Bot")
	cmd = a.command(g, "challenge BOT_ID TARGET [--apply ACCOUNT_ID [--wait SECONDS]]\n  botzone ladder challenge BOT_ID --reconcile [--wait SECONDS]", "Preview a challenge by opponent ID or highest, lowest, above, below. Strategies reselect at submission.", 1, 2, selectTarget)
	cmd.DisableFlagsInUseLine = true
	writeFlags(cmd, true)
	flagOnce(cmd.Flags(), "wait", "Verification time limit in seconds with --apply or --reconcile (default 60, maximum 300)")
}
