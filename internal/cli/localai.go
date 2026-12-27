package cli

import (
	"fmt"
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/spf13/cobra"
	"golang.org/x/term"
	"runtime"
)

func (a *app) promptKey(account string, save bool) (string, error) {
	if a.input == nil || !term.IsTerminal(int(a.input.Fd())) {
		return "", bz.Invalid("LOCALAI_KEY_REQUIRED: Use a trusted terminal for key entry. Never send keys in chat.")
	}
	action := "use once without saving"
	if save {
		action = "save unencrypted with owner-only permissions (0600), Ctrl+C to cancel"
		if runtime.GOOS == "windows" {
			action = "save with DPAPI encryption"
		}
	}
	fmt.Fprintf(a.root.ErrOrStderr(), "LocalAI key for account %s (input hidden, %s) ", account, action)
	v, e := term.ReadPassword(int(a.input.Fd()))
	fmt.Fprintln(a.root.ErrOrStderr())
	defer clear(v)
	if e != nil || a.client.Ctx.Err() != nil {
		return "", bz.Invalid("LocalAI key entry canceled.")
	}
	return string(v), nil
}
func (a *app) localAI() {
	g := group(a.root, "localai", "Manage LocalAI keys or play one match with a trusted executable")
	a.command(g, "key [ACCOUNT_ID | status | check | clear [ACCOUNT_ID]]", "Save with hidden input, inspect offline settings, check account and source, or clear one saved key", 0, 2, func(cmd *cobra.Command, args []string) (any, error) {
		target := arg(args, 0)
		if len(args) == 2 && target != "clear" {
			return nil, Usage("Only clear accepts a following account ID.")
		}
		switch target {
		case "status":
			return a.client.KeyStatus()
		case "check":
			return a.client.CheckKey()
		case "clear":
			if len(args) == 2 && !bz.ValidID(args[1]) {
				return nil, Usage("Invalid account.")
			}
			return a.client.ConfigureKey(arg(args, 1), true, a.promptKey)
		default:
			if len(args) == 1 && !bz.ValidID(target) {
				return nil, Usage("Invalid account.")
			}
			return a.client.ConfigureKey(target, false, a.promptKey)
		}
	})
}
