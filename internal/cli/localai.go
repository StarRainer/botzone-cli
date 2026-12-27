package cli

import (
	"fmt"
	"math"
	"runtime"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/localai"
)

// localAI registers key management and the command that starts a real match.
func (a *app) localAI() {
	local := group(a.root, "localai", "Check LocalAI keys or play a real match")
	local.Long = `Start with "key status" for offline settings, then use "key check" to see
the selected account and key source. Neither command starts a match.

"botzone localai play" starts a real match immediately. There is no preview.
Only run a trusted local executable. Never pass keys in command arguments.`
	local.Example = `  botzone localai key status
  botzone localai key check
  botzone localai play --help`

	key := a.command(local, "key [ACCOUNT_ID | status | check | clear [ACCOUNT_ID]]",
		"Inspect key settings, save a key or remove one locally", 0, 2, a.localKey)
	key.Long = `Use status to inspect local settings offline. Use check to see the match
account and key source without starting a match or printing the key.

With no arguments, save a key for the signed-in account. To select another
account, supply its ACCOUNT_ID. Enter the key only at the hidden terminal
prompt. BOTZONE_LOCALAI_KEY overrides saved keys.

Use clear to remove a saved key immediately. Omit ACCOUNT_ID to select the
signed-in account.`
	key.Example = `  botzone localai key status
  botzone localai key check
  botzone localai key ACCOUNT_ID`

	play := a.command(local, "play GAME ENGINE {simple|json} PLAYER PLAYER [PLAYER...]",
		"Start one real match using a trusted local executable", 5, math.MaxInt, a.play)
	play.Long = `This starts a real match immediately. There is no preview or --apply step.
Run "botzone localai key check" first. ENGINE must be a trusted executable
because it runs with your local user permissions.

Choose simple or json to match your engine. Give players in seat order.
Use me exactly once for the local seat and full Bot IDs for all other seats.
Check player count with "botzone game info GAME". If interrupted, check
the existing match on Botzone before starting another.`
	play.Example = `  botzone localai play Amazons ./player simple me BOT_ID
  botzone localai play Ataxx ./player json BOT_ID me`
}

// play checks the protocol and requires exactly one local seat before starting.
func (a *app) play(cmd *cobra.Command, args []string) (any, error) {
	game, engine, protocol, players := args[0], args[1], args[2], args[3:]
	if protocol != "simple" && protocol != "json" {
		return nil, Usage("Choose simple or json.")
	}
	localSeats := 0
	for _, player := range players {
		if player == "me" {
			localSeats++
		} else if !bz.ValidID(player) {
			return nil, Usage("Provide me and full Bot IDs in seat order.")
		}
	}
	if localSeats != 1 {
		return nil, Usage("List exactly one me and at least one Bot ID.")
	}
	return localai.Play(a.client, game, engine, protocol, players, a.promptKey, cmd.ErrOrStderr())
}

// localKey selects a key operation and validates any explicit account ID.
func (a *app) localKey(_ *cobra.Command, args []string) (any, error) {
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
}

// promptKey hides terminal input and explains whether the key will be saved.
func (a *app) promptKey(account string, save bool) (string, error) {
	if a.input == nil || !term.IsTerminal(int(a.input.Fd())) {
		return "", bz.Invalid(
			"LOCALAI_KEY_REQUIRED: Use a trusted terminal for key entry. Never send keys in chat.",
		)
	}
	action := "use once without saving"
	if save {
		action = "save unencrypted with owner-only permissions (0600), Ctrl+C to cancel"
		if runtime.GOOS == "windows" {
			action = "save with DPAPI encryption"
		}
	}
	fmt.Fprintf(a.root.ErrOrStderr(), "LocalAI key for account %s (input hidden, %s) ", account, action)
	key, err := term.ReadPassword(int(a.input.Fd()))
	fmt.Fprintln(a.root.ErrOrStderr())
	defer clear(key)
	if err != nil || a.client.Ctx.Err() != nil {
		return "", bz.Invalid("LocalAI key entry canceled.")
	}
	return string(key), nil
}
