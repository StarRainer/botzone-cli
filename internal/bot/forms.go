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

type Request struct {
	Action, BotID, Game, Name, Language, Protocol, Source, OperationID, Field, Value string
	Description                                                                      *string
	Public, Persistent                                                               bool
	opstate.WriteOptions
}

var settingValues = map[string][2]string{"protocol": {"json", "simple"}, "visibility": {"private", "public"}, "persistent": {"off", "on"}}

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

func settingArgument(field string, settings bz.Object) string {
	if field == "description" {
		return settings.String("description")
	}
	if settings[ops.SettingKeys[field]] == true {
		return settingValues[field][1]
	}
	return settingValues[field][0]
}

func matching(bots []bz.Object, gid, name string) []string {
	matches := []string{}
	fold := cases.Fold()
	for _, v := range bots {
		if v["game_id"] == gid && fold.String(v.String("name")) == fold.String(name) {
			matches = append(matches, v.String("bot_id"))
		}
	}
	return matches
}

type gameOption struct {
	id     string
	simple bool
}

type controls struct {
	fields, disabled, compilers, removable map[string]bool
	toggles, edit                          map[string]bz.Attrs
	games                                  map[string][]gameOption
	hasGames, unclosed                     bool
	listed                                 []string
}

var required = []string{"id", "name", "game", "source", "code", "description", "extension", "simpleio", "enable_keep_running", "opensource"}

var compilerRE = regexp.MustCompile(`^[A-Za-z0-9_+-]{1,16}$`)

func parseControls(src string) (controls, error) {
	f := controls{fields: map[string]bool{}, disabled: map[string]bool{}, compilers: map[string]bool{}, removable: map[string]bool{}, toggles: map[string]bz.Attrs{}, edit: map[string]bz.Attrs{}, games: map[string][]gameOption{}}
	type listItem struct {
		ids     []string
		buttons []bool
	}
	var items []listItem
	var form, selected string
	var option gameOption
	var err error
	bz.FormTokens(src, func(tag string, a bz.Attrs, text string) {
		if err != nil {
			return
		}
		name := a["name"]
		switch tag {
		case "form":
			form = a["id"]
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
			if id := a["data-botid"]; id != "" {
				f.listed = append(f.listed, id)
				if len(items) > 0 {
					last := &items[len(items)-1]
					last.ids = append(last.ids, id)
				}
			}
			if len(items) > 0 && name == "btnRemoveBot" {
				last := &items[len(items)-1]
				last.buttons = append(last.buttons, !a.Has("disabled") && a["aria-disabled"] != "true" && !a.Class("disabled"))
			}
		}
		if a["id"] == "games" {
			f.hasGames = true
		}
		if form == "frmModifyBot" && (tag == "input" || tag == "textarea") && name != "" {
			if f.edit[name] != nil {
				err = bz.Invalid("Duplicate field on the edit form.")
				return
			}
			a["tag"] = tag
			f.edit[name] = a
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
				f.toggles[name] = a
			} else if slices.Contains(required, name) && a.Has("disabled") {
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
			if !a.Has("disabled") {
				if selected == "game" && bz.ValidID(a["value"]) {
					option = gameOption{a["value"], a["data-enable-simpleio"] == "true"}
				}
				if selected == "extension" && compilerRE.MatchString(a["value"]) {
					f.compilers[a["value"]] = true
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

func (f controls) complete() bool {
	for _, k := range required {
		if !f.fields[k] {
			return false
		}
	}
	return true
}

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

func (f controls) verifyEdit(gid string, simple bool) error {
	for _, k := range []string{"botid", "description", "simpleio", "opensource", "enable_keep_running"} {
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
				if v.id == gid {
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

func (f controls) checks(bots []bz.Object, q Request) bz.Object {
	rows := f.games[cases.Fold().String(strings.TrimSpace(q.Game))]
	name := strings.TrimSpace(q.Name)
	var gid string
	var simple, available, language, protocol any
	conflicts := []string{}
	if len(rows) == 1 {
		gid = rows[0].id
		simple = rows[0].simple
		conflicts = matching(bots, gid, name)
		available = len(conflicts) == 0
	}
	valid := true
	controls := bz.Object{}
	for k, v := range bz.Switches {
		ok := bz.VerifySwitch(k, f.toggles[k]) == nil
		controls[v] = ok
		valid = valid && ok
	}
	desc := q.Game
	if q.Description != nil {
		desc = *q.Description
	}
	if q.Language != "" {
		language = f.compilers[q.Language]
	}
	if q.Protocol != "" {
		protocol = q.Protocol != "simple" || simple == true
	}
	n := utf8.RuneCountInString(name)
	d := utf8.RuneCountInString(strings.TrimSpace(desc))
	checks := bz.Object{"form": f.complete() && len(f.disabled) == 0, "game": gid != "", "name_length": n >= 3 && n <= 18, "name_available": available, "description": d >= 1 && d <= 100, "switches": valid, "language": language, "protocol": protocol}
	compilers := slices.Sorted(maps.Keys(f.compilers))
	if compilers == nil {
		compilers = []string{}
	}
	return bz.Object{"game_id": bz.OrNull(gid), "language_ids": compilers, "supports_simple_io": simple, "controls": controls, "conflicts": conflicts, "checks": checks}
}

func editForm(plan bz.Object) (url.Values, error) {
	settings := plan.Map("after")
	fields, e := bz.SwitchFields(settings)
	if e != nil {
		return nil, e
	}
	fields.Set("botid", plan.String("bot_id"))
	fields.Set("description", settings.String("description"))
	return fields, nil
}

func switched(o bz.Object) bz.Object { return bz.Subset(o, "simple_io", "persistent", "open_source") }

func settings(o bz.Object) bz.Object {
	return bz.Subset(o, "simple_io", "persistent", "open_source", "description")
}

func receiptConflict(state bz.Object) (string, string) {
	if bz.Truth(state["visibility_conflict"]) {
		return "VISIBILITY_CONFLICT", "The receipt shows public source code. Verify visibility immediately."
	}
	if bz.Truth(state["receipt_conflict"]) {
		return "TARGET_CONFLICT", "The platform receipt conflicts with the target. Check it manually."
	}
	return "", ""
}
