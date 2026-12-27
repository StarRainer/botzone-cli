// Package bot previews, submits and reconciles changes to a user's Bots.
package bot

import (
	"strings"
	"unicode/utf8"

	"golang.org/x/text/cases"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	ops "github.com/StarRainer/botzone-cli/internal/operations"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

// Request carries the arguments for a Bot preview, submission or recovery.
// A nil Description preserves the existing or default description.
type Request struct {
	Action      string
	BotID       string
	Game        string
	Name        string
	Language    string
	Protocol    string
	Source      string
	OperationID string
	Field       string
	Value       string
	Description *string
	Public      bool
	Persistent  bool
	opstate.WriteOptions
}

var settingValues = map[string][2]string{
	"protocol":   {"json", "simple"},
	"visibility": {"private", "public"},
	"persistent": {"off", "on"},
}

// settingValue validates an edit argument and converts switch labels to the booleans
// stored in the preview. Descriptions retain their text after trimming.
func settingValue(field, text string) (any, error) {
	if field == "description" {
		v := strings.TrimSpace(text)
		if v == "" || utf8.RuneCountInString(v) > 100 || strings.ContainsRune(v, 0) {
			return nil, bz.Invalid("The description must be 1 to 100 characters long.")
		}
		return v, nil
	}
	opts, ok := settingValues[field]
	if !ok || text != opts[0] && text != opts[1] {
		return nil, bz.Invalid("Invalid Bot setting. Use on/off, simple/json or public/private.")
	}
	return text == opts[1], nil
}

// settingArgument converts a saved setting back to the CLI spelling needed to
// reconstruct an edit for reconciliation.
func settingArgument(field string, settings bz.Object) string {
	if field == "description" {
		return settings.String("description")
	}
	if settings[ops.SettingKeys[field]] == true {
		return settingValues[field][1]
	}
	return settingValues[field][0]
}

// matching returns the IDs of Bots in one game whose names match under Unicode case
// folding. Callers use all matches to detect ambiguity.
func matching(bots []bz.Object, gameID, name string) []string {
	matches := []string{}
	fold := cases.Fold()
	foldedName := fold.String(name)
	for _, bot := range bots {
		if bot["game_id"] == gameID && fold.String(bot.String("name")) == foldedName {
			matches = append(matches, bot.String("bot_id"))
		}
	}
	return matches
}

// switched selects the three checkbox values reported with a verified release.
func switched(o bz.Object) bz.Object { return bz.Subset(o, "simple_io", "persistent", "open_source") }

// settings collects the editable switches and description so a change to one field
// can preserve the others.
func settings(o bz.Object) bz.Object {
	return bz.Subset(o, "simple_io", "persistent", "open_source", "description")
}
