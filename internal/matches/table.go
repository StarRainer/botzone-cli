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

var decimalRE = regexp.MustCompile(`^\d+$`)

var rankLink = regexp.MustCompile(`^/game/ranklist/([a-f0-9]{24})/([a-f0-9]{24})$`)

var favorite = regexp.MustCompile(`AddFavoriteBot\([^,]*,\s*['"]([a-f0-9]{24})['"]`)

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

// Players reads seat order from a parsed match or a decoded JSON replay.
func Players(match bz.Object) []bz.Object {
	return match.Objects("players")
}

// ResultFor compares two scores from the requested seat's perspective.
// Missing scores and games with more than two players have no binary outcome.
func ResultFor(players []bz.Object, seat int) any {
	if len(players) != 2 || seat < 0 || seat > 1 {
		return nil
	}
	result, ok := bz.TwoPlayerResult(players[seat]["score"], players[1-seat]["score"])
	if !ok {
		return nil
	}
	return result
}

// matchRowReader confines player fields to one matchresult block. Nested divs
// such as the score must close before the surrounding player block ends.
type matchRowReader struct {
	data            bz.Object
	cells           []string
	players         []bz.Object
	player          bz.Object
	playerDepth     int
	field, fieldEnd string
}

// bindID accepts repeated evidence only if it points to the same identifier.
func bindID(record bz.Object, key, id string) error {
	if id == "" {
		return nil
	}
	if previous := record[key]; previous != nil && previous != id {
		return bz.Invalid("Conflicting identifiers in the match table.")
	}
	record[key] = id
	return nil
}

// playerLink reads all available identity evidence, including a favorite button
// attached to the same anchor as the leaderboard link.
func (r *matchRowReader) playerLink(attrs bz.Attrs, ranked bool) error {
	href := attrs["href"]
	if ranked {
		if err := bindID(r.player, "author_id", bz.IDAt(href, "/account/")); err != nil {
			return err
		}
	}
	if ids := rankLink.FindStringSubmatch(href); ids != nil {
		if ranked {
			if err := bindID(r.data, "game_id", ids[1]); err != nil {
				return err
			}
		}
		if err := bindID(r.player, "bot_id", ids[2]); err != nil {
			return err
		}
	}
	return bindID(r.player, "bot_id", bz.Capture(favorite, attrs["onclick"]))
}

// readToken collects cell text for the row and player details inside each seat.
func (r *matchRowReader) readToken(tag string, attrs bz.Attrs, text string, ranked bool) error {
	switch tag {
	case "td":
		r.cells = append(r.cells, "")
	case "a":
		if err := bindID(r.data, "match_id", bz.IDAt(attrs["href"], "/match/")); err != nil {
			return err
		}
	case "div":
		if attrs.Class("matchresult") {
			if r.player != nil {
				return bz.Invalid("Overlapping player blocks in the match table.")
			}
			r.player = bz.Object{"name": "", "author": "", "bot_id": nil}
			r.players = append(r.players, r.player)
		}
		if r.player != nil {
			r.playerDepth++
		}
	case "/div":
		if r.player != nil {
			r.playerDepth--
			if r.playerDepth == 0 {
				r.player = nil
				r.field, r.fieldEnd = "", ""
			}
		}
	case "":
		if len(r.cells) > 0 {
			r.cells[len(r.cells)-1] += text
		}
		if r.field != "" {
			r.player[r.field] = r.player.String(r.field) + text
		}
		return nil
	}
	if r.player == nil {
		return nil
	}
	switch {
	case attrs.Class("score"):
		if _, seen := r.player["score"]; seen {
			return bz.Invalid("Duplicate score in a match seat.")
		}
		r.player["score"] = ""
		r.field, r.fieldEnd = "score", "/"+tag
	case attrs.Class("botname") || attrs.Class("username"):
		r.field, r.fieldEnd = "name", "/"+tag
	case attrs.Class("version"):
		if _, seen := r.player["version"]; seen {
			return bz.Invalid("Duplicate version in a match seat.")
		}
		r.player["version"] = ""
		r.field, r.fieldEnd = "version", "/"+tag
	case attrs.Class("smallusername"):
		r.field, r.fieldEnd = "author", "/"+tag
	case tag == r.fieldEnd:
		r.field = ""
	}
	if tag == "a" {
		return r.playerLink(attrs, ranked)
	}
	return nil
}

// pageCursor accepts one valid cursor from a public pagination link.
func pageCursor(href string) string {
	if !strings.HasPrefix(href, "/globalmatchlist?") {
		return ""
	}
	page, err := url.Parse(href)
	if err != nil {
		return ""
	}
	ids := page.Query()["startid"]
	if len(ids) != 1 || !bz.ValidID(ids[0]) {
		return ""
	}
	return ids[0]
}

// MatchTable extracts match rows and the next page cursor. Ranked tables
// can link to a match before the player details become available.
func MatchTable(src string, ladder bool) ([]bz.Object, string, error) {
	var row *matchRowReader
	var cursor string
	rows := []bz.Object{}
	var err error
	tokenErr := bz.Tokens(src, func(tag string, attrs bz.Attrs, text string) {
		if err != nil {
			return
		}
		if tag == "a" {
			if next := pageCursor(attrs["href"]); next != "" {
				cursor = next
			}
		}
		if tag == "tr" {
			if ladder && row != nil {
				err = bz.Invalid("Unexpected ladder history table format.")
				return
			}
			row = &matchRowReader{data: bz.Object{}, players: []bz.Object{}}
			return
		}
		if row == nil {
			return
		}
		if tag != "/tr" {
			err = row.readToken(tag, attrs, text, ladder)
			return
		}
		row.data["players"] = row.players
		if row.player != nil {
			err = bz.Invalid("Unclosed player block in the match table.")
		} else if row.data.String("match_id") == "" {
			if ladder {
				err = bz.Invalid("Could not verify the ladder match link.")
			}
		} else if err = finishMatchRow(row.data, row.cells, ladder); err == nil {
			rows = append(rows, row.data)
		}
		row = nil
	})
	if err != nil {
		return nil, "", err
	}
	if tokenErr != nil {
		return nil, "", tokenErr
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
		if decimalRE.MatchString(version) {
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
