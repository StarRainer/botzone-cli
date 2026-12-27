package cli

import (
	"github.com/spf13/cobra"

	"github.com/StarRainer/botzone-cli/internal/profile"
)

// profile registers public profile lookup and edits to the signed-in account.
func (a *app) profile() {
	profiles := group(a.root, "profile", "View accounts and update your profile")
	profiles.Long = `Run info without arguments to view your own profile after signing in.
Supply an ACCOUNT_ID for a public profile. Only your own profile can be edited.`
	profiles.Example = `  botzone profile info
  botzone profile edit nickname ExampleUser`

	a.command(profiles, "info [ACCOUNT_ID]", "Show your profile or a public account", 0, 1,
		func(_ *cobra.Command, args []string) (any, error) {
			if len(args) > 0 {
				if err := validateID(args[0]); err != nil {
					return nil, err
				}
			}
			return profile.Info(a.client, arg(args, 0))
		})

	edit := a.command(profiles, "edit {nickname|avatar} VALUE",
		"Preview a nickname or avatar change", 2, 2, a.editProfile)
	edit.Long = `Use a nickname of 3 to 18 Chinese characters, letters, digits or underscores.
It cannot start with a digit. For an avatar, supply a square PNG or JPEG file.
If a change is interrupted, check "botzone profile info" before trying again.`
	edit.Example = `  botzone profile edit nickname ExampleUser
  botzone profile edit avatar ./images/avatar.png`
	writeFlags(edit, false)
}

// editProfile limits changes to a nickname or avatar and checks the apply option.
func (a *app) editProfile(cmd *cobra.Command, args []string) (any, error) {
	options, err := writeOptions(cmd, "")
	if err != nil {
		return nil, err
	}
	if args[0] != "nickname" && args[0] != "avatar" {
		return nil, Usage("Choose nickname or avatar.")
	}
	return profile.Edit(a.client, args[0], args[1], options.ApplyAccountID)
}
