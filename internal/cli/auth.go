package cli

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/StarRainer/botzone-cli/internal/auth"
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
)

func (a *app) auth() {
	g := group(a.root, "auth", "Manage the Botzone session on this machine")
	a.command(g, "status", "Inspect local session settings offline", 0, 0, func(*cobra.Command, []string) (any, error) { return auth.Status(a.client, false) })
	a.command(g, "whoami", "Verify the signed-in account online", 0, 0, func(*cobra.Command, []string) (any, error) { return auth.Identity(a.client) })
	a.command(g, "logout", "Remove the saved local session", 0, 0, func(*cobra.Command, []string) (any, error) { return auth.Status(a.client, true) })
	a.command(g, "login", "Sign in interactively and save a verified session", 0, 0, func(cmd *cobra.Command, _ []string) (any, error) {
		if err := a.client.Persistent(); err != nil {
			return nil, err
		}
		if _, external := os.LookupEnv("BOTZONE_COOKIE"); external {
			return nil, bz.Invalid("BOTZONE_COOKIE takes precedence. Unset it in this terminal before signing in.")
		}
		if a.input == nil || !term.IsTerminal(int(a.input.Fd())) {
			return nil, bz.Invalid("Sign in from your own interactive terminal.")
		}
		fmt.Fprint(cmd.ErrOrStderr(), "Botzone email: ")
		email, e := bufio.NewReader(a.input).ReadString('\n')
		if e != nil || a.client.Ctx.Err() != nil {
			return nil, bz.Invalid("Login canceled.")
		}
		fmt.Fprint(cmd.ErrOrStderr(), "Botzone password: ")
		password, e := term.ReadPassword(int(a.input.Fd()))
		fmt.Fprintln(cmd.ErrOrStderr())
		if e != nil || a.client.Ctx.Err() != nil {
			return nil, bz.Invalid("Login canceled.")
		}
		defer clear(password)
		return auth.Login(a.client, strings.TrimSpace(email), string(password))
	})
}
