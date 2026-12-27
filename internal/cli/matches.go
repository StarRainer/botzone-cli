package cli

import (
	"strconv"

	"github.com/spf13/cobra"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/matches"
)

// matches registers public match searches, replay inspection and downloads.
func (a *app) matches() {
	replays := group(a.root, "matches", "Find and download public replays without signing in")
	replays.Long = `Find public matches without signing in. In the matches array, choose a row
with status "finished". Replace MATCH_ID with its full match_id to read the
replay or save it locally.`
	replays.Example = `  botzone matches list game Amazons 5
  botzone matches detail MATCH_ID
  botzone matches download ./replays MATCH_ID`

	list := a.command(replays, "list [game GAME [COUNT] | bot BOT_ID [COUNT]]",
		"List recent matches, optionally filtered by game or Bot", 0, 3, a.listMatches)
	list.Long = `List the 10 most recent public matches by default. To set COUNT, choose
a game from "botzone game list" or a Bot from "botzone ladder board GAME".
Use the previous next_before value with --before to continue.

For a replay, copy match_id from a row with status "finished" and run
"botzone matches download ./replays MATCH_ID".`
	list.Example = `  botzone matches list
  botzone matches list game Amazons 5
  botzone matches list bot BOT_ID 20 --version 0`
	flagOnce(list.Flags(), "version", "Filter list bot by zero-based `VERSION` number")
	flagOnce(list.Flags(), "before", "Resume with `MATCH_ID` from next_before")

	detail := a.command(replays, "detail MATCH_ID",
		"Read a public replay with its full log", 1, 1, a.matchDetail)
	detail.Long = `Use the match_id of a finished match from "botzone matches list".
Read players and log in the JSON output, or use download to save a file.`
	detail.Example = "  botzone matches detail MATCH_ID"

	download := a.command(replays, "download DIR MATCH_ID...",
		"Save replay JSON locally without overwriting existing files", 2, 1<<20, a.downloadMatches)
	download.Long = `Copy one or more finished match_id values from "botzone matches list".
Each replay is saved as DIR/MATCH_ID.json with players and log.
Existing files are never overwritten. Check failures and pending_ids in
the JSON on stdout even when the command exits with code 1.`
	download.Example = "  botzone matches download ./replays MATCH_ID"
}

// listMatches validates the page cursor and restricts version filters to Bot queries.
func (a *app) listMatches(cmd *cobra.Command, args []string) (any, error) {
	scope, target := arg(args, 0), arg(args, 1)
	if len(args) > 0 && (scope != "game" && scope != "bot" || target == "") {
		return nil, Usage("Specify game GAME or bot BOT_ID.")
	}
	if scope == "bot" {
		if err := validateID(target); err != nil {
			return nil, err
		}
	}
	count, version := 10, -1
	var err error
	if len(args) > 2 {
		count, err = positive(args[2])
		if err != nil {
			return nil, err
		}
	}
	if cmd.Flags().Changed("version") {
		version, err = strconv.Atoi(value(cmd, "version"))
		if scope != "bot" || err != nil || version < 0 {
			return nil, Usage("Use --version only with list bot. Version numbers start at 0.")
		}
	}
	before := value(cmd, "before")
	if cmd.Flags().Changed("before") {
		if err := validateID(before); err != nil {
			return nil, err
		}
	}
	result, err := matches.List(a.client, scope, target, count, version, before)
	if bz.ErrorCode(err) == "USAGE" {
		return nil, Usage(err.Error())
	}
	return result, err
}

// matchDetail checks the full match ID before fetching a public replay.
func (a *app) matchDetail(_ *cobra.Command, args []string) (any, error) {
	if err := validateID(args[0]); err != nil {
		return nil, err
	}
	return matches.Detail(a.client, args[0], nil)
}

// downloadMatches preserves the JSON report when a batch only partly succeeds.
func (a *app) downloadMatches(_ *cobra.Command, args []string) (any, error) {
	for _, matchID := range args[1:] {
		if err := validateID(matchID); err != nil {
			return nil, err
		}
	}
	result := matches.Download(a.client, args[0], args[1:])
	// Partial downloads still return their report on stdout.
	a.partial = result.Int("failed") > 0 || len(result["pending_ids"].([]string)) > 0
	return result, nil
}
