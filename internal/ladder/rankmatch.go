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

var countsRE = regexp.MustCompile(`^([0-9]+)\s*/\s*([0-9]+)$`)

var pointsRE = regexp.MustCompile(`^-?[0-9]{1,9}(?:\.[0-9]+)?$`)

func counts(s string) (int, int, bool) {
	m := countsRE.FindStringSubmatch(strings.TrimSpace(s))
	if len(m) == 0 {
		return 0, 0, false
	}
	n, e := strconv.Atoi(m[1])
	limit, f := strconv.Atoi(m[2])
	return n, limit, e == nil && f == nil
}

func numeric(v any) float64 {
	switch n := v.(type) {
	case int:
		return float64(n)
	case float64:
		return n
	}
	return math.NaN()
}

func parseRoster(src string, me bz.Object) (bz.Object, error) {
	fail := bz.Invalid("Could not verify the manual challenge form. Check permissions, quota and page structure.")
	var active, table, done, header, submit, cell bool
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
			if active {
				err = fail
				return
			}
			if a["id"] == "frmRankMatch" {
				if done {
					err = fail
					return
				}
				active = true
			}
		}
		if !active {
			return
		}
		if tag == "" {
			if cell && row != nil && len(cells) > 0 {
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
			} else if !table {
				label = ""
			}
			field = ""
		}
		switch tag {
		case "span":
			if !table {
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
			if table || header || a["id"] != "tabBots" {
				err = fail
				return
			}
			table = true
		case "/table":
			if row != nil || !table {
				err = fail
				return
			}
			table = false
		case "/form":
			if table {
				err = fail
				return
			}
			active = false
			done = true
		case "input":
			if row == nil || a["type"] != "checkbox" || a["value"] != "true" || row["bot_id"] != nil || !bz.ValidID(a["name"]) {
				err = fail
				return
			}
			row.With(bz.Object{"bot_id": a["name"], "checked": a.Has("checked"), "disabled": row["disabled"] == true || a.Has("disabled")})
		}
		if a["data-submitform"] == "#frmRankMatch" {
			submit = !a.Class("disabled") && !a.Has("disabled")
		}
		if !table {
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
			if !header {
				if cells[0] != "Bot 名" || cells[1] != "排名分" || row["bot_id"] != nil {
					err = fail
					return
				}
				header = true
				row = nil
				return
			}
			id := row.String("bot_id")
			self := id == me["bot_id"]
			if id == "" || seen[id] || len(cells) != 5 || row["link"] != "/game/ranklist/"+me.String("game_id")+"/"+id || !pointsRE.MatchString(cells[1]) || !matchdata.DecimalRE.MatchString(cells[3]) || strings.TrimSpace(row.String("badge")) != cells[3] || row["checked"] != self || row["selected"] != self {
				err = fail
				return
			}
			for _, k := range []string{"author", "name"} {
				row[k] = strings.TrimSpace(row.String(k))
				if row[k] == "" {
					err = fail
					return
				}
			}
			n, e := strconv.Atoi(cells[3])
			score := matchdata.ParseScore(cells[1])
			if e != nil || score == nil {
				err = fail
				return
			}
			row = row.Without("link", "badge", "checked", "selected").With(bz.Object{"score": score, "version": n})
			seen[id] = true
			if self {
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
			cell = true
		case "/td", "/th":
			cell = false
		}
		k := ""
		switch {
		case tag == "a" && a.Class("smallusername"):
			id := bz.IDAt(a["href"], "/account/")
			if id == "" || row["author_id"] != nil {
				err = fail
				return
			}
			row["author_id"] = id
			k = "author"
		case tag == "a" && a.Class("botname"):
			k = "name"
		case tag == "span" && a.Class("version"):
			k = "badge"
		case tag == "a" && a.Class("rank"):
			if row["link"] != nil {
				err = fail
				return
			}
			row["link"] = a["href"]
		}
		if k != "" {
			if row[k] != nil {
				err = fail
				return
			}
			row[k] = ""
			field = k
			end = "/" + tag
		}
	})
	if err != nil || !done || !header || own == nil || own["disabled"] != true || own["author_id"] != me["author_id"] || own["name"] != me["name"] || !bz.Same(own["version"], me["version"]) || !(math.Abs(numeric(own["score"])-numeric(me["score"])) <= 0.00501) {
		return nil, fail
	}
	if strings.TrimSpace(info["游戏"]) != me["game"] || strings.TrimSpace(info["Bot 名"]) != me["name"] || strings.TrimSpace(info["Bot 最新版本"]) != strconv.Itoa(me.Int("version")) {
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
	} else if !submit {
		reason = "unavailable"
	} else if len(candidates) == 0 {
		reason = "empty"
	}
	if reason != nil {
		candidates = []bz.Object{}
	}
	return bz.Object{"quota": bz.Object{"used": used, "limit": limit, "remaining": limit - used}, "candidates": candidates, "reason": reason}, nil
}

