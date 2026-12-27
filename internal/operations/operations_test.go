package operations

import (
	"path/filepath"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
	"github.com/StarRainer/botzone-cli/internal/state"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// TestPendingCreationReservesNameAndObservedID checks conflicts by game and name or
// by observed Bot ID, while allowing recovery of the original operation.
func TestPendingCreationReservesNameAndObservedID(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, state.CreationKey("Amazons", "Demo")+".json")
	plan := bz.Object{
		"account_id":       testsite.Account,
		"action":           "create",
		"game":             "Amazons",
		"game_id":          testsite.Game,
		"name":             "Demo",
		"bot_id":           nil,
		"expected_version": 0,
		"base_version_id":  nil,
		"language":         "rs",
		"description":      "example",
		"simple_io":        false,
		"persistent":       false,
		"open_source":      false,
	}.With(fileio.Metadata([]byte("example")))
	details := bz.Object{"operation_id": "release-" + testsite.Other, "observed_id": testsite.Bot}
	if _, err := state.SavePending(path, plan, details); err != nil {
		t.Fatal(err)
	}

	for _, target := range []struct{ botID, gameID, name string }{
		{"", testsite.Game, " dEMo "},
		{testsite.Bot, "", ""},
	} {
		err := EnsureAvailable(dir, testsite.Account, target.botID, target.gameID, target.name, "")
		if bz.ErrorCode(err) != "PENDING_OPERATION" {
			t.Fatalf("expected a conflict for %+v, got %v", target, err)
		}
	}
	if err := EnsureAvailable(dir, testsite.Account, "", testsite.Other, "Demo", ""); err != nil {
		t.Fatalf("same name in another game: %v", err)
	}
	if err := EnsureAvailable(dir, testsite.Account, testsite.Bot, testsite.Game, "Demo", path); err != nil {
		t.Fatalf("reconciling the original record: %v", err)
	}
}

// TestChallengeReceiptBelongsToOneRequest checks that a verified match cannot serve
// as the receipt for another challenge.
func TestChallengeReceiptBelongsToOneRequest(t *testing.T) {
	dir := t.TempDir()
	appendEvent := func(event string, fields bz.Object) {
		t.Helper()
		if _, err := AppendEvent(dir, event, fields); err != nil {
			t.Fatal(err)
		}
	}

	request := bz.Object{"request_id": "first", "before": []string{}}
	appendEvent("sending", request)
	request["match_id"] = testsite.Match
	appendEvent("submitted", request)
	request["finished"] = true
	request["ranked_confirmed"] = true
	appendEvent("verified", request)
	latest, err := Records(dir)
	if err != nil || latest["first"]["event"] != "verified" {
		t.Fatalf("expected a verified challenge, got %v, %v", latest, err)
	}

	second := bz.Object{"request_id": "second", "before": []string{}}
	appendEvent("sending", second)
	second["match_id"] = testsite.Match
	appendEvent("submitted", second)
	if _, err := Records(dir); bz.ErrorCode(err) != "INVALID_PENDING" {
		t.Fatalf("accepted a match ID shared by two requests: %v", err)
	}
}

// TestVersionHistories checks the three supported receipt shapes against the
// stricter ID list stored with a pending Bot change.
func TestVersionHistories(t *testing.T) {
	settings := bz.Object{"simple_io": true, "persistent": false, "open_source": false}
	plan := bz.Object{
		"action": "delete", "bot_id": testsite.Bot, "version_count": 2,
		"version_id": testsite.Version, "settings": settings,
		"version_ids": []any{testsite.Other, testsite.Version},
	}
	if !validBotChange(plan) {
		t.Fatal("rejected a complete journal")
	}
	for _, row := range []any{testsite.Version, bz.Object{"_id": testsite.Version}, bz.Object{"_id": testsite.Version, "ver": 1}} {
		bot := bz.Object{"_id": testsite.Bot, "versions": []any{testsite.Other, row}}
		if Receipt(bz.Object{"bot": bot}, plan)["receipt_conflict"] == true {
			t.Fatalf("rejected version %v", row)
		}
	}
	for _, ids := range [][]any{
		{testsite.Bot, testsite.Version},
		{testsite.Version, testsite.Version},
		{testsite.Version, testsite.Other},
	} {
		if validBotChange(plan.Clone().With(bz.Object{"version_ids": ids})) {
			t.Fatal("accepted invalid journal", ids)
		}
		bot := bz.Object{"_id": testsite.Bot, "versions": ids}
		if Receipt(bz.Object{"bot": bot}, plan.Without("version_ids"))["receipt_conflict"] != true {
			t.Fatal("accepted invalid receipt", ids)
		}
	}
	create := bz.Object{"action": "create", "bot_id": nil, "expected_version": 0}
	bot := bz.Object{"_id": testsite.Bot, "versions": []any{testsite.Bot}}
	if Receipt(bz.Object{"bot": bot}, create)["receipt_conflict"] != true {
		t.Fatal("creation reused a Bot ID as its first version")
	}
}
