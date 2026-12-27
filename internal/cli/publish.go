package cli

import (
	"github.com/spf13/cobra"

	"github.com/StarRainer/botzone-cli/internal/bot"
)

// publish registers creation checks, releases and recovery for pending operations.
func (a *app) publish(bots *cobra.Command) {
	pending := a.command(bots, "pending", "Find unresolved Bot and ladder changes", 0, 0,
		func(*cobra.Command, []string) (any, error) {
			return bot.Pending(a.client)
		})
	pending.Long = `Verify the signed-in account online and list its local pending operations.
Use next_command as an argument list to check each result without resubmitting.
For interrupted uploads, see "botzone storage usage".`

	check := a.command(bots, "check GAME NAME [LANGUAGE PROTOCOL SOURCE]",
		"Check creation requirements without submitting", 2, 5, a.releaseBot)
	check.Long = `After signing in, check name availability and find supported language_ids.
For a full check, also give the compiler ID, protocol (simple or json) and
one prepared source file. Review blockers before running "botzone bot create".
This check neither compiles the code nor creates a submission preview.`
	check.Example = `  botzone bot check Amazons Demo
  botzone bot check Amazons Demo rs simple player.rs`

	create := a.command(bots, "create GAME NAME LANGUAGE PROTOCOL SOURCE",
		"Preview a new Bot with private source by default", 5, 5, a.releaseBot)
	create.Long = `Use "botzone bot check GAME NAME" to find supported language_ids.
Choose simple or json for PROTOCOL. Supply a single UTF-8 source file
(up to 4 MiB). Review the digest, visibility, settings and ready_to_submit.
Making source public requires separate approval and --public on the preview.`
	create.Example = `  botzone bot create Amazons Demo rs simple player.rs
  botzone bot create Ataxx Demo cpp17 json player.cpp --persistent`

	publish := a.command(bots, "publish BOT_ID SOURCE",
		"Preview a new version of an existing Bot", 2, 2, a.releaseBot)
	publish.Long = `Find BOT_ID with "botzone bot list". Supply one UTF-8 source file (up to
4 MiB). The new version uses the Bot's current compiler and visibility.
For public source, obtain separate approval and preview again with --public.
Check the digest, base version and ready_to_submit before applying.`
	publish.Example = "  botzone bot publish BOT_ID player.rs"

	repair := a.command(bots, "repair OPERATION_ID [CONFIRMATION]",
		"Verify a release or preview a runtime settings repair", 1, 2, a.releaseBot)
	repair.Long = `Copy the full OPERATION_ID, including release-, from "botzone bot pending".
Use --reconcile to verify a creation or publication without uploading again.

If repairable is true, omit --reconcile to preview restoring the original
execution settings after creation. This affects every version. If the preview
requires confirmation, get separate approval to keep source public and pass
its confirmation code as CONFIRMATION only with --apply.`
	repair.Example = `  botzone bot repair OPERATION_ID --reconcile
  botzone bot repair OPERATION_ID`

	for _, cmd := range []*cobra.Command{check, create} {
		cmd.Flags().Bool("persistent", false, "Enable persistent execution")
	}
	for _, cmd := range []*cobra.Command{check, create, publish} {
		cmd.Flags().String("description", "", "Set the description to `TEXT` (1 to 100 characters)")
		cmd.Flags().Bool("public", false, "Allow public source after separate approval")
	}
	for _, cmd := range []*cobra.Command{create, publish, repair} {
		writeFlags(cmd, true)
	}
}

// releaseBot builds a request while preserving an explicitly empty description.
func (a *app) releaseBot(cmd *cobra.Command, args []string) (any, error) {
	request := bot.Request{
		Action:     cmd.Name(),
		Public:     enabled(cmd, "public"),
		Persistent: enabled(cmd, "persistent"),
	}
	// An explicit empty description must still go through validation.
	if cmd.Flags().Changed("description") {
		description := value(cmd, "description")
		request.Description = &description
	}
	var confirmation string
	switch request.Action {
	case "check", "create":
		request.Game, request.Name = args[0], args[1]
		request.Language = arg(args, 2)
		request.Protocol = arg(args, 3)
		request.Source = arg(args, 4)
		if len(args) >= 4 && request.Protocol != "simple" && request.Protocol != "json" {
			return nil, Usage("Choose simple or json.")
		}
		if request.Action == "check" {
			return bot.Check(a.client, request)
		}
	case "publish":
		if err := validateID(args[0]); err != nil {
			return nil, err
		}
		request.BotID, request.Source = args[0], args[1]
	case "repair":
		request.OperationID = args[0]
		confirmation = arg(args, 1)
	}
	options, err := writeOptions(cmd, confirmation)
	if err != nil {
		return nil, err
	}
	request.WriteOptions = options
	return bot.Release(a.client, request)
}
