package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMatchesUsage(t *testing.T) {
	bot := strings.Repeat("a", 24)
	for _, s := range []string{"stats", "report --ids " + bot, "replay " + bot, "detail ../file", "list bot name", "list bot " + bot + " -1", "list bot " + bot + " --version -1", "list bot " + bot + " --version 0 --version 1", "list game A --version 1", "list --before bad", "list --before " + bot + " --before " + bot, "list --pages 1", "list game", "list bot", "list --version 1", "download .", "download . " + bot + " ../bad"} {
		n, out, err := execute(t, append([]string{"matches"}, strings.Fields(s)...)...)
		var obj map[string]string
		if n != 2 || json.Unmarshal([]byte(out), &obj) != nil || obj["error"] == "" || strings.TrimSpace(err) != "botzone: "+obj["error"] {
			t.Fatal(s, n, out, err)
		}
	}
}
