package cli

import (
	"github.com/spf13/cobra"

	botapi "github.com/StarRainer/botzone-cli/internal/bot"
)

func (a *app) changes(g *cobra.Command) {
	for _, s := range []struct {
		use, help string
		n         int
	}{
		{"edit BOT_ID FIELD VALUE [CONFIRMATION]", "Change description, persistent (on/off), protocol (simple/json) or visibility (public/private)", 3},
		{"delete BOT_ID [CONFIRMATION]", "Delete the entire Bot and all versions after separate confirmation", 1},
	} {
		cmd := a.command(g, s.use, s.help, s.n, s.n+1, func(cmd *cobra.Command, args []string) (any, error) {
			if e := id(args[0]); e != nil {
				return nil, e
			}
			w, e := writeOptions(cmd, arg(args, s.n))
			if e != nil {
				return nil, e
			}
			q := botapi.Request{Action: cmd.Name(), BotID: args[0], WriteOptions: w}
			if q.Action == "edit" {
				q.Field, q.Value = args[1], args[2]
				switch q.Field {
				case "description", "persistent", "protocol", "visibility":
				default:
					return nil, Usage("Choose description, persistent, protocol or visibility.")
				}
			}
			return botapi.Change(a.client, q)
		})
		writeFlags(cmd, true)
	}
}
