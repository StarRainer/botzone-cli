package cli

import (
	"encoding/csv"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"strings"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/skills"
)

// TestSkillExamples checks commands from the shipped guide without invoking handlers.
func TestSkillExamples(t *testing.T) {
	guide := skills.Botzone()
	refs, err := fs.Glob(guide, "references/*.md")
	if err != nil {
		t.Fatal(err)
	}
	client := offlineClient(t)
	seen := map[string]bool{}
	// In prose, bare command names may refer to operations that require arguments.
	inline := regexp.MustCompile("`(botzone [a-z]+ [a-z]+ [^`]+)`")
	legacy := regexp.MustCompile(`botzone/scripts/|\b(auth|bot|game|ladder|localai|matches|profile|storage)\.py\b`)
	for _, name := range append(refs, "SKILL.md") {
		data, err := fs.ReadFile(guide, name)
		if err != nil {
			t.Fatal(err)
		}
		if legacy.Match(data) {
			t.Errorf("%s refers to a retired script", name)
		}
		shell := false
		for i, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "```") {
				shell = line == "```sh" || line == "```powershell"
				continue
			}
			where := fmt.Sprintf("%s:%d", name, i+1)
			if shell && line != "" {
				seen[checkSkillExample(t, client, where, line, true)] = true
				continue
			}
			for _, match := range inline.FindAllStringSubmatch(line, -1) {
				checkSkillExample(t, client, where, match[1], false)
			}
		}
	}
	for _, group := range newApp(client, nil, io.Discard, io.Discard).root.Commands() {
		for _, cmd := range group.Commands() {
			path := cmd.CommandPath()
			if path != "botzone skill install" && !seen[path] {
				t.Errorf("missing skill example for %s", path)
			}
			if cmd.Flags().Lookup("reconcile") != nil && !seen[path+" --reconcile"] {
				t.Errorf("missing recovery example for %s", path)
			}
		}
	}
}

// checkSkillExample parses the guide's space-separated arguments and double-quoted
// paths. Only prose may explain how to apply an explicitly approved change.
func checkSkillExample(t *testing.T, client *bz.Client, where, line string, standalone bool) string {
	t.Helper()
	root := newApp(client, nil, io.Discard, io.Discard).root
	r := csv.NewReader(strings.NewReader(line))
	r.Comma, r.TrimLeadingSpace = ' ', true
	args, err := r.Read()
	if err != nil || args[0] != root.Name() {
		t.Fatalf("%s: invalid botzone command", where)
	}
	cmd, rest, err := root.Find(args[1:])
	if err != nil || (cmd.HasSubCommands() && line != "botzone --help") {
		t.Fatalf("%s: unknown or incomplete command", where)
	}
	cmd.InitDefaultHelpFlag()
	if err := cmd.ParseFlags(rest); err != nil {
		t.Fatalf("%s: %v", where, err)
	}
	if standalone && (cmd.Flags().Changed("apply") || cmd.Flags().Changed("accept-score-reset")) {
		t.Fatalf("%s: example must stop at the preview", where)
	}
	if cmd.Flags().Changed("help") {
		return ""
	}
	if err := cmd.ValidateArgs(cmd.Flags().Args()); err != nil {
		t.Fatalf("%s: %v", where, err)
	}
	if enabled(cmd, "reconcile") {
		return cmd.CommandPath() + " --reconcile"
	}
	return cmd.CommandPath()
}
