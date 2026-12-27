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
)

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

// botListItem ties a single Bot row to its own deletion control.
type botListItem struct {
	ids     []string
	buttons []bool
}

// formParser keeps the current select and option inside the owning form.
type formParser struct {
	controls
	items    []botListItem
	selected string
	option   gameOption
}

// readListToken tracks list item boundaries independently from form boundaries.
func (p *formParser) readListToken(tag string, attrs bz.Attrs) {
	if attrs["id"] == "games" {
		p.hasGames = true
	}
	switch tag {
	case "li":
		p.items = append(p.items, botListItem{})
	case "/li":
		if len(p.items) == 0 {
			return
		}
		last := p.items[len(p.items)-1]
		p.items = p.items[:len(p.items)-1]
		if len(last.ids) == 1 && slices.Equal(last.buttons, []bool{true}) {
			p.removable[last.ids[0]] = true
		}
	case "a":
		id := attrs["data-botid"]
		if id != "" {
			p.listed = append(p.listed, id)
		}
		if len(p.items) == 0 {
			return
		}
		item := &p.items[len(p.items)-1]
		if id != "" {
			item.ids = append(item.ids, id)
		}
		if attrs["name"] == "btnRemoveBot" {
			enabled := !attrs.Has("disabled") && attrs["aria-disabled"] != "true" && !attrs.Class("disabled")
			item.buttons = append(item.buttons, enabled)
		}
	}
}

// readCreationToken collects fields, compiler IDs and game capabilities.
func (p *formParser) readCreationToken(tag string, attrs bz.Attrs, text string) error {
	name := attrs["name"]
	if tag == "input" || tag == "textarea" || tag == "select" {
		p.fields[name] = true
		if _, isSwitch := bz.Switches[name]; isSwitch {
			if p.toggles[name] != nil || tag != "input" {
				return bz.Invalid("Unexpected checkbox controls on the creation form.")
			}
			p.toggles[name] = attrs
		} else if slices.Contains(required, name) && attrs.Has("disabled") {
			p.disabled[name] = true
		}
	}
	switch tag {
	case "select":
		p.selected = name
	case "/select":
		p.selected = ""
		p.option = gameOption{}
	case "option":
		p.option = gameOption{}
		if attrs.Has("disabled") {
			return nil
		}
		if p.selected == "game" && bz.ValidID(attrs["value"]) {
			p.option = gameOption{id: attrs["value"], simple: attrs["data-enable-simpleio"] == "true"}
		}
		if p.selected == "extension" && compilerRE.MatchString(attrs["value"]) {
			p.compilers[attrs["value"]] = true
		}
	case "/option":
		p.option = gameOption{}
	case "":
		if p.option.id != "" && strings.TrimSpace(text) != "" {
			game := cases.Fold().String(strings.TrimSpace(text))
			p.games[game] = append(p.games[game], p.option)
		}
	}
	return nil
}

// parseControls requires each Bot form to have a unique, closed scope. Two
// incomplete forms must never combine into an apparently valid submission.
func parseControls(src string) (controls, error) {
	p := formParser{controls: controls{
		fields:    map[string]bool{},
		disabled:  map[string]bool{},
		compilers: map[string]bool{},
		removable: map[string]bool{},
		toggles:   map[string]bz.Attrs{},
		edit:      map[string]bz.Attrs{},
		games:     map[string][]gameOption{},
	}}
	var form string
	var inForm bool
	seen := map[string]bool{}
	var err error
	tokenErr := bz.FormTokens(src, func(tag string, attrs bz.Attrs, text string) {
		if err != nil {
			return
		}
		p.readListToken(tag, attrs)
		switch tag {
		case "form":
			id := attrs["id"]
			if inForm || seen[id] {
				err = bz.Invalid("Nested or duplicate Bot forms. Check the page structure.")
				return
			}
			inForm, form = true, id
			if id == "frmModifyBot" || id == "frmCreateBot" {
				seen[id] = true
			}
			return
		case "/form":
			inForm, form = false, ""
			return
		}
		switch form {
		case "frmModifyBot":
			name := attrs["name"]
			if name == "" || tag != "input" && tag != "textarea" {
				return
			}
			if p.edit[name] != nil {
				err = bz.Invalid("Duplicate field on the edit form.")
				return
			}
			attrs["tag"] = tag
			p.edit[name] = attrs
		case "frmCreateBot":
			err = p.readCreationToken(tag, attrs, text)
		}
	})
	if tokenErr != nil {
		return controls{}, tokenErr
	}
	if err != nil {
		return controls{}, err
	}
	if form == "frmModifyBot" || form == "frmCreateBot" {
		return controls{}, bz.Invalid("Unclosed Bot form. Check the page structure.")
	}
	p.unclosed = len(p.items) > 0
	return p.controls, nil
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
