package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/spf13/cobra"
)

// These vectors are the guide examples at CrystaSkills d0c8c48, with dummy
// IDs. Exercise Cobra's real routing, flags and arity without invoking handlers.
func TestOriginalExamples(t *testing.T) {
	file, e := os.Open("testdata/commands.jsonl")
	if e != nil {
		t.Fatal(e)
	}
	defer file.Close()
	ctx := context.Background()
	scan := bufio.NewScanner(file)
	seen := map[string]bool{}
	for scan.Scan() {
		var args []string
		if e = json.Unmarshal(scan.Bytes(), &args); e != nil {
			t.Fatal(e)
		}
		a := newApp(bz.NewClient(ctx), nil, io.Discard, io.Discard)
		cmd, _, e := a.root.Find(args)
		if e != nil || cmd.CommandPath() != "botzone "+strings.Join(args[:2], " ") {
			t.Fatal(args, e)
		}
		called := false
		cmd.RunE = func(c *cobra.Command, _ []string) error { called = true; return nil }
		a.root.SetArgs(args)
		if e = a.root.ExecuteContext(ctx); e != nil || !called {
			t.Fatal(args, e)
		}
		seen[cmd.CommandPath()] = true
	}
	if e := scan.Err(); e != nil {
		t.Fatal(e)
	}
	if len(seen) != 45 {
		t.Fatal("missing command examples", len(seen))
	}
	a := newApp(bz.NewClient(ctx), nil, io.Discard, io.Discard)
	for _, group := range a.root.Commands() {
		for _, cmd := range group.Commands() {
			if !seen[cmd.CommandPath()] {
				t.Fatal(cmd.CommandPath())
			}
			var out bytes.Buffer
			cmd.SetOut(&out)
			if e := cmd.Help(); e != nil || !strings.Contains(out.String(), cmd.CommandPath()) || strings.IndexFunc(out.String(), func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0 {
				t.Fatal(cmd.CommandPath(), e)
			}
		}
	}
}

type noNetwork struct{ t *testing.T }

func (n noNetwork) RoundTrip(*http.Request) (*http.Response, error) {
	n.t.Fatal("unexpected request")
	return nil, nil
}
func TestInvalidCommandsStayOffline(t *testing.T) {
	id := strings.Repeat("a", 24)
	for _, s := range []string{"bot edit ID persistent typo", "bot check Ataxx Demo rs", "bot source ID latest --private", "bot delete ID xxx", "ladder challenge ID highest --wait 120", "ladder board Demo 5", "localai play Demo demo.exe simple me me", "localai key check ID", "localai key --invalid=sentinel", "localai key sentinel", "localai play Demo demo.exe json me ID --key sentinel", "matches list game", "storage delete test.txt --apply ID --apply ID"} {
		args := strings.Fields(strings.ReplaceAll(s, "ID", id))
		ctx := context.Background()
		c := bz.NewClient(ctx)
		c.Home = filepath.Join(t.TempDir(), "offline")
		c.Cookie = "sid=offline"
		c.HTTP.Transport = noNetwork{t}
		var out bytes.Buffer
		a := newApp(c, nil, &out, &out)
		if n := a.run(ctx, args); n == 0 || strings.Contains(out.String(), "sentinel") {
			t.Fatal(s, n, out.String())
		}
	}
}
