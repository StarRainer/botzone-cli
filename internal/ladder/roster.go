package ladder

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
)

// The form rounds scores to two decimal places. Allow half a displayed unit
// plus a small margin for floating-point conversion.
const scoreTolerance = 0.00501

var countsRE = regexp.MustCompile(`^([0-9]+)\s*/\s*([0-9]+)$`)

var versionDigits = regexp.MustCompile(`^[0-9]+$`)

var pointsRE = regexp.MustCompile(`^-?[0-9]{1,9}(?:\.[0-9]+)?$`)

// counts parses a displayed count and limit, reporting failure if either number is
// missing or too large for an int.
func counts(s string) (int, int, bool) {
	m := countsRE.FindStringSubmatch(strings.TrimSpace(s))
	if len(m) == 0 {
		return 0, 0, false
	}
	used, usedErr := strconv.Atoi(m[1])
	limit, limitErr := strconv.Atoi(m[2])
	return used, limit, usedErr == nil && limitErr == nil
}

// numeric accepts scores held as integers or JSON floating-point values and returns
// NaN for unsupported types.
func numeric(v any) float64 {
	switch n := v.(type) {
	case int:
		return float64(n)
	case float64:
		return n
	}
	return math.NaN()
}

// rosterRow collects only the evidence inside one table row. Missing identity
// fields must not carry over from the preceding Bot.
type rosterRow struct {
	cells           []string
	inCell          bool
	bot             bz.Object
	field, fieldEnd string
}

// read collects the checkbox, version badge and links associated with this Bot.
// Each source of identity may only occur once.
func (r *rosterRow) read(tag string, a bz.Attrs, text string) bool {
	switch tag {
	case "":
		if r.inCell {
			r.cells[len(r.cells)-1] += text
		}
		if r.field != "" {
			r.bot[r.field] = r.bot.String(r.field) + text
		}
		return true
	case "td", "th":
		r.cells = append(r.cells, "")
		r.inCell = true
	case "/td", "/th":
		r.inCell = false
	case "input":
		if a["type"] != "checkbox" || a["value"] != "true" || r.bot["bot_id"] != nil || !bz.ValidID(a["name"]) {
			return false
		}
		r.bot.With(bz.Object{
			"bot_id":   a["name"],
			"checked":  a.Has("checked"),
			"disabled": r.bot["disabled"] == true || a.Has("disabled"),
		})
	}
	if tag == r.fieldEnd {
		r.field = ""
	}
	var key string
	switch {
	case tag == "a" && a.Class("smallusername"):
		id := bz.IDAt(a["href"], "/account/")
		if id == "" || r.bot["author_id"] != nil {
			return false
		}
		r.bot["author_id"] = id
		key = "author"
	case tag == "a" && a.Class("botname"):
		key = "name"
	case tag == "span" && a.Class("version"):
		key = "badge"
	case tag == "a" && a.Class("rank"):
		if r.bot["link"] != nil {
			return false
		}
		r.bot["link"] = a["href"]
	default:
		return true
	}
	if r.bot[key] != nil {
		return false
	}
	r.bot[key] = ""
	r.field, r.fieldEnd = key, "/"+tag
	return true
}

// entry checks that the checkbox, rank link and version badge identify one Bot.
// Only the requesting Bot may be checked and marked selected.
func (r *rosterRow) entry(me bz.Object) (bz.Object, bool) {
	row, cells := r.bot, r.cells
	id := row.String("bot_id")
	self := id == me["bot_id"]
	if id == "" || len(cells) != 5 ||
		row["link"] != "/game/ranklist/"+me.String("game_id")+"/"+id ||
		!pointsRE.MatchString(cells[1]) || !versionDigits.MatchString(cells[3]) ||
		strings.TrimSpace(row.String("badge")) != cells[3] ||
		row["checked"] != self || row["selected"] != self {
		return nil, false
	}
	for _, key := range []string{"author", "name"} {
		row[key] = strings.TrimSpace(row.String(key))
		if row[key] == "" {
			return nil, false
		}
	}
	version, err := strconv.Atoi(cells[3])
	score, ok := parseLadderScore(cells[1])
	if err != nil || !ok {
		return nil, false
	}
	entry := row.Without("link", "badge", "checked", "selected")
	entry["score"], entry["version"] = score, version
	return entry, true
}

// challengeForm tracks one complete challenge form. The summary, selected row
// and live leaderboard each supply independent evidence about the caller's Bot.
type challengeForm struct {
	me, own               bz.Object
	inForm, closed        bool
	inTable, haveHeader   bool
	haveSubmit, canSubmit bool
	row                   *rosterRow
	seen                  map[string]bool
	candidates            []bz.Object

	summary                    map[string]string
	label                      string
	readingLabel, readingValue bool
}

// readSummary pairs the label and value spans outside the candidate table.
// Duplicate labels would make the quota or selected Bot ambiguous.
func (f *challengeForm) readSummary(tag string, a bz.Attrs, text string) bool {
	switch tag {
	case "span":
		if a.Class("pull-left") {
			f.label = ""
			f.readingLabel = true
		} else if a.Class("pull-right") && f.label != "" {
			if _, exists := f.summary[f.label]; exists {
				return false
			}
			f.summary[f.label] = ""
			f.readingValue = true
		}
	case "":
		if f.readingLabel {
			f.label += text
		} else if f.readingValue {
			f.summary[f.label] += text
		}
	case "/span":
		if f.readingLabel {
			f.label = strings.TrimSpace(f.label)
		} else if f.readingValue {
			f.label = ""
		}
		f.readingLabel, f.readingValue = false, false
	}
	return true
}

