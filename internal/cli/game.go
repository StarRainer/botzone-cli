package cli

import (
	"github.com/spf13/cobra"

	games "github.com/StarRainer/botzone-cli/internal/game"
)

func (a *app) game() {
	g := group(a.root, "game", "Look up games, rules, examples and judge source")
	for _, spec := range []struct {
		use, help string
		n         int
	}{
		{"list", "List Chinese and English names, game IDs and player counts", 0},
		{"info GAME", "Show game details and verified rule links", 1},
		{"rules GAME", "Read official rules, protocol instructions and examples", 1},
		{"judge GAME", "Read accessible judge source after signing in", 1},
	} {
		a.command(g, spec.use, spec.help, spec.n, spec.n, func(cmd *cobra.Command, args []string) (any, error) {
			return games.Query(a.client, cmd.Name(), arg(args, 0))
		})
	}
}
