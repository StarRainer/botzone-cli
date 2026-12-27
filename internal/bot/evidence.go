package bot

import (
	"github.com/StarRainer/botzone-cli/internal/bot/query"
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

// receiptConflict returns the error code and warning for a conflicting write receipt.
// Unexpected public access takes priority over a target mismatch.
func receiptConflict(state bz.Object) (string, string) {
	if bz.Truth(state["visibility_conflict"]) {
		return "VISIBILITY_CONFLICT", "The receipt shows public source code. Verify visibility immediately."
	}
	if bz.Truth(state["receipt_conflict"]) {
		return "TARGET_CONFLICT", "The platform receipt conflicts with the target. Check it manually."
	}
	return "", ""
}

// checkVisibility flags a public listing or detail page when the approved plan
// required private source.
func checkVisibility(row bz.Object, private bool) error {
	if private && row["open_source"] == true {
		return bz.Uncertain(
			"The plan requires private source, but the list or details show public access. Verify visibility immediately.",
			bz.Object{
				"error_code":        "VISIBILITY_CONFLICT",
				"status":            "conflict",
				"bot_id":            row["bot_id"],
				"settings_verified": false,
				"differences":       bz.Object{"open_source": bz.Object{"expected": false, "actual": true}},
			},
		)
	}
	return nil
}

// releaseMismatch describes evidence that cannot confirm the original plan.
// The verification handler records the mismatch once, before formatting output.
type releaseMismatch struct {
	code, message, status string
}

// Error returns the explanation without exposing raw evidence.
func (m *releaseMismatch) Error() string { return m.message }

// collectAndRecordEvidence checks the listing, version history and source digest.
// Save the observed identity before downloading so an interrupted verification
// cannot silently switch to another Bot on the next attempt.
func collectAndRecordEvidence(client *bz.Client, target botTarget) (bz.Object, error) {
	state := target.state
	plan := state.Map("plan")
	if code, msg := receiptConflict(state); code != "" {
		return nil, &releaseMismatch{code, msg, "conflict"}
	}
	if target.html == "" {
		src, _, err := client.Listing(target.accountID)
		if err != nil {
			return nil, err
		}
		target.html = src
	}
	bots, err := query.Inventory(target.html)
	if err != nil {
		return nil, err
	}
	matches := matching(bots, plan.String("game_id"), plan.String("name"))
	if len(matches) == 0 {
		return nil, &releaseMismatch{"WRITE_UNKNOWN", "The target does not yet appear in your Bot list", "pending"}
	}
	id := matches[0]
	for _, v := range []any{plan["bot_id"], state["response_id"], state["observed_id"]} {
		if len(matches) != 1 || v != nil && v != id {
			return nil, &releaseMismatch{"TARGET_CONFLICT", "Could not identify a unique submission target", "conflict"}
		}
	}
	row, err := query.SingleBot(bots, id)
	if err != nil {
		return nil, err
	}
	if err = checkVisibility(row, plan["open_source"] == false); err != nil {
		return nil, err
	}
	live, history, err := query.PublicWithHistory(client, id)
	if err != nil {
		return nil, err
	}
	if err = verifyReleaseIdentity(state, live, history, target.accountID, id); err != nil {
		return nil, err
	}
	state.With(bz.Object{
		"observed_id": id,
		"version_id":  live["version_id"],
		"created":     true,
	})
	if err = opstate.Persist(target.path, state); err != nil {
		return nil, err
	}
	diff := bz.Differences(settings(plan), live)
	delete(state, "previous_differences")
	state.With(bz.Object{
		"differences":       diff,
		"settings_verified": len(diff) == 0,
	})
	for _, k := range []string{
		"version",
		"name",
		"description",
		"simple_io",
		"persistent",
		"open_source",
	} {
		if row[k] != live[k] {
			state["settings_verified"] = false
			return nil, &releaseMismatch{"LISTING_MISMATCH", "The Bot list and details disagree. Could not verify the settings", "pending"}
		}
	}
	if err = query.CheckListing(bots, live); err != nil {
		return nil, err
	}
	_, evidence, err := query.DownloadOwnedSource(client, live)
	if err != nil {
		return nil, err
	}
	state["source_verified"] = evidence["sha256"] == plan["sha256"]
	if state["source_verified"] != true {
		return nil, &releaseMismatch{"SOURCE_MISMATCH", "The remote source digest differs from the submitted digest", "conflict"}
	}
	return live, nil
}

// verifyReleaseIdentity matches the public version to the approved program,
// the original base version and any version already seen in a receipt.
func verifyReleaseIdentity(state, live bz.Object, history query.VersionHistory, accountID, id string) error {
	plan := state.Map("plan")
	if live["author_id"] != accountID || live["bot_id"] != id {
		return &releaseMismatch{"TARGET_CONFLICT", "The Bot or its owner does not match", "conflict"}
	}
	if err := checkVisibility(live, plan["open_source"] == false); err != nil {
		return err
	}
	if live["name"] != plan["name"] ||
		live["game_id"] != plan["game_id"] ||
		live.Int("version") != plan.Int("expected_version") ||
		live["latest_extension"] != plan["language"] {
		return &releaseMismatch{"TARGET_CONFLICT", "The account, game, name, language or version does not match", "conflict"}
	}
	base, version := plan["base_version_id"], live["version_id"]
	if base != nil && history.PreviousID() != base ||
		version == base ||
		state["version_id"] != nil && state["version_id"] != version {
		return &releaseMismatch{"TARGET_CONFLICT", "The original or new version ID has changed", "conflict"}
	}
	return nil
}