// finishRow checks the heading once, then keeps eligible opponents apart
// from the caller's own row, which is needed for verification.
func (f *challengeForm) finishRow() bool {
	row := f.row
	f.row = nil
	if row == nil || len(row.cells) < 2 {
		return false
	}
	for i, text := range row.cells {
		row.cells[i] = strings.TrimSpace(text)
	}
	if !f.haveHeader {
		f.haveHeader = row.cells[0] == "Bot 名" && row.cells[1] == "排名分" && row.bot["bot_id"] == nil
		return f.haveHeader
	}
	entry, ok := row.entry(f.me)
	if !ok || f.seen[entry.String("bot_id")] {
		return false
	}
	f.seen[entry.String("bot_id")] = true
	if entry["bot_id"] == f.me["bot_id"] {
		f.own = entry
	} else if entry["disabled"] == false && entry["author_id"] != f.me["author_id"] {
		f.candidates = append(f.candidates, entry)
	}
	return true
}

// read accepts one challenge form and rejects nested forms, ambiguous tables
// and checkboxes that do not belong to any candidate row.
func (f *challengeForm) read(tag string, a bz.Attrs, text string) bool {
	if tag == "form" {
		if f.inForm {
			return false
		}
		if a["id"] == "frmRankMatch" {
			if f.closed {
				return false
			}
			f.inForm = true
		}
		return true
	}
	if !f.inForm {
		return true
	}
	if a["data-submitform"] == "#frmRankMatch" {
		enabled := !a.Class("disabled") && !a.Has("disabled")
		if f.haveSubmit && enabled != f.canSubmit {
			return false
		}
		f.haveSubmit, f.canSubmit = true, enabled
	}
	switch tag {
	case "/form":
		f.inForm, f.closed = false, true
		return !f.inTable
	case "table":
		if f.inTable || f.haveHeader || a["id"] != "tabBots" {
			return false
		}
		f.inTable = true
		return true
	case "/table":
		if !f.inTable || f.row != nil {
			return false
		}
		f.inTable = false
		return f.haveHeader
	case "input":
		if f.row == nil {
			return false
		}
	}
	if !f.inTable {
		return f.readSummary(tag, a, text)
	}
	switch tag {
	case "tr":
		if f.row != nil {
			return false
		}
		f.row = &rosterRow{bot: bz.Object{"disabled": a.Class("disabled"), "selected": a.Class("selected")}}
		return true
	case "/tr":
		return f.finishRow()
	}
	return f.row == nil || f.row.read(tag, a, text)
}

// matchesBot verifies that the selected row and summary match the live Bot.
func (f *challengeForm) matchesBot() bool {
	own, me := f.own, f.me
	return own["disabled"] == true && own["author_id"] == me["author_id"] &&
		own["name"] == me["name"] && bz.Same(own["version"], me["version"]) &&
		math.Abs(numeric(own["score"])-numeric(me["score"])) <= scoreTolerance &&
		strings.TrimSpace(f.summary["游戏"]) == me["game"] &&
		strings.TrimSpace(f.summary["Bot 名"]) == me["name"] &&
		strings.TrimSpace(f.summary["Bot 最新版本"]) == strconv.Itoa(me.Int("version"))
}

// parseRoster checks the challenge form against the user's ranked Bot and returns
// eligible opponents, remaining quota and any reason the form cannot be submitted.
func parseRoster(src string, me bz.Object) (bz.Object, error) {
	form := challengeForm{
		me:         me,
		summary:    map[string]string{},
		seen:       map[string]bool{},
		candidates: []bz.Object{},
	}
	valid := true
	err := bz.FormTokens(src, func(tag string, a bz.Attrs, text string) {
		if valid {
			valid = form.read(tag, a, text)
		}
	})
	fail := bz.Invalid("Could not verify the manual challenge form. Check permissions, quota and page structure.")
	if err != nil || !valid || !form.closed || !form.haveHeader || !form.matchesBot() {
		return nil, fail
	}
	used, limit, quotaOK := counts(form.summary["今日使用次数"])
	selected, seats, seatsOK := counts(form.summary["已经选取的 Bot 数目"])
	if !quotaOK || !seatsOK || used > limit || selected != 1 {
		return nil, fail
	}
	if seats != 2 {
		return nil, bz.Invalid("Manual ladder challenges currently support only two players.")
	}

	var reason any
	switch {
	case used == limit:
		reason = "quota_exhausted"
	case !form.canSubmit:
		reason = "unavailable"
	case len(form.candidates) == 0:
		reason = "empty"
	}
	if reason != nil {
		form.candidates = []bz.Object{}
	}
	return bz.Object{
		"quota":      bz.Object{"used": used, "limit": limit, "remaining": limit - used},
		"candidates": form.candidates,
		"reason":     reason,
	}, nil
}
