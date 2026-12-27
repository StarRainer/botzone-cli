package ladder

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/StarRainer/botzone-cli/internal/bot/query"
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	games "github.com/StarRainer/botzone-cli/internal/game"
	matchdata "github.com/StarRainer/botzone-cli/internal/matches"
)

// The form rounds scores to two decimal places. Allow half a displayed unit
// plus a small margin for floating-point conversion.
const scoreTolerance = 0.00501

var countsRE = regexp.MustCompile(`^([0-9]+)\s*/\s*([0-9]+)$`)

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

// rosterEntry binds the checkbox, rank link and version badge to one Bot.
// It records the ID only after validating the score, version and selection state.
func rosterEntry(row bz.Object, cells []string, me bz.Object, seen map[string]bool) (bz.Object, bool) {
	id := row.String("bot_id")
	self := id == me["bot_id"]
	if id == "" || seen[id] || len(cells) != 5 ||
		row["link"] != "/game/ranklist/"+me.String("game_id")+"/"+id ||
		!pointsRE.MatchString(cells[1]) || !matchdata.DecimalRE.MatchString(cells[3]) ||
		strings.TrimSpace(row.String("badge")) != cells[3] ||
		row["checked"] != self || row["selected"] != self {
		return nil, false
	}
	for _, k := range []string{"author", "name"} {
		row[k] = strings.TrimSpace(row.String(k))
		if row[k] == "" {
			return nil, false
		}
	}
	version, err := strconv.Atoi(cells[3])
	score := matchdata.ParseScore(cells[1])
	if err != nil || score == nil {
		return nil, false
	}
	row = row.Without("link", "badge", "checked", "selected").With(bz.Object{"score": score, "version": version})
	seen[id] = true
	return row, true
}

// parseRoster checks the challenge form against the user's ranked Bot and returns
// eligible opponents, remaining quota and any reason the form cannot be submitted.
func parseRoster(src string, me bz.Object) (bz.Object, error) {
	fail := bz.Invalid("Could not verify the manual challenge form. Check permissions, quota and page structure.")
	var inForm, inTable, formClosed, haveHeader, canSubmit, inCell bool
	var row, own bz.Object
	var field, end, label string
	var cells []string
	info := map[string]string{}
	seen := map[string]bool{}
	candidates := []bz.Object{}
	var err error
	bz.FormTokens(src, func(tag string, a bz.Attrs, text string) {
		if err != nil {
			return
		}
		if tag == "form" {
			if inForm {
				err = fail
				return
			}
			if a["id"] == "frmRankMatch" {
				if formClosed {
					err = fail
					return
				}
				inForm = true
			}
		}
		if !inForm {
			return
		}
		if tag == "" {
			if inCell && row != nil && len(cells) > 0 {
				cells[len(cells)-1] += text
			}
			if field != "" {
				if row != nil {
					row[field] = row.String(field) + text
				} else if field == "label" {
					label += text
				} else {
					info[field] += text
				}
			}
			return
		}
		if tag == end && field != "" {
			if field == "label" {
				label = strings.TrimSpace(label)
			} else if !inTable {
				label = ""
			}
			field = ""
		}
		switch tag {
		case "span":
			if !inTable {
				if a.Class("pull-left") {
					field, end, label = "label", "/span", ""
				} else if a.Class("pull-right") && label != "" {
					if _, ok := info[label]; ok {
						err = fail
						return
					}
					field, end = label, "/span"
					info[label] = ""
				}
			}
		case "table":
			if inTable || haveHeader || a["id"] != "tabBots" {
				err = fail
				return
			}
			inTable = true
		case "/table":
			if row != nil || !inTable {
				err = fail
				return
			}
			inTable = false
		case "/form":
			if inTable {
				err = fail
				return
			}
			inForm = false
			formClosed = true
		case "input":
			if row == nil || a["type"] != "checkbox" || a["value"] != "true" ||
				row["bot_id"] != nil || !bz.ValidID(a["name"]) {
				err = fail
				return
			}
			row.With(bz.Object{
				"bot_id":   a["name"],
				"checked":  a.Has("checked"),
				"disabled": row["disabled"] == true || a.Has("disabled"),
			})
		}
		if a["data-submitform"] == "#frmRankMatch" {
			canSubmit = !a.Class("disabled") && !a.Has("disabled")
		}
		if !inTable {
			return
		}
		if tag == "tr" {
			if row != nil {
				err = fail
				return
			}
			row = bz.Object{"disabled": a.Class("disabled"), "selected": a.Class("selected")}
			cells = nil
		}
		if tag == "/tr" {
			if row == nil || len(cells) < 2 {
				err = fail
				return
			}
			for i := range cells {
				cells[i] = strings.TrimSpace(cells[i])
			}
			if !haveHeader {
				if cells[0] != "Bot 名" || cells[1] != "排名分" || row["bot_id"] != nil {
					err = fail
					return
				}
				haveHeader = true
				row = nil
				return
			}
			entry, ok := rosterEntry(row, cells, me, seen)
			if !ok {
				err = fail
				return
			}
			row = entry
			if row["bot_id"] == me["bot_id"] {
				own = row
			} else if row["disabled"] == false && row["author_id"] != me["author_id"] {
				candidates = append(candidates, row)
			}
			row = nil
			return
		}
		if row == nil {
			return
		}
		switch tag {
		case "td", "th":
			cells = append(cells, "")
			inCell = true
		case "/td", "/th":
			inCell = false
		}
		key := ""
		switch {
		case tag == "a" && a.Class("smallusername"):
			id := bz.IDAt(a["href"], "/account/")
			if id == "" || row["author_id"] != nil {
				err = fail
				return
			}
			row["author_id"] = id
			key = "author"
		case tag == "a" && a.Class("botname"):
			key = "name"
		case tag == "span" && a.Class("version"):
			key = "badge"
		case tag == "a" && a.Class("rank"):
			if row["link"] != nil {
				err = fail
				return
			}
			row["link"] = a["href"]
		}
		if key != "" {
			if row[key] != nil {
				err = fail
				return
			}
			row[key] = ""
			field = key
			end = "/" + tag
		}
	})

	if err != nil || !formClosed || !haveHeader || own == nil {
		return nil, fail
	}
	// Check the selected row and the form summary independently against the live Bot.
	if own["disabled"] != true || own["author_id"] != me["author_id"] ||
		own["name"] != me["name"] || !bz.Same(own["version"], me["version"]) ||
		!(math.Abs(numeric(own["score"])-numeric(me["score"])) <= scoreTolerance) {
		return nil, fail
	}
	if strings.TrimSpace(info["游戏"]) != me["game"] ||
		strings.TrimSpace(info["Bot 名"]) != me["name"] ||
		strings.TrimSpace(info["Bot 最新版本"]) != strconv.Itoa(me.Int("version")) {
		return nil, fail
	}

	used, limit, ok := counts(info["今日使用次数"])
	selected, seats, valid := counts(info["已经选取的 Bot 数目"])
	if !ok || !valid || used > limit || selected != 1 {
		return nil, fail
	}
	if seats != 2 {
		return nil, bz.Invalid("Manual ladder challenges currently support only two players.")
	}
	var reason any
	if used == limit {
		reason = "quota_exhausted"
	} else if !canSubmit {
		reason = "unavailable"
	} else if len(candidates) == 0 {
		reason = "empty"
	}
	if reason != nil {
		candidates = []bz.Object{}
	}
	return bz.Object{
		"quota":      bz.Object{"used": used, "limit": limit, "remaining": limit - used},
		"candidates": candidates,
		"reason":     reason,
	}, nil
}