func requireActive(info bz.Object) error {
	if info["ranked"] != true || info["disabled"] != false || info["ranked_version"] != info["version"] || info.Int("rank") <= 0 || math.IsNaN(numeric(info["score"])) || info["ranked_version_id"] != info["version_id"] {
		return bz.Invalid("The Bot is unranked, disabled or ranked with a different version.")
	}
	return nil
}

func player(c *bz.Client, src, uid string, q Request) (bz.Object, error) {
	bots, e := query.Inventory(src)
	if e != nil {
		return nil, e
	}
	var gid string
	if q.Game != "" {
		g, e := games.Select(c, q.Game)
		if e != nil {
			return nil, e
		}
		gid = g.String("game_id")
	}
	var found []bz.Object
	seen := map[string]bool{}
	for _, b := range bots {
		if q.BotID != "" && b["bot_id"] != q.BotID || gid != "" && b["game_id"] != gid {
			continue
		}
		id := b.String("bot_id")
		if seen[id] {
			return nil, bz.Invalid("Duplicate Bot ID in your account. Stopped.")
		}
		seen[id] = true
		found = append(found, b)
	}
	if len(found) == 0 {
		return nil, bz.Invalid("No matching Bot in your account. Check botzone bot list.")
	}
	if len(found) > 1 {
		options := []string{}
		for _, b := range found[:min(10, len(found))] {
			options = append(options, fmt.Sprintf("%q (%s)", b.String("name"), b.String("bot_id")))
		}
		return nil, bz.Invalid("Specify your Bot ID. Up to 10 matches follow. " + strings.Join(options, ", "))
	}
	id := found[0].String("bot_id")
	me, e := Status(c, id)
	if e != nil {
		return nil, e
	}
	if me["author_id"] != uid || me["game_id"] != found[0]["game_id"] || me["bot_id"] != id {
		return nil, bz.Invalid("The Bot does not match your account or game.")
	}
	if e = query.CheckListing(bots, me); e != nil {
		return nil, e
	}
	if e = requireActive(me); e != nil {
		return nil, e
	}
	return bz.Subset(me, "author_id", "bot_id", "game_id", "game", "version_id", "name", "author", "version", "score", "rank", "simple_io", "persistent", "open_source"), nil
}

func choose(c *bz.Client, me bz.Object, rows []bz.Object, choice string) (bz.Object, error) {
	seen := map[int]bool{me.Int("rank"): true}
	candidate := func(row bz.Object) (bz.Object, error) {
		info, e := Status(c, row.String("bot_id"))
		if e != nil {
			return nil, e
		}
		if e = requireActive(info); e != nil {
			return nil, e
		}
		for _, k := range []string{"bot_id", "author_id", "version", "name", "author"} {
			if info[k] != row[k] {
				return nil, bz.Invalid("The roster or ranks have changed. Refresh the opponents list.")
			}
		}
		if info["game_id"] != me["game_id"] || math.Abs(numeric(info["score"])-numeric(row["score"])) > 0.00501 {
			return nil, bz.Invalid("The opponent's game or score changed. Refresh the opponents list.")
		}
		n := info.Int("rank")
		if seen[n] {
			return nil, bz.Invalid("Conflicting opponent ranks. Query again.")
		}
		seen[n] = true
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
	scores := []float64{}
	byScore := map[float64][]bz.Object{}
	for _, r := range rows {
		n := numeric(r["score"])
		if byScore[n] == nil {
			scores = append(scores, n)
		}
		byScore[n] = append(byScore[n], r)
	}
	slices.Sort(scores)
	minimum := choice == "highest" || choice == "below"
	if minimum {
		slices.Reverse(scores)
	}
	for _, score := range scores {
		if choice == "above" && score < numeric(me["score"])-0.00501 || choice == "below" && score > numeric(me["score"])+0.00501 {
			continue
		}
		var best bz.Object
		for _, r := range byScore[score] {
			p, e := candidate(r)
			if e != nil {
				return nil, e
			}
			rank := p.Int("rank")
			if choice == "above" && rank >= me.Int("rank") || choice == "below" && rank <= me.Int("rank") {
				continue
			}
			if best == nil || minimum && rank < best.Int("rank") || !minimum && rank > best.Int("rank") {
				best = p
			}
		}
		if best != nil {
			return best, nil
		}
	}
	return nil, nil
}

func opponents(c *bz.Client, src, uid string, q Request) (bz.Object, error) {
	me, e := player(c, src, uid, q)
	if e != nil {
		return nil, e
	}
	path := "/game/ranklist/match/" + me.String("bot_id")
	page, e := c.Private(path)
	if e != nil {
		return nil, e
	}
	result, e := parseRoster(page, me)
	if e != nil {
		return nil, e
	}
	result.With(bz.Object{"kind": "manual_opponents", "bot": me, "scope": "current_form", "source": bz.Site + path, "fetched_at": bz.Timestamp()})
	if q.Choice != "" {
		selected, e := choose(c, me, result["candidates"].([]bz.Object), q.Choice)
		if e != nil {
			return nil, e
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

func Opponents(c *bz.Client, q Request) (bz.Object, error) {
	src, uid, e := c.Listing("")
	if e != nil {
		return nil, e
	}
	return opponents(c, src, uid, q)
}
