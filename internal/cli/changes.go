package cli

import (
	"github.com/spf13/cobra"

	"github.com/StarRainer/botzone-cli/internal/bot"
)

// changes registers Bot edits and deletions with preview and recovery options.
func (a *app) changes(bots *cobra.Command) {
	edit := a.command(bots, "edit BOT_ID FIELD VALUE [CONFIRMATION]",
		"Preview a change to Bot settings or source visibility", 3, 4, a.changeBot)
	edit.Long = `Choose one setting for a BOT_ID from "botzone bot list".

  description   A short description
  persistent    on or off (reuse the same process across turns)
  protocol      simple or json
  visibility    public or private

Protocol and execution changes affect all versions immediately.
If an edit makes or keeps source public, obtain separate approval.
Pass the preview's confirmation code as CONFIRMATION only with --apply.`
	edit.Example = `  botzone bot edit BOT_ID persistent on
  botzone bot edit BOT_ID visibility private`
	writeFlags(edit, true)

	remove := a.command(bots, "delete BOT_ID [CONFIRMATION]",
		"Preview deletion of the entire Bot and all versions", 1, 2, a.changeBot)
	remove.Long = `Deletion affects every version. Recovery is not guaranteed.
Check BOT_ID with "botzone bot info". Back up code with "botzone bot export".
After separate approval, pass the preview's confirmation code as CONFIRMATION
only with --apply.`
	remove.Example = "  botzone bot delete BOT_ID"
	writeFlags(remove, true)
}

// changeBot reads the confirmation after the Bot ID or the edit field and value.
func (a *app) changeBot(cmd *cobra.Command, args []string) (any, error) {
	if err := validateID(args[0]); err != nil {
		return nil, err
	}
	request := bot.Request{Action: cmd.Name(), BotID: args[0]}
	confirmation := arg(args, 1)
	if request.Action == "edit" {
		request.Field, request.Value = args[1], args[2]
		confirmation = arg(args, 3)
	}
	options, err := writeOptions(cmd, confirmation)
	if err != nil {
		return nil, err
	}
	request.WriteOptions = options
	if request.Action == "edit" {
		switch request.Field {
		case "description", "persistent", "protocol", "visibility":
		default:
			return nil, Usage("Choose description, persistent, protocol or visibility.")
		}
	}
	return bot.Change(a.client, request)
}
