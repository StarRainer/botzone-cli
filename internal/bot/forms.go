// Package bot previews, submits and reconciles changes to a user's Bots.
package bot

import (
	"maps"
	"net/url"
	"regexp"
	"slices"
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
	for _, bot := range bots {
		if bot["game_id"] == gameID && fold.String(bot.String("name")) == fold.String(name) {
			matches = append(matches, bot.String("bot_id"))
		}
	}
	return matches
}

type gameOption struct {
	id     string
	simple bool
}

type controls struct {
	fields             map[string]bool
	disabled           map[string]bool
	compilers          map[string]bool
	removable          map[string]bool
	toggles            map[string]bz.Attrs
	edit               map[string]bz.Attrs
	games              map[string][]gameOption
	hasGames, unclosed bool
	listed             []string
}

var required = []string{
	"id",
	"name",
	"game",
	"source",
	"code",
	"description",
	"extension",
	"simpleio",
	"enable_keep_running",
	"opensource",
}

var compilerRE = regexp.MustCompile(`^[A-Za-z0-9_+-]{1,16}$`)

// parseControls reads creation and edit controls separately so one form cannot supply
// a missing field on the other. It also records which Bots have a removal control.
func parseControls(src string) (controls, error) {
	f := controls{
		fields:    map[string]bool{},
		disabled:  map[string]bool{},
		compilers: map[string]bool{},
		removable: map[string]bool{},
		toggles:   map[string]bz.Attrs{},
		edit:      map[string]bz.Attrs{},
		games:     map[string][]gameOption{},
	}
	type listItem struct {
		ids     []string
		buttons []bool
	}
	var items []listItem
	var form, selected string
	var option gameOption
	var err error
	bz.FormTokens(src, func(tag string, attrs bz.Attrs, text string) {
		if err != nil {
			return
		}
		name := attrs["name"]
		switch tag {
		case "form":
			form = attrs["id"]
		case "/form":
			form = ""
			selected = ""
			option = gameOption{}
		case "li":
			items = append(items, listItem{})
		case "/li":
			if len(items) > 0 {
				last := items[len(items)-1]
				items = items[:len(items)-1]
				if len(last.ids) == 1 && slices.Equal(last.buttons, []bool{true}) {
					f.removable[last.ids[0]] = true
				}
			}
		case "a":
			if id := attrs["data-botid"]; id != "" {
				f.listed = append(f.listed, id)
				if len(items) > 0 {
					last := &items[len(items)-1]
					last.ids = append(last.ids, id)
				}
			}
			if len(items) > 0 && name == "btnRemoveBot" {
				last := &items[len(items)-1]
				last.buttons = append(last.buttons, !attrs.Has("disabled") && attrs["aria-disabled"] != "true" && !attrs.Class("disabled"))
			}
		}
		if attrs["id"] == "games" {
			f.hasGames = true
		}
		if form == "frmModifyBot" && (tag == "input" || tag == "textarea") && name != "" {
			if f.edit[name] != nil {
				err = bz.Invalid("Duplicate field on the edit form.")
				return
			}
			attrs["tag"] = tag
			f.edit[name] = attrs
		}
		if form != "frmCreateBot" {
			return
		}
		if tag == "input" || tag == "textarea" || tag == "select" {
			f.fields[name] = true
			if _, isSwitch := bz.Switches[name]; isSwitch {
				if f.toggles[name] != nil || tag != "input" {
					err = bz.Invalid("Unexpected checkbox controls on the creation form.")
					return
				}
				f.toggles[name] = attrs
			} else if slices.Contains(required, name) && attrs.Has("disabled") {
				f.disabled[name] = true
			}
		}
		switch tag {
		case "select":
			selected = name
		case "/select":
			selected = ""
		case "option":
			option = gameOption{}
			if !attrs.Has("disabled") {
				if selected == "game" && bz.ValidID(attrs["value"]) {
					option = gameOption{
						attrs["value"],
						attrs["data-enable-simpleio"] == "true",
					}
				}
				if selected == "extension" && compilerRE.MatchString(attrs["value"]) {
					f.compilers[attrs["value"]] = true
				}
			}
		case "/option":
			option = gameOption{}
		case "":
			if option.id != "" && strings.TrimSpace(text) != "" {
				name := cases.Fold().String(strings.TrimSpace(text))
				f.games[name] = append(f.games[name], option)
			}
		}
	})
	f.unclosed = len(items) > 0
	return f, err
}