// requireActive requires the Bot's latest version to be enabled and on the ladder
// before it can participate in a manual challenge.
func requireActive(info bz.Object) error {
	if info["ranked"] != true || info["disabled"] != false ||
		info["ranked_version"] != info["version"] || info.Int("rank") <= 0 ||
		math.IsNaN(numeric(info["score"])) || info["ranked_version_id"] != info["version_id"] {
		return bz.Invalid("The Bot is unranked, disabled or ranked with a different version.")
	}
	return nil
}

// player resolves the account's Bot from an ID or game filter and requires a unique
// match whose live rank and version agree with the listing.
func player(c *bz.Client, src, accountID string, q Request) (bz.Object, error) {
	bots, err := query.Inventory(src)
	if err != nil {
		return nil, err
	}
	var gameID string
	if q.Game != "" {
		game, err := games.Select(c, q.Game)
		if err != nil {
			return nil, err
		}
		gameID = game.String("game_id")
	}
	var found []bz.Object
	seen := map[string]bool{}
	for _, bot := range bots {
		if (q.BotID != "" && bot["bot_id"] != q.BotID) || (gameID != "" && bot["game_id"] != gameID) {
			continue
		}
		id := bot.String("bot_id")
		if seen[id] {
			return nil, bz.Invalid("Duplicate Bot ID in your account. Stopped.")
		}
		seen[id] = true
		found = append(found, bot)
	}
	if len(found) == 0 {
		return nil, bz.Invalid("No matching Bot in your account. Check botzone bot list.")
	}
	if len(found) > 1 {
		options := []string{}
		for _, bot := range found[:min(10, len(found))] {
			options = append(options, fmt.Sprintf("%q (%s)", bot.String("name"), bot.String("bot_id")))
		}
		return nil, bz.Invalid("Specify your Bot ID. Up to 10 matches follow. " + strings.Join(options, ", "))
	}
	id := found[0].String("bot_id")
	me, err := Status(c, id)
	if err != nil {
		return nil, err
	}
	if me["author_id"] != accountID || me["game_id"] != found[0]["game_id"] || me["bot_id"] != id {
		return nil, bz.Invalid("The Bot does not match your account or game.")
	}
	if err = query.CheckListing(bots, me); err != nil {
		return nil, err
	}
	if err = requireActive(me); err != nil {
		return nil, err
	}
	return bz.Subset(me,
		"author_id", "bot_id", "game_id", "game", "version_id", "name", "author",
		"version", "score", "rank", "simple_io", "persistent", "open_source",
	), nil
}

