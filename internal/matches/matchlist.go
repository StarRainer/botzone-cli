package matches

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/StarRainer/botzone-cli/internal/bot/query"
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	games "github.com/StarRainer/botzone-cli/internal/game"
)

var scoreRE = regexp.MustCompile(`^-?\d+(?:\.\d+)?$`)

var DecimalRE = regexp.MustCompile(`^\d+$`)

var playerLink = regexp.MustCompile(`^/game/ranklist/([a-f0-9]{24})/([a-f0-9]{24})$`)

var favorite = regexp.MustCompile(`AddFavoriteBot\([^,]*,\s*['"]([a-f0-9]{24})['"]`)

func ParseScore(s string) any {
	if scoreRE.MatchString(s) {
		n, e := strconv.ParseFloat(s, 64)
		if e == nil {
			return n
		}
	}
	return nil
}

// Public scores are compared with the JSON finish event. Normalize any
// leading zeros in the HTML without rounding the score.
func parseMatchScore(s string) any {
	if !scoreRE.MatchString(s) {
		return nil
	}
	digits, negative := strings.CutPrefix(s, "-")
	digits = strings.TrimLeft(digits, "0")
	if digits == "" || digits[0] == '.' {
		digits = "0" + digits
	}
	if strings.Contains(digits, ".") {
		digits = strings.TrimSuffix(strings.TrimRight(digits, "0"), ".")
	}
	if negative && digits != "0" {
		digits = "-" + digits
	}
	return json.Number(digits)
}

func MatchStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "已完成", "finished", "completed":
		return "finished"
	case "进行中", "running", "in progress":
		return "running"
	}
	return "unknown"
}

func Players(m bz.Object) []bz.Object { p, _ := m["players"].([]bz.Object); return p }

func ResultFor(p []bz.Object, i int) any {
	if len(p) != 2 || i < 0 || i > 1 {
		return nil
	}
	a, ok := bz.GameNumber(p[i]["score"])
	b, ok2 := bz.GameNumber(p[1-i]["score"])
	if !ok || !ok2 {
		return nil
	}
	switch a.Cmp(b) {
	case 1:
		return "win"
	case -1:
		return "loss"
	}
	return "draw"
}

