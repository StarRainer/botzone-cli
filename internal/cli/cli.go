// Package cli translates terminal arguments into Botzone operations.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
)

type app struct {
	root    *cobra.Command
	input   *os.File
	client  *bz.Client
	result  any
	partial bool
	started bool
}

type handler func(*cobra.Command, []string) (any, error)

// group adds a command that requires the user to select a subcommand.
func group(root *cobra.Command, name, summary string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   name,
		Short: summary,
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return Usage("Specify a subcommand.")
		},
	}
	root.AddCommand(cmd)
	return cmd
}

// command checks argument counts before running a handler and storing its result.
func (a *app) command(parent *cobra.Command, use, summary string, min, max int, run handler) *cobra.Command {
	cmd := &cobra.Command{
		Use:   use,
		Short: summary,
		Args:  cobra.RangeArgs(min, max),
		RunE: func(cmd *cobra.Command, args []string) error {
			a.started = true
			var err error
			a.result, err = run(cmd, args)
			return err
		},
	}
	parent.AddCommand(cmd)
	return cmd
}

// newApp builds a fresh command tree so flag values stay local to one invocation.
func newApp(client *bz.Client, in *os.File, out, stderr io.Writer) *app {
	root := &cobra.Command{
		Use:   "botzone",
		Short: "Explore Botzone games, watch matches and manage your Bots",
		Long: `Explore games, rankings and replays without signing in.
Start with "botzone matches list game Amazons 5". For a replay, replace
MATCH_ID below with the match_id of a finished match.

For your own Bots, run "botzone auth login" in a trusted terminal.
Get ACCOUNT_ID from "botzone auth whoami" and BOT_ID from "botzone bot list".
Replace these placeholders with full IDs (24 lowercase hexadecimal characters).

For commands that accept --apply, omit it to preview changes first.
"botzone localai play" starts a real match immediately.
Never put passwords, cookies or keys in command arguments.`,
		Example: `  botzone matches list game Amazons 5
  botzone matches download ./replays MATCH_ID
  botzone game list
  botzone game rules Amazons
  botzone ladder board Amazons 1 10
  botzone bot create --help`,
		SilenceErrors:      true,
		SilenceUsage:       true,
		DisableSuggestions: true,
	}
	root.CompletionOptions.DisableDefaultCmd = true
	root.SetOut(out)
	root.SetErr(stderr)
	root.SetHelpCommand(&cobra.Command{
		Use:   "help [command]",
		Short: "Show help for a command",
		Run: func(cmd *cobra.Command, args []string) {
			// Cobra's default help echoes unknown topics, which may contain secrets.
			target, _, err := root.Find(args)
			if err != nil {
				cmd.Println("Unknown help topic.")
				target = root
			}
			target.InitDefaultHelpFlag()
			_ = target.Help()
		},
	})

	a := &app{root: root, client: client, input: in}
	a.auth()
	a.localAI()
	a.ladder()
	a.storage()
	a.profile()
	a.matches()
	a.bot()
	a.game()
	a.skill()
	return a
}

// writeJSON emits one JSON value per line without escaping HTML characters.
func writeJSON(w io.Writer, v any) error {
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	return encoder.Encode(v)
}

// run routes results and diagnostics to separate streams and maps errors to exit codes.
func (a *app) run(ctx context.Context, args []string) int {
	root := a.root
	root.SetArgs(args)
	errOut := root.ErrOrStderr()
	if len(args) == 0 {
		root.InitDefaultHelpFlag()
		root.InitDefaultHelpCmd()
		_ = root.Help()
		return 2
	}
	if args[0] == "localai" {
		for _, arg := range args[1:] {
			name, _, _ := strings.Cut(arg, "=")
			switch name {
			case "--key", "--secret", "--token", "--cookie", "--localai-key":
				fmt.Fprintln(errOut, "Never put keys or cookies on the command line.")
				return 2
			}
		}
	}
	cmd, err := root.ExecuteContextC(ctx)
	if err != nil {
		var usage usageError
		if errors.As(err, &usage) || cmd == nil || !a.started {
			// Never echo untrusted arguments such as misplaced passwords or keys.
			hint := "Check --help for usage."
			if args[0] == "auth" {
				hint += " Enter passwords only at the terminal prompt."
			} else if args[0] == "localai" && arg(args, 1) == "key" {
				hint += " Enter keys only at the terminal prompt."
			} else if usage != "" {
				hint = usage.Error()
			}
			if args[0] == "matches" {
				_ = writeJSON(root.OutOrStdout(), bz.Object{"error": hint})
			}
			fmt.Fprintln(errOut, "botzone:", hint)
			return 2
		}
		_ = writeJSON(errOut, bz.Report(err))
		return 1
	}
	if a.result != nil {
		if writeJSON(root.OutOrStdout(), a.result) != nil {
			return 1
		}
	}
	if a.partial {
		return 1
	}
	return 0
}

// Run executes one command and returns its process exit code.
func Run(ctx context.Context, args []string, in *os.File, out, stderr io.Writer) int {
	return newApp(bz.NewClient(ctx), in, out, stderr).run(ctx, args)
}
