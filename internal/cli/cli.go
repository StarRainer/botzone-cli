// Package cli translates terminal arguments into Botzone operations.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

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
type usageError string

func (e usageError) Error() string { return string(e) }
func Usage(s string) error         { return usageError(s) }

func group(root *cobra.Command, name, help string) *cobra.Command {
	c := &cobra.Command{Use: name, Short: help, Args: cobra.NoArgs}
	c.RunE = func(*cobra.Command, []string) error { return Usage("Specify a subcommand.") }
	root.AddCommand(c)
	return c
}

func (a *app) command(parent *cobra.Command, use, help string, min, max int, h handler) *cobra.Command {
	c := &cobra.Command{Use: use, Short: help, Args: cobra.RangeArgs(min, max), DisableFlagsInUseLine: false}
	c.RunE = func(cmd *cobra.Command, args []string) error {
		a.started = true
		var err error
		a.result, err = h(cmd, args)
		return err
	}
	parent.AddCommand(c)
	return c
}

func flagOnce(f *pflag.FlagSet, name, usage string) {
	f.Var(&singleValue{}, name, usage)
}

type singleValue struct {
	set bool
	val string
}

func (v *singleValue) Type() string   { return "value" }
func (v *singleValue) String() string { return v.val }
func (v *singleValue) Set(s string) error {
	if v.set {
		return Usage("Specify this option only once.")
	}
	v.set = true
	v.val = s
	return nil
}
func value(c *cobra.Command, key string) string {
	if f := c.Flags().Lookup(key); f != nil {
		return f.Value.String()
	}
	return ""
}
func enabled(c *cobra.Command, key string) bool { return value(c, key) == "true" }
func arg(args []string, i int) string {
	if i < len(args) {
		return args[i]
	}
	return ""
}
func positive(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0, Usage("Use a positive integer.")
	}
	return n, nil
}
func id(s string) error {
	if !bz.ValidID(s) {
		return Usage("Enter the full ID (24 lowercase hexadecimal characters).")
	}
	return nil
}
func writeJSON(w io.Writer, v any) error {
	e := json.NewEncoder(w)
	e.SetEscapeHTML(false)
	return e.Encode(v)
}

func newApp(client *bz.Client, in *os.File, out, stderr io.Writer) *app {
	root := &cobra.Command{Use: "botzone", Short: "Interact with Botzone from the terminal", SilenceErrors: true, SilenceUsage: true, DisableSuggestions: true}
	root.CompletionOptions.DisableDefaultCmd = true
	root.SetOut(out)
	root.SetErr(stderr)
	a := &app{root: root, client: client, input: in}
	a.auth()
	a.localAI()
	a.ladder()
	a.storage()
	a.profile()
	a.matches()
	a.bot()
	a.game()
	return a
}

func (a *app) run(ctx context.Context, args []string) int {
	root := a.root
	root.SetArgs(args)
	errOut := root.ErrOrStderr()
	if len(args) == 0 {
		root.Help()
		return 2
	}
	if args[0] == "localai" {
		for _, arg := range args[1:] {
			switch strings.SplitN(arg, "=", 2)[0] {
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

func Run(ctx context.Context, args []string, in *os.File, out, stderr io.Writer) int {
	return newApp(bz.NewClient(ctx), in, out, stderr).run(ctx, args)
}
