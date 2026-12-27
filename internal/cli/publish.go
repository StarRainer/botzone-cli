package cli

import (
	"github.com/spf13/cobra"

	botapi "github.com/StarRainer/botzone-cli/internal/bot"
)

func (a *app) publish(g *cobra.Command) {
	a.command(g, "pending", "List local pending Bot and ladder operations", 0, 0, func(*cobra.Command, []string) (any, error) { return botapi.Pending(a.client) })
	for _, s := range []struct {
		use, help string
		min, max  int
	}{
		{"check GAME NAME [LANGUAGE PROTOCOL SOURCE]", "Check creation requirements without submitting", 2, 5},
		{"create GAME NAME LANGUAGE PROTOCOL SOURCE", "Preview a new Bot using simple or json interaction", 5, 5},
		{"publish BOT_ID SOURCE", "Preview a new version of your Bot", 2, 2},
		{"repair OPERATION_ID [CONFIRMATION]", "Verify a release or restore confirmed runtime differences after creation", 1, 2},
	} {
		c := a.command(g, s.use, s.help, s.min, s.max, func(cmd *cobra.Command, args []string) (any, error) {
			q := botapi.Request{Action: cmd.Name(), Public: enabled(cmd, "public"), Persistent: enabled(cmd, "persistent")}
			if cmd.Flags().Lookup("description") != nil && cmd.Flags().Changed("description") {
				desc := value(cmd, "description")
				q.Description = &desc
			}
			var code string
			switch q.Action {
			case "check", "create":
				q.Game, q.Name = args[0], args[1]
				q.Language = arg(args, 2)
				q.Protocol = arg(args, 3)
				q.Source = arg(args, 4)
				if len(args) >= 4 && q.Protocol != "simple" && q.Protocol != "json" {
					return nil, Usage("Choose simple or json.")
				}
				if q.Action == "check" {
					return botapi.Check(a.client, q)
				}
			case "publish":
				if e := id(args[0]); e != nil {
					return nil, e
				}
				q.BotID, q.Source = args[0], args[1]
			case "repair":
				q.OperationID = args[0]
				code = arg(args, 1)
			}
			w, e := writeOptions(cmd, code)
			if e != nil {
				return nil, e
			}
			q.WriteOptions = w
			return botapi.Release(a.client, q)
		})
		if c.Name() == "create" || c.Name() == "check" {
			c.Flags().Bool("persistent", false, "Enable persistent execution")
		}
		if c.Name() != "repair" {
			c.Flags().String("description", "", "Use this description instead of the game name or current description")
			c.Flags().Bool("public", false, "Acknowledge a public source submission after separate approval")
		}
		if c.Name() != "check" {
			writeFlags(c, true)
		}
	}
}
