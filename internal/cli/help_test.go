package cli

import (
	"io"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// TestHelpGuidance checks that rendered help explains first steps and write risks.
func TestHelpGuidance(t *testing.T) {
	client := offlineClient(t)
	for _, tc := range []struct {
		path  string
		terms []string
	}{
		{"", []string{
			"botzone matches list game Amazons 5", "botzone matches download ./replays MATCH_ID",
			"auth whoami", "bot list", "24 lowercase", "real match",
		}},
		{"skill install", []string{"--project", ".agents/skills/botzone", "--update", ".agents/backups/"}},
		{"matches list", []string{"status \"finished\"", "match_id", "botzone matches list game Amazons 5"}},
		{"matches download", []string{
			"botzone matches download ./replays MATCH_ID", "MATCH_ID.json", "pending_ids",
		}},
		{"bot create", []string{"language_ids", "simple or json", "ready_to_submit", "--public", "between turns"}},
		{"bot repair", []string{"release-", "repairable", "confirmation"}},
		{"bot delete", []string{"every version", "separate approval", "CONFIRMATION"}},
		{"ladder join", []string{"--accept-score-reset", "separate approval"}},
		{"ladder challenge", []string{"omit TARGET", "highest", "lowest", "above", "below", "nearest rank"}},
		{"storage upload", []string{"storage usage", "storage verify", "phase is mkdir", "next_command", "Do not resubmit"}},
		{"storage delete", []string{"nonempty", "CONFIRMATION"}},
		{"localai play", []string{"real match", "no preview", "localai key check", "seat order"}},
	} {
		args := append(strings.Fields(tc.path), "--help")
		code, out, stderr := executeClient(client, args...)
		if code != 0 || stderr != "" {
			t.Fatalf("%v exited %d: %s", args, code, stderr)
		}
		for _, term := range tc.terms {
			if !strings.Contains(out, term) {
				t.Errorf("%v missing %q", args, term)
			}
		}
	}
}

// TestHelpExamples parses every help example without invoking a command handler.
func TestHelpExamples(t *testing.T) {
	client := offlineClient(t)
	root := newApp(client, nil, io.Discard, io.Discard).root
	commands := append([]*cobra.Command{root}, root.Commands()...)
	for _, group := range root.Commands() {
		commands = append(commands, group.Commands()...)
	}
	for _, cmd := range commands {
		if cmd.HasSubCommands() && !cmd.HasExample() {
			t.Errorf("%s has no starting examples", cmd.CommandPath())
		}
		if cmd.Flags().Lookup("apply") != nil {
			if !cmd.HasExample() || !strings.Contains(cmd.Long, "auth whoami") ||
				!strings.Contains(cmd.Long, "--apply ACCOUNT_ID") {
				t.Errorf("%s lacks preview or account instructions", cmd.CommandPath())
			}
			if cmd.Flags().Lookup("reconcile") != nil && !strings.Contains(cmd.Long, "bot pending") {
				t.Errorf("%s lacks recovery instructions", cmd.CommandPath())
			}
		}
		// Examples use one command per line with unquoted placeholders. Parse
		// their flags and arguments without ever running an action.
		for line := range strings.Lines(cmd.Example) {
			args := strings.Fields(line)
			if len(args) < 3 || args[0] != root.Name() {
				t.Fatalf("%s has an invalid example %q", cmd.CommandPath(), line)
			}
			tree := newApp(client, nil, io.Discard, io.Discard).root
			target, rest, err := tree.Find(args[1:])
			if err != nil || target.CommandPath() != strings.Join(args[:3], " ") {
				t.Fatalf("could not route %q: %v", line, err)
			}
			target.InitDefaultHelpFlag()
			if err := target.ParseFlags(rest); err != nil {
				t.Fatalf("%q: %v", line, err)
			}
			if target.Flags().Changed("apply") {
				t.Errorf("example should stop at the preview: %q", line)
			}
			if !target.Flags().Changed("help") {
				if err := target.ValidateArgs(target.Flags().Args()); err != nil {
					t.Errorf("%q: %v", line, err)
				}
			}
		}
	}
}

// TestHelpPrivacy checks that help never echoes secrets from arguments or settings.
func TestHelpPrivacy(t *testing.T) {
	client := offlineClient(t)
	t.Setenv("BOTZONE_COOKIE", "sid=sentinel")
	t.Setenv("BOTZONE_LOCALAI_KEY", "sentinel")
	for _, args := range [][]string{
		{"help", "sentinel"},
		{"help", "auth", "login"},
		{"auth", "login", "sentinel", "--help"},
		{"localai", "key", "sentinel", "--help"},
		{"bot", "create", "--description=sentinel", "--help"},
	} {
		code, out, stderr := executeClient(client, args...)
		if code != 0 || stderr != "" || !strings.Contains(out, "Usage:") ||
			strings.Contains(out+stderr, "sentinel") {
			t.Errorf("unsafe or missing help for %s", args[0])
		}
	}
}
