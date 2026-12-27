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

// auth registers local session management and online identity checks.
func (a *app) auth() {
	session := group(a.root, "auth", "Manage the Botzone session on this machine")
	session.Long = `The CLI signs in separately from your browser. Check local settings with
status, use login if needed, then verify your account online with whoami.
BOTZONE_COOKIE takes precedence over a saved session.`
	session.Example = `  botzone auth status
  botzone auth login
  botzone auth whoami`

	status := a.command(session, "status", "Inspect local session settings offline", 0, 0,
		func(*cobra.Command, []string) (any, error) {
			return auth.Status(a.client, false)
		})
	status.Long = `Check for a saved session or BOTZONE_COOKIE without connecting to Botzone.
Run "botzone auth whoami" to verify that the session is still valid.`

	whoami := a.command(session, "whoami", "Verify the signed-in account online", 0, 0,
		func(*cobra.Command, []string) (any, error) {
			return auth.Identity(a.client)
		})
	whoami.Long = `Verify your session online. Use the returned account_id as ACCOUNT_ID
when a command asks you to confirm the account for a change.`

	logout := a.command(session, "logout", "Remove the saved local session", 0, 0,
		func(*cobra.Command, []string) (any, error) {
			return auth.Status(a.client, true)
		})
	logout.Long = `Remove the saved session on this machine. This leaves BOTZONE_COOKIE,
browser sessions and saved LocalAI keys unchanged.`

	login := a.command(session, "login", "Sign in interactively and save the verified session", 0, 0, a.login)
	login.Long = `Enter your email and password only at the prompts in a trusted terminal.
Password input is hidden. Unset BOTZONE_COOKIE before signing in.
The CLI saves the session locally after verifying the account.`
}

// login prompts for credentials only on a terminal and hides password input.
func (a *app) login(cmd *cobra.Command, _ []string) (any, error) {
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
	email, err := bufio.NewReader(a.input).ReadString('\n')
	if err != nil || a.client.Ctx.Err() != nil {
		return nil, bz.Invalid("Login canceled.")
	}
	fmt.Fprint(cmd.ErrOrStderr(), "Botzone password: ")
	password, err := term.ReadPassword(int(a.input.Fd()))
	fmt.Fprintln(cmd.ErrOrStderr())
	if err != nil || a.client.Ctx.Err() != nil {
		return nil, bz.Invalid("Login canceled.")
	}
	defer clear(password)
	return auth.Login(a.client, strings.TrimSpace(email), string(password))
}
