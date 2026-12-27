package cli

import (
	"slices"

	"github.com/spf13/cobra"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/ladder"
)

const targetHelp = `Choose a Bot ID or a rank strategy among eligible opponents.
"highest" and "lowest" pick the best and worst ranks respectively.
"above" and "below" pick the nearest rank ahead of or behind yours.`

// challenge registers opponent lookup and the two forms of a ranked challenge.
func (a *app) challenge(ranks *cobra.Command) {
	opponents := a.command(ranks, "opponents [BOT_ID [TARGET]]",
		"Check eligible opponents and quota without starting a match", 0, 2, a.listOpponents)
	opponents.Long = `Supply your ranked BOT_ID, or use --game if you own one Bot in that game.
You can omit both if you own just one Bot. With BOT_ID you can also test a
TARGET. No match starts.

` + targetHelp
	opponents.Example = `  botzone ladder opponents --game Amazons
  botzone ladder opponents BOT_ID above`
	flagOnce(opponents.Flags(), "game", "Choose a `GAME` with exactly one owned Bot")

	challenge := a.command(ranks, `challenge BOT_ID TARGET [--apply ACCOUNT_ID [--wait SECONDS]]
  botzone ladder challenge BOT_ID --reconcile [--wait SECONDS]`,
		"Preview a ranked challenge against one opponent", 1, 2, a.runChallenge)
	challenge.DisableFlagsInUseLine = true
	challenge.Long = `Check "botzone ladder opponents BOT_ID" for eligible opponents and quota.

` + targetHelp + `

Strategies select again at submission. Use a Bot ID to choose a specific opponent.

Applying starts a real ranked match. If interrupted, omit TARGET when
checking the result with --reconcile.`
	challenge.Example = `  botzone ladder challenge BOT_ID highest
  botzone ladder challenge BOT_ID OPPONENT_BOT_ID
  botzone ladder challenge BOT_ID --reconcile`
	writeFlags(challenge, true)
	flagOnce(challenge.Flags(), "wait", "Wait 1 to 300 `SECONDS` for verification (default 60)")
}

// opponentRequest validates the Bot ID and optional opponent shared by both commands.
func opponentRequest(action string, args []string) (ladder.Request, error) {
	request := ladder.Request{Action: action, BotID: arg(args, 0), Choice: arg(args, 1)}
	if len(args) > 0 {
		if err := validateID(request.BotID); err != nil {
			return request, err
		}
	}
	if len(args) > 1 {
		strategy := slices.Contains([]string{"highest", "lowest", "above", "below"}, request.Choice)
		if request.Choice == request.BotID || !bz.ValidID(request.Choice) && !strategy {
			return request, Usage("Choose another Bot ID or highest, lowest, above or below.")
		}
	}
	return request, nil
}

// listOpponents checks quota and candidate selection without starting a match.
func (a *app) listOpponents(cmd *cobra.Command, args []string) (any, error) {
	request, err := opponentRequest(cmd.Name(), args)
	if err != nil {
		return nil, err
	}
	request.Game = value(cmd, "game")
	if cmd.Flags().Changed("game") && (request.BotID != "" || request.Game == "") {
		return nil, Usage("Specify your Bot ID or --game GAME.")
	}
	return ladder.Opponents(a.client, request)
}

// runChallenge previews, submits or reconciles one ranked challenge.
func (a *app) runChallenge(cmd *cobra.Command, args []string) (any, error) {
	request, err := opponentRequest(cmd.Name(), args)
	if err != nil {
		return nil, err
	}
	options, err := writeOptions(cmd, "")
	if err != nil {
		return nil, err
	}
	request.WriteOptions = options
	// Reconciliation uses the recorded opponent, even for a strategy.
	if request.Reconcile != (len(args) == 1) {
		return nil, Usage("Specify an opponent or strategy for a challenge. Omit the target for --reconcile.")
	}
	if cmd.Flags().Changed("wait") {
		request.Wait, err = positive(value(cmd, "wait"))
		if err != nil {
			return nil, err
		}
	}
	return ladder.Challenge(a.client, request)
}
