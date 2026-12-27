package cli

import (
	"github.com/spf13/cobra"

	"github.com/StarRainer/botzone-cli/internal/bot/query"
)

// bot registers Bot queries, releases, settings changes and recovery commands.
func (a *app) bot() {
	bots := group(a.root, "bot", "Manage Bots, versions, settings and source files")
	bots.Long = `Sign in and run "botzone bot list" to find your BOT_ID. Use "versions"
to find a version number or version ID for that Bot.

Check a new Bot with "botzone bot check", then preview with create.
Use publish for an existing Bot. If a change is interrupted, run
"botzone bot pending" before taking any further action.`
	bots.Example = `  botzone bot list --game Amazons
  botzone bot versions BOT_ID
  botzone bot check Amazons Demo rs simple player.rs
  botzone bot create Amazons Demo rs simple player.rs`

	list := a.command(bots, "list [ACCOUNT_ID]",
		"List your Bots or another account's public Bots", 0, 1, a.listBots)
	list.Long = `Without ACCOUNT_ID, list your own Bots after signing in.
Use the bot_id field as BOT_ID in other commands.`
	list.Example = `  botzone bot list
  botzone bot list --game Amazons --name Demo`
	list.Flags().String("game", "", "Filter by `GAME`")
	list.Flags().String("name", "", "Filter by Bot `NAME`")

	info := a.command(bots, "info BOT_ID",
		"Show settings and the latest version", 1, 1, a.queryBot)
	info.Example = "  botzone bot info BOT_ID"

	versions := a.command(bots, "versions BOT_ID [VERSION]",
		"Inspect all versions or select one", 1, 2, a.queryBot)
	versions.Long = `Use a BOT_ID from "botzone bot list". Omit VERSION for the full history,
or give a version number starting at 0, a version ID or latest.`
	versions.Example = `  botzone bot versions BOT_ID
  botzone bot versions BOT_ID latest`

	source := a.command(bots, "source BOT_ID VERSION [OUT]",
		"Print or save one version's source", 2, 3, a.queryBot)
	source.Long = `Select a version by number (starting at 0), version ID or latest.
Public text appears in JSON unless you specify a new file for OUT.
Private source requires --private and a new output file.`
	source.Example = `  botzone bot source BOT_ID latest
  botzone bot source BOT_ID 0 ./v0.rs --private`

	diff := a.command(bots, "diff BOT_ID OLD NEW [OUT]",
		"Compare the source of two versions", 3, 4, a.queryBot)
	diff.Long = `Use a number (starting at 0), a version ID or latest for OLD and NEW.
Private diffs require --private and a new output file.`
	diff.Example = `  botzone bot diff BOT_ID 0 latest
  botzone bot diff BOT_ID 0 1 ./changes.diff --private`

	export := a.command(bots, "export BOT_ID DIRECTORY VERSION...",
		"Back up source versions locally", 3, 1<<20, a.queryBot)
	export.Long = `Save source in a new BOT_ID subdirectory under DIRECTORY.
Give version numbers (starting at 0), version IDs or latest.
Use all by itself to include every version.`
	export.Example = `  botzone bot export BOT_ID ./history 0 1
  botzone bot export BOT_ID ./backup all --private`

	for _, cmd := range []*cobra.Command{source, diff, export} {
		cmd.Flags().Bool("private", false, "Verify ownership and save private source to new files only")
	}

	a.pending(bots)
	a.publish(bots)
	a.changes(bots)
}

// listBots applies game and name filters to a personal or public Bot list.
func (a *app) listBots(cmd *cobra.Command, args []string) (any, error) {
	if len(args) > 0 {
		if err := validateID(args[0]); err != nil {
			return nil, err
		}
	}
	return query.List(a.client, arg(args, 0), value(cmd, "game"), value(cmd, "name"))
}

// queryBot validates the Bot ID before reading metadata or exporting source.
func (a *app) queryBot(cmd *cobra.Command, args []string) (any, error) {
	botID := args[0]
	if err := validateID(botID); err != nil {
		return nil, err
	}
	private := enabled(cmd, "private")
	switch cmd.Name() {
	case "info":
		return query.Info(a.client, botID)
	case "versions":
		return query.FetchVersionHistory(a.client, botID, arg(args, 1))
	case "source":
		if args[1] == "" {
			return nil, Usage("Specify a version for the source.")
		}
		return query.Source(a.client, botID, args[1], arg(args, 2), private)
	case "diff":
		if args[1] == "" || args[2] == "" {
			return nil, Usage("Specify both OLD and NEW versions for a diff.")
		}
		return query.Diff(a.client, botID, args[1], args[2], arg(args, 3), private)
	case "export":
		return query.Export(a.client, botID, args[1], args[2:], private)
	default:
		return nil, Usage("Unknown Bot query.")
	}
}
