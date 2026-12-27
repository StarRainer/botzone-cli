package cli

import (
	"fmt"
	"runtime"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/localai"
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
	a.command(g, "play GAME ENGINE {simple|json} PLAYER PLAYER [PLAYER...]", "Start one real match. Give players in seat order with exactly one me and full Bot IDs for all other seats.", 5, int(^uint(0)>>1), func(cmd *cobra.Command, args []string) (any, error) {
		if args[2] != "simple" && args[2] != "json" {
			return nil, Usage("Choose simple or json.")
		}
		locals := 0
		for _, id := range args[3:] {
			if id == "me" {
				locals++
			} else if !bz.ValidID(id) {
				return nil, Usage("Provide me and full Bot IDs in seat order.")
			}
		}
		if locals != 1 {
			return nil, Usage("List exactly one me and at least one Bot ID.")
		}
		return localai.Play(a.client, args[0], args[1], args[2], args[3:], a.promptKey, cmd.ErrOrStderr())
	})
	a.command(g, "key [ACCOUNT_ID | status | check | clear [ACCOUNT_ID]]", "Save with hidden input, inspect offline settings, check account and source, or clear one saved key", 0, 2, func(cmd *cobra.Command, args []string) (any, error) {
		target := arg(args, 0)
		if len(args) == 2 && target != "clear" {
			return nil, Usage("Only clear accepts a following account ID.")
		}
		switch target {
		case "status":
			return localai.KeyStatus(a.client)
		case "check":
			return localai.CheckKey(a.client)
		case "clear":
			if len(args) == 2 && !bz.ValidID(args[1]) {
				return nil, Usage("Invalid account.")
			}
			return localai.ConfigureKey(a.client, arg(args, 1), true, a.promptKey)
		default:
			if len(args) == 1 && !bz.ValidID(target) {
				return nil, Usage("Invalid account.")
			}
			return localai.ConfigureKey(a.client, target, false, a.promptKey)
		}
	})
}
