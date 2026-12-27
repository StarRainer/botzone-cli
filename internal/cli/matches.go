package cli

import (
	"strconv"

	"github.com/spf13/cobra"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	matchdata "github.com/StarRainer/botzone-cli/internal/matches"
)

func (a *app) matches() {
	g := group(a.root, "matches", "Read and download public matches without a login")
	list := a.command(g, "list [game GAME | bot BOT_ID] [COUNT]", "Page through recent matches (default 10)", 0, 3, func(cmd *cobra.Command, args []string) (any, error) {
		scope, target := arg(args, 0), arg(args, 1)
		if len(args) > 0 && (scope != "game" && scope != "bot" || target == "") {
			return nil, Usage("Specify game GAME or bot BOT_ID.")
		}
		if scope == "bot" {
			if e := id(target); e != nil {
				return nil, e
			}
		}
		n, v := 10, -1
		var err error
		if len(args) > 2 {
			n, err = positive(args[2])
			if err != nil {
				return nil, err
			}
		}
		if cmd.Flags().Changed("version") {
			v, err = strconv.Atoi(value(cmd, "version"))
			if scope != "bot" || err != nil || v < 0 {
				return nil, Usage("Use --version only with list bot. Version numbers start at 0.")
			}
		}
		before := value(cmd, "before")
		if cmd.Flags().Changed("before") {
			if e := id(before); e != nil {
				return nil, e
			}
		}
		out, e := matchdata.List(a.client, scope, target, n, v, before)
		if bz.ErrorCode(e) == "USAGE" {
			return nil, Usage(e.Error())
		}
		return out, e
	})
	flagOnce(list.Flags(), "version", "Only include this zero-based Bot version")
	flagOnce(list.Flags(), "before", "Continue from the previous next_before value")
	a.command(g, "detail MATCH_ID", "Read a public replay including the complete log", 1, 1, func(cmd *cobra.Command, args []string) (any, error) {
		if e := id(args[0]); e != nil {
			return nil, e
		}
		return matchdata.Detail(a.client, args[0], nil)
	})
	a.command(g, "download DIR MATCH_ID...", "Save replay JSON without overwriting existing files. Check stdout even on failure.", 2, 1<<20, func(cmd *cobra.Command, args []string) (any, error) {
		for _, mid := range args[1:] {
			if e := id(mid); e != nil {
				return nil, e
			}
		}
		out := matchdata.Download(a.client, args[0], args[1:])
		a.partial = out.Int("failed") > 0 || len(out["pending_ids"].([]string)) > 0
		return out, nil
	})
}