func MatchTable(src string, ladder bool) ([]bz.Object, string, error) {
	var r, p bz.Object
	var cursor, field, end string
	var cells []string
	rows := []bz.Object{}
	var err error
	bind := func(m bz.Object, k, v string) {
		if v == "" {
			return
		}
		if prev := m[k]; prev != nil && prev != v {
			err = bz.Invalid("Conflicting identifiers in the match table.")
			return
		}
		m[k] = v
	}
	bz.Tokens(src, func(tag string, a bz.Attrs, text string) {
		if err != nil {
			return
		}
		href := a["href"]
		if tag == "a" && strings.HasPrefix(href, "/globalmatchlist?") {
			if u, e := url.Parse(href); e == nil {
				if v := u.Query()["startid"]; len(v) == 1 && bz.ValidID(v[0]) {
					cursor = v[0]
				}
			}
		}
		if tag == "tr" {
			if ladder && r != nil {
				err = bz.Invalid("Unexpected ladder history table format.")
				return
			}
			cells = nil
			r = bz.Object{"players": []bz.Object{}}
			p = nil
			field = ""
			return
		}
		if r == nil {
			return
		}
		switch tag {
		case "td":
			cells = append(cells, "")
		case "a":
			bind(r, "match_id", bz.IDAt(href, "/match/"))
		case "div":
			if a.Class("matchresult") {
				p = bz.Object{"name": "", "author": "", "score": "", "version": "", "bot_id": nil}
				r["players"] = append(Players(r), p)
			}
		case "":
			if len(cells) > 0 {
				cells[len(cells)-1] += text
			}
			if field != "" {
				p[field] = p.String(field) + text
			}
			return
		case "/tr":
			mid := r.String("match_id")
			if mid == "" {
				if ladder {
					err = bz.Invalid("Could not verify the ladder match link.")
				}
				r = nil
				return
			}
			r["source"] = bz.Site + "/match/" + mid
			if ladder && len(Players(r)) == 0 {
				r["date"] = nil
				r["status"] = nil
			} else {
				if len(cells) < 3 || len(Players(r)) == 0 {
					err = bz.Invalid("Could not parse the match table.")
					return
				}
				for i, person := range Players(r) {
					person["seat"] = i
					person["name"] = strings.TrimSpace(person.String("name"))
					person["author"] = strings.TrimSpace(person.String("author"))
					v := strings.TrimSpace(person.String("version"))
					person["version"] = nil
					if DecimalRE.MatchString(v) {
						if n, e := strconv.Atoi(v); e == nil {
							person["version"] = n
						}
					}
					person["score"] = parseMatchScore(strings.TrimSpace(person.String("score")))
				}
				r["date"] = strings.TrimSpace(cells[0])
				r["status"] = strings.TrimSpace(cells[2])
				if !ladder {
					r["game"] = strings.TrimSpace(cells[1])
					r["raw_status"] = r["status"]
					r["status"] = MatchStatus(r.String("status"))
				}
			}
			rows = append(rows, r)
			r = nil
			p = nil
			field = ""
			return
		}
		if p == nil {
			return
		}
		switch {
		case a.Class("score"):
			field, end = "score", "/"+tag
		case a.Class("botname") || a.Class("username"):
			field, end = "name", "/"+tag
		case a.Class("version"):
			field, end = "version", "/"+tag
		case a.Class("smallusername"):
			field, end = "author", "/"+tag
		case tag == end:
			field = ""
		}
		if tag == "a" {
			m := playerLink.FindStringSubmatch(href)
			fav := bz.Capture(favorite, a["onclick"])
			if ladder {
				bind(p, "author_id", bz.IDAt(href, "/account/"))
				if len(m) > 0 {
					bind(r, "game_id", m[1])
					bind(p, "bot_id", m[2])
				}
				bind(p, "bot_id", fav)
			} else if len(m) > 0 {
				p["bot_id"] = m[2]
			} else if fav != "" {
				p["bot_id"] = fav
			}
		}
	})
	if err != nil {
		return nil, "", err
	}
	if r != nil || !ladder && len(rows) == 0 {
		return nil, "", bz.Invalid("Could not read the public match list.")
	}
	return rows, cursor, nil
}

func publicTable(c *bz.Client, before string, game bz.Object) ([]bz.Object, string, string, error) {
	path := "/globalmatchlist"
	params := []string{}
	if before != "" {
		params = append(params, "startid="+before)
	}
	if game != nil {
		if !bz.ValidID(game.String("game_id")) {
			return nil, "", "", bz.InvalidResponse()
		}
		params = append(params, "game="+game.String("game_id"))
	}
	if len(params) > 0 {
		path += "?" + strings.Join(params, "&")
	}
	html, e := c.Public(path)
	if e != nil {
		return nil, "", "", e
	}
	rows, next, e := MatchTable(html, false)
	return rows, next, bz.Site + path, e
}

func List(c *bz.Client, scope, target string, count, version int, before string) (bz.Object, error) {
	var game bz.Object
	var bot string
	var e error
	pages := 0
	switch scope {
	case "game":
		game, e = games.Select(c, target)
	case "bot":
		bot = target
		game, e = query.DetailsForBot(c, bot, false)
		if e == nil && version >= len(query.Versions(game)) {
			return nil, bz.Issue("USAGE", "validate", "This Bot has no such version.")
		}
		pages = max(50, (count+19)/20)
	}
	if e != nil {
		return nil, e
	}
	return Recent(c, count, game, bot, version, before, pages)
}

