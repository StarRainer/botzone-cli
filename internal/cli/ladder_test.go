package cli

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// TestJoinRequiresApproval runs the real command handlers. A lost response must
// lead to verification of the approved join, never a second membership toggle.
func TestJoinRequiresApproval(t *testing.T) {
	site, client := testsite.RankSite(t)
	args := []string{"ladder", "join", testsite.Bot}
	preview := commandResult(t, client, 0, args...)
	if preview["score_reset_risk"] != true {
		t.Fatal("preview omitted score risk", preview)
	}

	apply := append(args, "--apply", testsite.Account)
	refused := commandResult(t, client, 1, apply...)
	if refused["error_code"] != "VALIDATION_FAILED" || len(site.Posts) != 0 {
		t.Fatal("join requires explicit score approval", refused, site.Posts)
	}

	commandResult(t, client, 0, args...)
	site.Lost["/mybots/rankbot"] = true
	failure := commandResult(t, client, 1, append(apply, "--accept-score-reset")...)
	if failure["status"] != "pending" || !site.Ranked {
		t.Fatal("missing pending join", failure)
	}
	result := recoverWrite(t, client, failure)
	if result["reconciled"] != true || !slices.Equal(site.Posts, []string{"/mybots/rankbot"}) {
		t.Fatal(result, site.Posts)
	}
}

// TestLegacyLadderRecovery fixes both the directory order and the on-disk
// schema independently of the current writers. Only file protection is shared.
func TestLegacyLadderRecovery(t *testing.T) {
	site, client := testsite.RankSite(t)
	site.Ranked = true
	const legacy = `{
		"format": "botzone-v1",
		"pending": true,
		"plan": {
			"account_id": "aaaaaaaaaaaaaaaaaaaaaaaa",
			"action": "join",
			"bot_id": "cccccccccccccccccccccccc",
			"version_id": "dddddddddddddddddddddddd",
			"game_id": "bbbbbbbbbbbbbbbbbbbbbbbb",
			"version": 0, "name": "Demo", "game": "Amazons",
			"ranked": false, "ranked_version_id": null,
			"simple_io": false, "persistent": false, "open_source": false
		}
	}`
	dir := filepath.Join(client.Home, "ladder", testsite.Account)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "switch.json")
	if err := bz.SaveProtected(path, []byte(legacy)); err != nil {
		t.Fatal(err)
	}
	pending := commandResult(t, client, 0, "bot", "pending").Objects("operations")
	if len(pending) != 1 || pending[0]["action"] != "join" || pending[0]["bot_id"] != testsite.Bot {
		t.Fatal("lost pending ladder operation", pending)
	}
	blocked := commandResult(t, client, 1, "bot", "delete", testsite.Bot)
	if blocked["error_code"] != "PENDING_OPERATION" {
		t.Fatal("expected the legacy record to block deletion", blocked)
	}
	result := commandResult(t, client, 0, "ladder", "join", testsite.Bot, "--reconcile")
	if _, err := os.Stat(path); !os.IsNotExist(err) || result["reconciled"] != true || len(site.Posts) != 0 {
		t.Fatal("reconciliation did not clear only the legacy record", err, result, site.Posts)
	}
}