// complete reports whether every required creation field was found.
// Callers check disabled fields separately because the rules differ by operation.
func (f controls) complete() bool {
	for _, k := range required {
		if !f.fields[k] {
			return false
		}
	}
	return true
}

// verifyList checks that the page structure and parsed Bot IDs agree with the account
// inventory before a missing row can count as evidence of deletion.
func (f controls) verifyList(bots []bz.Object) error {
	ids := []string{}
	for _, b := range bots {
		ids = append(ids, b.String("bot_id"))
	}
	slices.Sort(ids)
	slices.Sort(f.listed)
	if !f.hasGames || f.edit["botid"] == nil || f.unclosed || !slices.Equal(ids, f.listed) {
		return bz.Invalid("Could not verify that your Bot list is complete. Do not infer deletion status.")
	}
	return nil
}

// verifyEdit checks the edit form and, when simple I/O is requested, requires a
// single game entry that explicitly supports it.
func (f controls) verifyEdit(gameID string, simple bool) error {
	for _, k := range []string{
		"botid",
		"description",
		"simpleio",
		"opensource",
		"enable_keep_running",
	} {
		a := f.edit[k]
		if a == nil || k != "simpleio" && a.Has("disabled") {
			return bz.Invalid("The edit form is incomplete or disabled.")
		}
		if _, ok := bz.Switches[k]; ok && (a["tag"] != "input" || bz.VerifySwitch(k, a) != nil) {
			return bz.Invalid("Invalid edit checkbox.")
		}
	}
	if simple {
		var support []bool
		for _, rows := range f.games {
			for _, v := range rows {
				if v.id == gameID {
					support = append(support, v.simple)
				}
			}
		}
		if !slices.Equal(support, []bool{true}) {
			return bz.Invalid("Could not verify that this game supports simple I/O.")
		}
	}
	return nil
}

// checks compares a creation request with the available games, compilers and Bot
// names. A nil check marks a condition that could not yet be evaluated.
func (f controls) checks(bots []bz.Object, request Request) bz.Object {
	rows := f.games[cases.Fold().String(strings.TrimSpace(request.Game))]
	name := strings.TrimSpace(request.Name)
	var gameID string
	var simple, available, language, protocol any
	conflicts := []string{}
	if len(rows) == 1 {
		gameID = rows[0].id
		simple = rows[0].simple
		conflicts = matching(bots, gameID, name)
		available = len(conflicts) == 0
	}
	valid := true
	controls := bz.Object{}
	for k, v := range bz.Switches {
		ok := bz.VerifySwitch(k, f.toggles[k]) == nil
		controls[v] = ok
		valid = valid && ok
	}
	desc := request.Game
	if request.Description != nil {
		desc = *request.Description
	}
	if request.Language != "" {
		language = f.compilers[request.Language]
	}
	if request.Protocol != "" {
		protocol = request.Protocol != "simple" || simple == true
	}
	nameLength := utf8.RuneCountInString(name)
	descriptionLength := utf8.RuneCountInString(strings.TrimSpace(desc))
	checks := bz.Object{
		"form":           f.complete() && len(f.disabled) == 0,
		"game":           gameID != "",
		"name_length":    nameLength >= 3 && nameLength <= 18,
		"name_available": available,
		"description":    descriptionLength >= 1 && descriptionLength <= 100,
		"switches":       valid,
		"language":       language,
		"protocol":       protocol,
	}
	compilers := slices.Sorted(maps.Keys(f.compilers))
	if compilers == nil {
		compilers = []string{}
	}
	return bz.Object{
		"game_id":            bz.OrNull(gameID),
		"language_ids":       compilers,
		"supports_simple_io": simple,
		"controls":           controls,
		"conflicts":          conflicts,
		"checks":             checks,
	}
}

// editForm encodes the entire approved settings snapshot because the edit endpoint
// receives all switches even when only one field changed.
func editForm(plan bz.Object) (url.Values, error) {
	settings := plan.Map("after")
	fields, err := bz.SwitchFields(settings)
	if err != nil {
		return nil, err
	}
	fields.Set("botid", plan.String("bot_id"))
	fields.Set("description", settings.String("description"))
	return fields, nil
}

// switched selects the three checkbox values reported with a verified release.
func switched(o bz.Object) bz.Object { return bz.Subset(o, "simple_io", "persistent", "open_source") }

// settings collects the editable switches and description so a change to one field
// can preserve the others.
func settings(o bz.Object) bz.Object {
	return bz.Subset(o, "simple_io", "persistent", "open_source", "description")
}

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
