package matches

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
)

var scoreRE = regexp.MustCompile(`^-?\d+(?:\.\d+)?$`)

var DecimalRE = regexp.MustCompile(`^\d+$`)

var playerLink = regexp.MustCompile(`^/game/ranklist/([a-f0-9]{24})/([a-f0-9]{24})$`)

var favorite = regexp.MustCompile(`AddFavoriteBot\([^,]*,\s*['"]([a-f0-9]{24})['"]`)

// ParseScore parses a displayed ranking score, returning nil for missing data.
func ParseScore(s string) any {
	if scoreRE.MatchString(s) {
		n, err := strconv.ParseFloat(s, 64)
		if err == nil {
			return n
		}
	}
	return nil
}

// parseMatchScore normalizes redundant zeros in an HTML score while keeping the exact
// decimal value for comparison with the replay's JSON finish event.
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

// MatchStatus normalizes the status labels found on public match pages.
func MatchStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "已完成", "finished", "completed":
		return "finished"
	case "进行中", "running", "in progress":
		return "running"
	}
	return "unknown"
}

// Players returns the parsed players in seat order.
func Players(match bz.Object) []bz.Object {
	players, _ := match["players"].([]bz.Object)
	return players
}

// ResultFor compares two scores from the requested seat's perspective.
// Missing scores and games with more than two players have no binary outcome.
func ResultFor(players []bz.Object, seat int) any {
	if len(players) != 2 || seat < 0 || seat > 1 {
		return nil
	}
	score, hasScore := bz.GameNumber(players[seat]["score"])
	opponentScore, hasOpponentScore := bz.GameNumber(players[1-seat]["score"])
	if !hasScore || !hasOpponentScore {
		return nil
	}
	switch score.Cmp(opponentScore) {
	case 1:
		return "win"
	case -1:
		return "loss"
	}
	return "draw"
}

// MatchTable extracts match rows and the next page cursor. Ranked tables
// can link to a match before the player details become available.
func MatchTable(src string, ladder bool) ([]bz.Object, string, error) {
	var row, player bz.Object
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
	bz.Tokens(src, func(tag string, attrs bz.Attrs, text string) {
		if err != nil {
			return
		}
		href := attrs["href"]
		if tag == "a" && strings.HasPrefix(href, "/globalmatchlist?") {
			if u, parseErr := url.Parse(href); parseErr == nil {
				if v := u.Query()["startid"]; len(v) == 1 && bz.ValidID(v[0]) {
					cursor = v[0]
				}
			}
		}
		if tag == "tr" {
			if ladder && row != nil {
				err = bz.Invalid("Unexpected ladder history table format.")
				return
			}
			cells = nil
			row = bz.Object{"players": []bz.Object{}}
			player = nil
			field = ""
			return
		}
		if row == nil {
			return
		}
		switch tag {
		case "td":
			cells = append(cells, "")
		case "a":
			bind(row, "match_id", bz.IDAt(href, "/match/"))
		case "div":
			if attrs.Class("matchresult") {
				player = bz.Object{
					"name":    "",
					"author":  "",
					"score":   "",
					"version": "",
					"bot_id":  nil,
				}
				row["players"] = append(Players(row), player)
			}
		case "":
			if len(cells) > 0 {
				cells[len(cells)-1] += text
			}
			if field != "" {
				player[field] = player.String(field) + text
			}
			return
		case "/tr":
			matchID := row.String("match_id")
			if matchID == "" {
				if ladder {
					err = bz.Invalid("Could not verify the ladder match link.")
				}
				row = nil
				return
			}
			if err = finishMatchRow(row, cells, ladder); err != nil {
				return
			}
			rows = append(rows, row)
			row = nil
			player = nil
			field = ""
			return
		}
		if player == nil {
			return
		}
		switch {
		case attrs.Class("score"):
			field, end = "score", "/"+tag
		case attrs.Class("botname") || attrs.Class("username"):
			field, end = "name", "/"+tag
		case attrs.Class("version"):
			field, end = "version", "/"+tag
		case attrs.Class("smallusername"):
			field, end = "author", "/"+tag
		case tag == end:
			field = ""
		}
		if tag == "a" {
			m := playerLink.FindStringSubmatch(href)
			fav := bz.Capture(favorite, attrs["onclick"])
			if ladder {
				bind(player, "author_id", bz.IDAt(href, "/account/"))
				if len(m) > 0 {
					bind(row, "game_id", m[1])
					bind(player, "bot_id", m[2])
				}
				bind(player, "bot_id", fav)
			} else if len(m) > 0 {
				player["bot_id"] = m[2]
			} else if fav != "" {
				player["bot_id"] = fav
			}
		}
	})
	if err != nil {
		return nil, "", err
	}
	if row != nil || !ladder && len(rows) == 0 {
		return nil, "", bz.Invalid("Could not read the public match list.")
	}
	return rows, cursor, nil
}

// finishMatchRow converts a table row into match metadata and numbered seats.
// A ladder entry can initially contain just a replay
// link, so unknown fields stay unset.
func finishMatchRow(row bz.Object, cells []string, ladder bool) error {
	row["source"] = bz.Site + "/match/" + row.String("match_id")
	players := Players(row)
	if ladder && len(players) == 0 {
		row["date"] = nil
		row["status"] = nil
		return nil
	}
	if len(cells) < 3 || len(players) == 0 {
		return bz.Invalid("Could not parse the match table.")
	}
	for seat, player := range players {
		player["seat"] = seat
		player["name"] = strings.TrimSpace(player.String("name"))
		player["author"] = strings.TrimSpace(player.String("author"))
		version := strings.TrimSpace(player.String("version"))
		player["version"] = nil
		if DecimalRE.MatchString(version) {
			if number, err := strconv.Atoi(version); err == nil {
				player["version"] = number
			}
		}
		player["score"] = parseMatchScore(strings.TrimSpace(player.String("score")))
	}
	row["date"] = strings.TrimSpace(cells[0])
	row["status"] = strings.TrimSpace(cells[2])
	if !ladder {
		row["game"] = strings.TrimSpace(cells[1])
		row["raw_status"] = row["status"]
		row["status"] = MatchStatus(row.String("status"))
	}
	return nil
}
