package cli

import (
	"github.com/spf13/cobra"

	"github.com/StarRainer/botzone-cli/internal/bot/query"
)

func (a *app) bot() {
	g := group(a.root, "bot", "Manage Bots, versions, settings and source files")
	a.publish(g)
	a.changes(g)
	list := a.command(g, "list [ACCOUNT_ID]", "List your Bots or another account's public Bots", 0, 1, func(cmd *cobra.Command, args []string) (any, error) {
		if len(args) > 0 {
			if e := id(args[0]); e != nil {
				return nil, e
			}
		}
		return query.List(a.client, arg(args, 0), value(cmd, "game"), value(cmd, "name"))
	})
	list.Flags().String("game", "", "Filter by game")
	list.Flags().String("name", "", "Filter by Bot name")
	for _, spec := range []struct {
		use, help string
		min, max  int
	}{
		{"info BOT_ID", "Show settings and latest version", 1, 1}, {"versions BOT_ID [VERSION]", "Inspect all versions or one number, ID or latest", 1, 2},
		{"source BOT_ID VERSION [OUT]", "Print or save a version's source", 2, 3}, {"diff BOT_ID OLD NEW [OUT]", "Compare code across two versions", 3, 4}, {"export BOT_ID DIRECTORY VERSION...", "Back up selected versions or all into a fresh directory", 3, 1 << 20},
	} {
		cmd := a.command(g, spec.use, spec.help, spec.min, spec.max, func(cmd *cobra.Command, args []string) (any, error) {
			if e := id(args[0]); e != nil {
				return nil, e
			}
			priv := enabled(cmd, "private")
			switch cmd.Name() {
			case "info", "versions":
				return query.Info(a.client, args[0], arg(args, 1), cmd.Name() == "versions")
			case "source":
				return query.Source(a.client, args[0], args[1], "", arg(args, 2), priv)
			case "diff":
				return query.Source(a.client, args[0], args[1], args[2], arg(args, 3), priv)
			default:
				return query.Export(a.client, args[0], args[1], args[2:], priv)
			}
		})
		if spec.min >= 2 {
			cmd.Flags().Bool("private", false, "Verify ownership and save private source to new files only")
		}
	}
}
