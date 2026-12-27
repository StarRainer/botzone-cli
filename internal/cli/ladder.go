package cli

import (
	"github.com/spf13/cobra"

	"github.com/StarRainer/botzone-cli/internal/ladder"
)

// ladder registers public rankings, opponent queries and ranked play commands.
func (a *app) ladder() {
	ranks := group(a.root, "ladder", "Read rankings and manage ranked matches")
	ranks.Long = `Read the public board without signing in. To play, find your BOT_ID with
"botzone bot list", then check status, eligible opponents and quota.
Challenge, join and leave preview changes until you use --apply.
Use "botzone bot pending" to check interrupted ladder changes.`
	ranks.Example = `  botzone ladder board Amazons 1 10
  botzone ladder status BOT_ID
  botzone ladder opponents BOT_ID
  botzone ladder challenge BOT_ID highest`

	board := a.command(ranks, "board GAME [START END]", "Show a rank range (default top 10)", 1, 3, a.board)
	board.Long = `Choose a game from "botzone game list". Give both ranks to view an
inclusive range starting at 1, or omit both for the top 10.`
	board.Example = `  botzone ladder board Amazons
  botzone ladder board Amazons 26 40`

	history := a.command(ranks, "history BOT_ID", "Show your Bot's recent ranked matches", 1, 1, a.rankedBot)
	history.Example = "  botzone ladder history BOT_ID"
	status := a.command(ranks, "status BOT_ID", "Show rank, score and ranked version", 1, 1, a.rankedBot)
	status.Example = "  botzone ladder status BOT_ID"

	join := a.command(ranks, "join BOT_ID", "Preview joining the ladder", 1, 1, a.rankedBot)
	leave := a.command(ranks, "leave BOT_ID", "Preview leaving the ladder", 1, 1, a.rankedBot)
	for _, cmd := range []*cobra.Command{join, leave} {
		cmd.Long = cmd.Short + `. Check your Bot with "botzone ladder status BOT_ID".
Changing membership may reset your score. Obtain separate approval before
using --accept-score-reset with --apply.`
		cmd.Example = "  " + cmd.CommandPath() + " BOT_ID"
		cmd.Flags().Bool("accept-score-reset", false, "Accept a possible score reset with --apply")
		writeFlags(cmd, true)
	}
	a.challenge(ranks)
}

// board defaults to the top ten and otherwise requires both ends of a rank range.
func (a *app) board(_ *cobra.Command, args []string) (any, error) {
	start, end := 1, 10
	switch len(args) {
	case 2:
		return nil, Usage("Specify both ranks.")
	case 3:
		var err error
		start, err = positive(args[1])
		if err != nil {
			return nil, err
		}
		end, err = positive(args[2])
		if err != nil || end < start {
			return nil, Usage("The last rank must be at least the first.")
		}
	}
	return ladder.Board(a.client, args[0], start, end)
}

// rankedBot routes status and history reads separately from membership changes.
func (a *app) rankedBot(cmd *cobra.Command, args []string) (any, error) {
	botID := args[0]
	if err := validateID(botID); err != nil {
		return nil, err
	}
	switch cmd.Name() {
	case "history":
		return ladder.History(a.client, botID)
	case "status":
		return ladder.Status(a.client, botID)
	}
	options, err := writeOptions(cmd, "")
	if err != nil {
		return nil, err
	}
	return ladder.Membership(a.client, ladder.Request{
		Action:           cmd.Name(),
		BotID:            botID,
		AcceptScoreReset: enabled(cmd, "accept-score-reset"),
		WriteOptions:     options,
	})
}
