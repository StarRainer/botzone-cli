package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
	"unicode"

	"github.com/spf13/cobra"
)

// TestOriginalExamples checks Cobra routing, flags and argument counts without
// running handlers. The examples use dummy IDs and follow CrystaSkills d0c8c48.
func TestOriginalExamples(t *testing.T) {
	file, err := os.Open("testdata/commands.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	client := offlineClient(t)
	vectors := map[string]bool{}
	recovery := map[string]bool{}
	scan := bufio.NewScanner(file)
	seen := map[string]bool{}
	for scan.Scan() {
		var args []string
		if err = json.Unmarshal(scan.Bytes(), &args); err != nil || len(args) < 2 {
			t.Fatal("invalid example", args, err)
		}
		key := strings.Join(args, "\x00")
		if vectors[key] {
			t.Fatal("duplicate example", args)
		}
		vectors[key] = true
		a := newApp(client, nil, io.Discard, io.Discard)
		cmd, _, err := a.root.Find(args)
		if err != nil || cmd.CommandPath() != "botzone "+strings.Join(args[:2], " ") {
			t.Fatal(args, err)
		}
		called := false
		cmd.RunE = func(*cobra.Command, []string) error {
			called = true
			return nil
		}
		a.root.SetArgs(args)
		if err = a.root.ExecuteContext(client.Ctx); err != nil || !called {
			t.Fatal(args, err)
		}
		seen[cmd.CommandPath()] = true
		if enabled(cmd, "reconcile") {
			recovery[cmd.CommandPath()] = true
		}
	}
	if err := scan.Err(); err != nil {
		t.Fatal(err)
	}
	if len(vectors) != 90 || len(seen) != 45 {
		t.Fatalf("got %d examples for %d commands, want 90 for 45", len(vectors), len(seen))
	}
	for _, command := range []string{
		"bot create", "bot publish", "bot repair", "bot edit", "bot delete",
		"ladder challenge", "ladder join", "ladder leave",
	} {
		if !recovery["botzone "+command] {
			t.Fatal("missing --reconcile example for", command)
		}
	}
	a := newApp(client, nil, io.Discard, io.Discard)
	for _, group := range a.root.Commands() {
		for _, cmd := range group.Commands() {
			// Installing the guide is local and was never a platform action.
			if cmd.CommandPath() != "botzone skill install" && !seen[cmd.CommandPath()] {
				t.Fatal(cmd.CommandPath())
			}
			var out bytes.Buffer
			cmd.SetOut(&out)
			if err := cmd.Help(); err != nil || !strings.Contains(out.String(), cmd.CommandPath()) ||
				strings.IndexFunc(out.String(), func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0 {
				t.Fatal(cmd.CommandPath(), err)
			}
		}
	}
}

// TestChallengeHelp checks that only recovery omits the opponent argument.
func TestChallengeHelp(t *testing.T) {
	n, out, err := execute(t, "ladder", "challenge", "--help")
	if n != 0 || err != "" || !strings.Contains(out, "challenge BOT_ID TARGET") ||
		!strings.Contains(out, "challenge BOT_ID --reconcile") || strings.Contains(out, "[TARGET]") {
		t.Fatal(n, out, err)
	}
}

// TestInvalidCommandsStayOffline checks exit codes before any HTTP request.
func TestInvalidCommandsStayOffline(t *testing.T) {
	id := strings.Repeat("a", 24)
	for _, tc := range []struct {
		command string
		exit    int
	}{
		// Preserve the distinction between validation failures and CLI usage errors.
		{"skill install", 2},
		{"skill install --project=", 2},
		{"skill install --project . --project .", 2},
		{"bot edit ID persistent typo", 1},
		{"bot check Ataxx Demo rs", 1},
		{"bot source ID latest --private", 1},
		{"bot delete ID xxx", 2},
		{"ladder challenge ID highest --wait 120", 1},
		{"ladder challenge ID highest --apply ID --wait 301", 1},
		{"ladder challenge ID --reconcile --wait 301", 1},
		{"ladder challenge ID", 2},
		{"ladder challenge ID ID", 2},
		{"ladder challenge ID highest --reconcile", 2},
		{"ladder challenge ID --apply ID --reconcile", 2},
		{"ladder challenge ID --reconcile --wait 0", 2},
		{"ladder board Demo 5", 2},
		{"localai play Demo demo.exe simple me me", 2},
		{"localai key check ID", 2},
		{"localai key --invalid=sentinel", 2},
		{"localai key sentinel", 2},
		{"localai play Demo demo.exe json me ID --key sentinel", 2},
		{"matches list game", 2},
		{"storage delete test.txt --apply ID --apply ID", 2},
	} {
		t.Run(tc.command, func(t *testing.T) {
			args := strings.Fields(strings.ReplaceAll(tc.command, "ID", id))
			c := offlineClient(t)
			c.Cookie = "sid=offline"
			n, out, err := executeClient(c, args...)
			if n != tc.exit || err == "" || strings.Contains(out+err, "sentinel") {
				t.Fatal(n, out, err)
			}
			if tc.exit == 1 {
				var report map[string]any
				if out != "" || json.Unmarshal([]byte(err), &report) != nil ||
					report["error_code"] != "VALIDATION_FAILED" {
					t.Fatal(out, err)
				}
			}
		})
	}
}
