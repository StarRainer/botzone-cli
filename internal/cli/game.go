package cli

import (
	"github.com/spf13/cobra"

	"github.com/StarRainer/botzone-cli/internal/game"
)

// game registers catalog, rules and judge queries with their required arguments.
func (a *app) game() {
	games := group(a.root, "game", "Look up games, rules, examples and judge source")
	games.Long = `Use list to find the full Chinese name, English name or game ID for GAME.
Anyone can read game details and rules. Judge source requires sign-in
and may be restricted.`
	games.Example = `  botzone game list
  botzone game info Amazons
  botzone game rules Amazons`

	for _, spec := range []struct {
		use, summary string
		args         int
	}{
		{"list", "List game names, IDs and player counts", 0},
		{"info GAME", "Show game details and verified rule links", 1},
		{"rules GAME", "Read official rules, protocol instructions and examples", 1},
		{"judge GAME", "Read accessible judge source after signing in", 1},
	} {
		cmd := a.command(games, spec.use, spec.summary, spec.args, spec.args, a.queryGame)
		if cmd.Name() != "list" {
			cmd.Long = cmd.Short + ".\nUse a full name or game ID from \"botzone game list\"."
			cmd.Example = "  " + cmd.CommandPath() + " Amazons"
		}
	}
}

// queryGame passes a game selector for individual queries and none for the catalog.
func (a *app) queryGame(cmd *cobra.Command, args []string) (any, error) {
	return game.Query(a.client, cmd.Name(), arg(args, 0))
}
