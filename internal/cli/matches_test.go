package cli

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// TestPublicReplayWalkthrough saves a finished match and checks its players and log.
func TestPublicReplayWalkthrough(t *testing.T) {
	t.Chdir(t.TempDir())
	client := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.Header.Get("Cookie") != "" {
			t.Fatal("expected a public GET without credentials")
		}
		switch r.URL.Path {
		case "/games":
			return testsite.Response(200, testsite.GameTable), nil
		case "/globalmatchlist":
			if r.URL.Query().Get("startid") == "" && r.URL.Query().Get("game") != testsite.Game {
				t.Fatal("missing Amazons filter")
			}
			return testsite.Response(200, testsite.MatchHTML(testsite.Match)), nil
		case "/match/" + testsite.Match:
			return testsite.Response(200, testsite.ReplayHTML(testsite.Match)), nil
		default:
			t.Fatalf("unexpected public request to %s", r.URL.Path)
			return nil, nil
		}
	})
	client.Cookie = ""

	list := commandResult(t, client, 0, "matches", "list", "game", "Amazons", "5")
	var matchID string
	for _, entry := range list.List("matches") {
		if row, ok := entry.(map[string]any); ok && row["status"] == "finished" {
			matchID, _ = row["match_id"].(string)
			break
		}
	}
	if list.Int("requested") != 5 || matchID != testsite.Match {
		t.Fatal(list)
	}

	result := commandResult(t, client, 0, "matches", "download", "./replays", matchID)
	if result.Int("downloaded") != 1 || len(result.List("pending_ids")) != 0 {
		t.Fatal(result)
	}
	data, err := os.ReadFile(filepath.Join("replays", matchID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var replay bz.Object
	if err := json.Unmarshal(data, &replay); err != nil {
		t.Fatal(err)
	}
	if replay["match_id"] != matchID || len(replay.List("players")) != 2 || len(replay.List("log")) != 2 {
		t.Fatal(replay)
	}
}

// TestMatchesUsage checks that usage errors agree on stdout and stderr.
func TestMatchesUsage(t *testing.T) {
	bot := strings.Repeat("a", 24)
	for _, args := range []string{
		"stats",
		"report --ids " + bot,
		"replay " + bot,
		"detail ../file",
		"list bot name",
		"list bot " + bot + " -1",
		"list bot " + bot + " --version -1",
		"list bot " + bot + " --version 0 --version 1",
		"list game A --version 1",
		"list --before bad",
		"list --before " + bot + " --before " + bot,
		"list --pages 1",
		"list game",
		"list bot",
		"list 5",
		"list --version 1",
		"download .",
		"download . " + bot + " ../bad",
	} {
		code, out, stderr := execute(t, append([]string{"matches"}, strings.Fields(args)...)...)
		var obj map[string]string
		if code != 2 || json.Unmarshal([]byte(out), &obj) != nil ||
			obj["error"] == "" || strings.TrimSpace(stderr) != "botzone: "+obj["error"] {
			t.Fatal(args, code, out, stderr)
		}
	}
}
