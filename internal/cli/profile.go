package cli

import (
	"github.com/spf13/cobra"

	"github.com/StarRainer/botzone-cli/internal/profile"
)

func (a *app) profile() {
	g := group(a.root, "profile", "View accounts and update your profile")
	a.command(g, "info [ACCOUNT_ID]", "Show your profile or a public account", 0, 1, func(cmd *cobra.Command, args []string) (any, error) {
		if len(args) > 0 {
			if e := id(args[0]); e != nil {
				return nil, e
			}
		}
		return profile.Info(a.client, arg(args, 0))
	})
	edit := a.command(g, "edit nickname|avatar VALUE", "Preview a nickname or a square PNG/JPEG avatar", 2, 2, func(cmd *cobra.Command, args []string) (any, error) {
		w, e := writeOptions(cmd, "")
		if e != nil {
			return nil, e
		}
		if args[0] != "nickname" && args[0] != "avatar" {
			return nil, Usage("Choose nickname or avatar.")
		}
		return profile.Edit(a.client, args[0], args[1], w.Apply)
	})
	writeFlags(edit, false)
}