func Recent(c *bz.Client, count int, game bz.Object, bot string, version int, before string, pages int) (bz.Object, error) {
	matches := []bz.Object{}
	sources := []string{}
	seen := map[string]bool{}
	cursors := map[string]bool{}
	cursor, reason := before, ""
	var warning any
	var limit bz.Object
	for reason == "" {
		cursors[cursor] = true
		rows, next, source, e := publicTable(c, cursor, game)
		if e != nil {
			if len(sources) == 0 || count == 0 {
				return nil, e
			}
			reason = "interrupted"
			if bz.ErrorCode(e) == "RATE_LIMITED" {
				reason = "rate_limited"
				limit = bz.ErrorInfo(e)
			}
			warning = bz.Report(e)["message"]
			break
		}
		sources = append(sources, source)
		for i, r := range rows {
			mid := r.String("match_id")
			if mid == before || seen[mid] {
				continue
			}
			seen[mid] = true
			if game != nil && bz.Key(r.String("game")) != bz.Key(game.String("game")) {
				return nil, bz.Invalid("The match does not belong to the requested game.")
			}
			p := Players(r)
			if bot != "" {
				found := false
				for _, v := range p {
					if v["bot_id"] == bot && (version < 0 || v["version"] == version) {
						found = true
					}
				}
				if !found {
					continue
				}
			}
			r["selfplay"] = len(p) == 2 && p[0]["bot_id"] != nil && p[0]["bot_id"] == p[1]["bot_id"]
			matches = append(matches, r)
			if len(matches) == count {
				cursor = ""
				if i+1 < len(rows) || next != "" {
					cursor = mid
				}
				reason = "count"
				break
			}
		}
		if reason != "" {
			break
		}
		cursor = next
		if cursor == "" {
			reason = "end"
		} else if cursors[cursor] {
			cursor = ""
			reason = "repeated_cursor"
		} else if pages > 0 && len(sources) >= pages {
			reason = "scan_limit"
		}
	}
	var requested any = count
	if count == 0 {
		requested = nil
	}
	return bz.Object{"sources": sources, "fetched_at": bz.Timestamp(), "requested": requested, "scanned": len(seen), "returned": len(matches), "matches": matches, "next_before": bz.OrNull(cursor), "stop_reason": reason, "warning": warning}.With(limit), nil
}

func VerifyReplay(c *bz.Client, row, info bz.Object) (bz.Object, error) {
	mid := row.String("match_id")
	if !bz.ValidID(mid) || row["game"] != info["game"] {
		return nil, bz.Invalid("The match source or game does not match.")
	}
	html, e := c.Public("/match/" + mid)
	if e != nil {
		return nil, e
	}
	result, e := parseReplay(html, mid)
	if e != nil {
		return nil, e
	}
	if result["malformed_identity"] == true {
		return nil, bz.Invalid("The replay contains an invalid player ID.")
	}
	expected, actual := Players(row), Players(result)
	if len(expected) != 2 || len(actual) != 2 || MatchStatus(row.String("status")) != "finished" {
		return nil, bz.Invalid("Could not verify that the two-player match finished normally.")
	}
	found := []int{}
	for i, p := range expected {
		v := actual[i]
		if p["seat"] != i || v["seat"] != i || p["score"] == nil || !bz.EqualGameJSON(p["score"], v["score"]) || p["version"] == nil || p.String("bot_id") == "" || v["name"] != fmt.Sprintf("[%s]%s", p.String("author"), p.String("name")) {
			return nil, bz.Invalid("The replay and match list disagree on identity, seats or scores.")
		}
		if p["bot_id"] != info["bot_id"] && v["player_id"] == info["version_id"] {
			return nil, bz.Invalid("Conflicting opponent version ID.")
		}
		if p["bot_id"] == info["bot_id"] {
			if !bz.Same(p["version"], info["version"]) || p["name"] != info["name"] || p["author"] != info["author"] || v["player_id"] != nil && v["player_id"] != info["version_id"] || v["account_id"] != nil && v["account_id"] != info["author_id"] {
				return nil, bz.Invalid("The replay does not match the specified Bot or version.")
			}
			found = append(found, i)
		}
	}
	if len(found) == 0 {
		return nil, bz.Invalid("Missing target Bot.")
	}
	result["seats"] = found
	return result, nil
}
