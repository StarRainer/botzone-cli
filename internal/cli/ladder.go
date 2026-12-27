package cli

import (
	"github.com/spf13/cobra"

	"github.com/StarRainer/botzone-cli/internal/ladder"
)

func (a *app) ladder() {
	g := group(a.root, "ladder", "Read rankings and manage ladder participation")
	a.challenge(g)
	a.command(g, "board GAME [START END]", "Show a rank range (default top 10)", 1, 3, func(_ *cobra.Command, args []string) (any, error) {
		start, end := 1, 10
		if len(args) == 2 {
			return nil, Usage("Specify both ranks.")
		}
		if len(args) == 3 {
			var e error
			start, e = positive(args[1])
			if e != nil {
				return nil, e
			}
			end, e = positive(args[2])
			if e != nil || end < start {
				return nil, Usage("The last rank must be at least the first.")
			}
		}
		return ladder.Board(a.client, args[0], start, end)
	})
	for _, s := range []struct{ name, help string }{
		{"history", "Show your Bot's recent ranked matches"}, {"status", "Show rank, score and ranked version"},
		{"join", "Preview joining the ladder. Score may reset."}, {"leave", "Preview leaving the ladder. Score may reset."},
	} {
		cmd := a.command(g, s.name+" BOT_ID", s.help, 1, 1, func(cmd *cobra.Command, args []string) (any, error) {
			if e := id(args[0]); e != nil {
				return nil, e
			}
			switch s.name {
			case "history":
				return ladder.History(a.client, args[0])
			case "status":
				return ladder.Status(a.client, args[0])
			}
			w, e := writeOptions(cmd, "")
			if e != nil {
				return nil, e
			}
			return ladder.Membership(a.client, ladder.Request{Action: s.name, BotID: args[0], AcceptScoreReset: enabled(cmd, "accept-score-reset"), WriteOptions: w})
		})
		if s.name == "join" || s.name == "leave" {
			writeFlags(cmd, true)
			cmd.Flags().Bool("accept-score-reset", false, "Acknowledge the possible score reset with --apply")
		}
	}
}
