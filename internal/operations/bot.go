// Package operations checks local write records shared by Bot and ladder commands.
package operations

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/text/cases"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

// SettingKeys maps editable CLI fields to the settings stored in a plan.
var SettingKeys = map[string]string{
	"description": "description",
	"protocol":    "simple_io",
	"visibility":  "open_source",
	"persistent":  "persistent",
}

// OperationID identifies a locally recorded release, not a remote Bot.
var OperationID = regexp.MustCompile(`^release-[a-f0-9]{24}$`)

// LoadBot verifies the record against both the account and the filename before
// allowing another command to use it for conflict detection or recovery.
func LoadBot(path, accountID string) (bz.Object, error) {
	record, err := opstate.LoadState(path, accountID, true)
	if err != nil || record == nil {
		return record, err
	}
	plan := record.Map("plan")
	if !bz.ValidID(plan.String("game_id")) || plan.String("name") == "" {
		return nil, opstate.InvalidPending()
	}
	if record["repair_status"] != nil {
		statuses := []string{"sending", "submitted", "rejected"}
		if !slices.Contains(statuses, record.String("repair_status")) {
			return nil, opstate.InvalidPending()
		}
	}
	for _, key := range []string{"response_id", "observed_id"} {
		if record[key] != nil && !bz.ValidID(record.String(key)) {
			return nil, opstate.InvalidPending()
		}
	}

	stem := strings.TrimSuffix(filepath.Base(path), ".json")
	if !matchesBotFilename(plan, stem) {
		return nil, opstate.InvalidPending()
	}
	switch plan.String("action") {
	case "create", "publish":
		if !validRelease(plan, record.String("operation_id")) {
			return nil, opstate.InvalidPending()
		}
	case "edit", "delete":
		if !validBotChange(plan) {
			return nil, opstate.InvalidPending()
		}
	default:
		return nil, opstate.InvalidPending()
	}
	return record, nil
}

// matchesBotFilename checks that the journal name identifies the Bot by ID, or by
// game and name for a creation that has no ID yet.
func matchesBotFilename(plan bz.Object, stem string) bool {
	if plan["action"] != "create" {
		return bz.ValidID(plan.String("bot_id")) && plan["bot_id"] == stem
	}
	// A new Bot has no server ID yet. Its record uses the game and Bot name
	// and must explicitly store a null bot_id.
	botID, present := plan["bot_id"]
	game := plan.String("game")
	return present && botID == nil && game != "" && opstate.CreationKey(game, plan.String("name")) == stem
}

// hasV1Settings checks the three switches recorded by botzone-v1, independent
// of any new checkboxes added to the live website.
func hasV1Settings(settings bz.Object) bool {
	for _, name := range []string{"simple_io", "persistent", "open_source"} {
		if _, ok := settings[name].(bool); !ok {
			return false
		}
	}
	return true
}

// validRelease checks that a create or publish record has a source digest, settings
// and operation ID, with a base version only for publication.
func validRelease(plan bz.Object, operationID string) bool {
	if !hasV1Settings(plan) || !fileio.HasDigest(plan) || !OperationID.MatchString(operationID) {
		return false
	}
	if plan.String("language") == "" || plan.String("description") == "" {
		return false
	}

	version, validVersion := bz.Number(plan["expected_version"])
	baseID, hasBase := plan["base_version_id"]
	if !validVersion || !hasBase {
		return false
	}
	if plan["action"] == "create" {
		return baseID == nil && version == 0
	}
	return bz.ValidID(plan.String("base_version_id")) && version > 0
}

// validBotChange checks the recorded version history and settings before recovery. An
// edit must also identify the field and resulting settings.
func validBotChange(plan bz.Object) bool {
	items := plan.List("version_ids")
	if len(items) == 0 || len(items) != plan.Int("version_count") || !hasV1Settings(plan.Map("settings")) {
		return false
	}
	ids := make([]string, len(items))
	for i, value := range items {
		ids[i], _ = value.(string)
	}
	if !bz.ValidVersionIDs(plan.String("bot_id"), ids) || ids[len(ids)-1] != plan.String("version_id") {
		return false
	}
	if plan["action"] == "edit" {
		return hasV1Settings(plan.Map("after")) && SettingKeys[plan.String("field")] != ""
	}
	return true
}

// BotRecord pairs a validated pending operation with its account-local file.
type BotRecord struct {
	Path  string
	State bz.Object
}

// PendingBots loads all pending Bot operations for the account. An unreadable or
// invalid record blocks the entire listing.
func PendingBots(dir, accountID string) ([]BotRecord, error) {
	paths, err := opstate.JournalPaths(dir)
	if err != nil {
		return nil, err
	}
	var records []BotRecord
	for _, path := range paths {
		record, err := LoadBot(path, accountID)
		if err != nil {
			return nil, err
		}
		if record != nil {
			records = append(records, BotRecord{Path: path, State: record})
		}
	}
	return records, nil
}

// EnsureAvailable excludes the record being reconciled. A pending creation
// can reserve a name before the Bot ID appears in a response or listing.
func EnsureAvailable(dir, accountID, botID, gameID, name, originalPath string) error {
	records, err := PendingBots(dir, accountID)
	if err != nil {
		return err
	}
	fold := cases.Fold()
	targetName := fold.String(strings.TrimSpace(name))
	for _, record := range records {
		if record.Path == originalPath {
			continue
		}
		plan := record.State.Map("plan")
		sameID := botID != "" && (plan["bot_id"] == botID ||
			record.State["response_id"] == botID || record.State["observed_id"] == botID)
		sameName := gameID != "" && plan["game_id"] == gameID && name != "" &&
			fold.String(strings.TrimSpace(plan.String("name"))) == targetName
		if sameID || sameName {
			return bz.Uncertain(
				"This Bot has a pending operation. Check botzone bot pending and use the original command with --reconcile.",
				bz.Object{
					"error_code":   "PENDING_OPERATION",
					"phase":        "preflight",
					"next_command": []string{"botzone", "bot", "pending"},
				},
			)
		}
	}
	return nil
}

// CheckTarget checks for unresolved Bot and ladder operations before a write. A
// supplied Bot ID can identify a newly created Bot during recovery.
func CheckTarget(client *bz.Client, dir string, plan bz.Object, originalPath, botID string) error {
	if botID == "" {
		botID = plan.String("bot_id")
	}
	accountID := plan.String("account_id")
	if err := EnsureAvailable(dir, accountID, botID, plan.String("game_id"), plan.String("name"), originalPath); err != nil {
		return err
	}
	return CheckLadder(client, accountID, botID)
}