// choose selects an eligible opponent by ID or rank strategy, using live ranks to
// break score ties. A nil result without an error means no candidate matched.
func choose(c *bz.Client, me bz.Object, rows []bz.Object, choice string) (bz.Object, error) {
	seenRanks := map[int]bool{me.Int("rank"): true}
	candidate := func(row bz.Object) (bz.Object, error) {
		info, err := Status(c, row.String("bot_id"))
		if err != nil {
			return nil, err
		}
		if err = requireActive(info); err != nil {
			return nil, err
		}
		for _, k := range []string{"bot_id", "author_id", "version", "name", "author"} {
			if info[k] != row[k] {
				return nil, bz.Invalid("The roster or ranks have changed. Refresh the opponents list.")
			}
		}
		if info["game_id"] != me["game_id"] || math.Abs(numeric(info["score"])-numeric(row["score"])) > scoreTolerance {
			return nil, bz.Invalid("The opponent's game or score changed. Refresh the opponents list.")
		}
		rank := info.Int("rank")
		if seenRanks[rank] {
			return nil, bz.Invalid("Conflicting opponent ranks. Query again.")
		}
		seenRanks[rank] = true
		return row.Clone().With(bz.Subset(info, "rank", "version_id", "score")), nil
	}

	if bz.ValidID(choice) {
		for _, r := range rows {
			if r["bot_id"] == choice {
				return candidate(r)
			}
		}
		return nil, nil
	}

	// Compare ranks within each score group. The nearest eligible opponent
	// can share our displayed score, so use live ranks to break ties.
	scores := []float64{}
	byScore := map[float64][]bz.Object{}
	for _, r := range rows {
		score := numeric(r["score"])
		if byScore[score] == nil {
			scores = append(scores, score)
		}
		byScore[score] = append(byScore[score], r)
	}
	slices.Sort(scores)
	preferSmallerRank := choice == "highest" || choice == "below"
	if preferSmallerRank {
		slices.Reverse(scores)
	}
	for _, score := range scores {
		if (choice == "above" && score < numeric(me["score"])-scoreTolerance) ||
			(choice == "below" && score > numeric(me["score"])+scoreTolerance) {
			continue
		}
		var best bz.Object
		for _, r := range byScore[score] {
			opponent, err := candidate(r)
			if err != nil {
				return nil, err
			}
			rank := opponent.Int("rank")
			if (choice == "above" && rank >= me.Int("rank")) || (choice == "below" && rank <= me.Int("rank")) {
				continue
			}
			if best == nil ||
				(preferSmallerRank && rank < best.Int("rank")) ||
				(!preferSmallerRank && rank > best.Int("rank")) {
				best = opponent
			}
		}
		if best != nil {
			return best, nil
		}
	}
	return nil, nil
}

// opponents reads the current challenge form and optionally resolves a selection.
// A challenge preview omits the full candidate list from its response.
func opponents(c *bz.Client, src, accountID string, q Request) (bz.Object, error) {
	me, err := player(c, src, accountID, q)
	if err != nil {
		return nil, err
	}
	path := "/game/ranklist/match/" + me.String("bot_id")
	page, err := c.Private(path)
	if err != nil {
		return nil, err
	}
	result, err := parseRoster(page, me)
	if err != nil {
		return nil, err
	}
	result.With(bz.Object{
		"kind":       "manual_opponents",
		"bot":        me,
		"scope":      "current_form",
		"source":     bz.Site + path,
		"fetched_at": bz.Timestamp(),
	})
	if q.Choice != "" {
		selected, err := choose(c, me, result["candidates"].([]bz.Object), q.Choice)
		if err != nil {
			return nil, err
		}
		result["selected"] = selected
		if selected == nil && result["reason"] == nil {
			if bz.ValidID(q.Choice) {
				result["reason"] = "opponent_unavailable"
			} else {
				result["reason"] = "no_matching_rank"
			}
		}
	}
	if q.Action == "challenge" {
		delete(result, "candidates")
	}
	return result, nil
}

// Opponents lists eligible Bots from the current challenge form without submitting it.
func Opponents(c *bz.Client, q Request) (bz.Object, error) {
	src, accountID, err := c.Listing("")
	if err != nil {
		return nil, err
	}
	return opponents(c, src, accountID, q)
}
