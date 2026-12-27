package matches

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
)

var matchIdentity = regexp.MustCompile(`(?m)^[ \t]*(?:(?:var|let|const)\s+)?matchID\s*=\s*['"]([^'"]*)['"]`)

var avatar = regexp.MustCompile(`^/avatar/([a-f0-9]{24})\.png$`)

// Replay pages contain several assignments. Compile each identifier once so
// downloading a batch reuses the same patterns without executing any scripts.
type replayField struct {
	name     string
	pattern  *regexp.Regexp
	optional bool
}

var (
	playerNames = newReplayField("playerNames", false)
	rawLog      = newReplayField("_rawLogJSON", false)
	initData    = newReplayField("initdata", true)
)

// newReplayField recognizes an optional variable declaration followed by
// an assignment at the start of a line.
func newReplayField(name string, optional bool) replayField {
	pattern := regexp.MustCompile(`(?m)^[ \t]*(?:(?:var|let|const)\s+)?` + regexp.QuoteMeta(name) + `\s*=\s*`)
	return replayField{name: name, pattern: pattern, optional: optional}
}

// decode reads exactly one JSON value. A missing optional assignment
// yields nil, while a malformed assignment always fails.
func (field replayField) decode(html string) (any, error) {
	pos := field.pattern.FindStringIndex(html)
	if pos == nil {
		if field.optional {
			return nil, nil
		}
		return nil, bz.Invalid("The replay is missing " + field.name + ". Check visibility and page structure.")
	}
	var v any
	assignment := html[pos[1]:]
	d := json.NewDecoder(strings.NewReader(assignment))
	d.UseNumber()
	if d.Decode(&v) != nil {
		return nil, bz.InvalidResponse()
	}
	// Decode consumes just one value. A second value in this assignment is
	// malformed, even when the first one is a complete log.
	rest := strings.TrimLeft(assignment[d.InputOffset():], " \t\r\n")
	if rest != "" && !strings.HasPrefix(rest, ";") && !strings.HasPrefix(rest, "</script>") {
		return nil, bz.InvalidResponse()
	}
	return v, nil
}

// validateLog checks that player actions refer to real seats and returns the judge's
// final output only when the log ends with a finish command.
func validateLog(log, people []any) (bz.Object, error) {
	if len(log) == 0 || len(people) == 0 {
		return nil, bz.Invalid("Could not read the replay.")
	}
	for _, p := range people {
		if bz.AsObject(p) == nil {
			return nil, bz.Invalid("Invalid replay players.")
		}
	}
	last := bz.AsObject(log[len(log)-1]).Map("output")
	if last["command"] != "finish" {
		return nil, bz.Invalid("The replay is unfinished or the judge did not finish normally.")
	}
	actions := false
	for _, event := range log {
		m := bz.AsObject(event)
		if m == nil {
			return nil, bz.Invalid("Invalid replay actions.")
		}
		for k, v := range m {
			if decimalRE.MatchString(k) {
				n, err := strconv.Atoi(k)
				if err != nil || n >= len(people) || bz.AsObject(v) == nil {
					return nil, bz.Invalid("Invalid action or player index in the replay.")
				}
				actions = true
			}
		}
	}
	if !actions {
		return nil, bz.Invalid("No recognizable player actions in the replay.")
	}
	return last, nil
}

// parseReplay reads both array and string encodings of the public game log.
// It derives scores from the finish event and flags malformed
// player IDs for later verification.
func parseReplay(html, matchID string) (bz.Object, error) {
	if ids := matchIdentity.FindStringSubmatch(html); len(ids) > 0 && ids[1] != matchID {
		return nil, bz.Invalid("The replay does not match the requested match ID.")
	}
	rawPlayers, err := playerNames.decode(html)
	if err != nil {
		return nil, err
	}
	raw, err := rawLog.decode(html)
	if err != nil {
		return nil, err
	}
	if s, ok := raw.(string); ok {
		if !bz.DecodeGameJSON(s, &raw) {
			return nil, bz.InvalidResponse()
		}
	}
	log, _ := raw.([]any)
	people, _ := rawPlayers.([]any)
	last, err := validateLog(log, people)
	if err != nil {
		return nil, err
	}
	initialData, err := initData.decode(html)
	if err != nil {
		return nil, err
	}
	seats := []bz.Object{}
	malformedIdentity := false
	for i, person := range people {
		player := bz.AsObject(person)
		name := player.String("name")
		if strings.TrimSpace(name) == "" {
			return nil, bz.Invalid("Missing player name in the replay.")
		}
		// For Bot seats this optional ID identifies the version, not the Bot
		// or its owner. Keep the platform's player_id key in public JSON.
		playerID := player.String("id")
		if !bz.ValidID(playerID) {
			playerID = ""
			if player["id"] != nil && player["id"] != "" {
				malformedIdentity = true
			}
		}
		seats = append(seats, bz.Object{
			"seat":       i,
			"name":       name,
			"account_id": bz.OrNull(bz.Capture(avatar, player.String("imgid"))),
			"player_id":  bz.OrNull(playerID),
			"score":      last.Map("content")[strconv.Itoa(i)],
			"bot_id":     nil,
			"author":     nil,
			"version":    nil,
		})
	}
	return bz.Object{
		"source":             bz.Site + "/match/" + matchID,
		"match_id":           matchID,
		"status":             "finished",
		"judge_error":        bz.Truth(last["error"]) || bz.Truth(last.Map("display")["error"]),
		"malformed_identity": malformedIdentity,
		"players":            seats,
		"initdata":           initialData,
		"log":                log,
	}, nil
}

// lookupMatch finds a replay's public metadata and caches the most recent page.
// Conflicting rows for one ID invalidate the page rather than
// silently selecting a player list.
func lookupMatch(client *bz.Client, matchID string, cache map[string]bz.Object) (bz.Object, error) {
	if cache[matchID] != nil {
		return cache[matchID], nil
	}
	idBytes, err := hex.DecodeString(matchID)
	if err != nil || len(idBytes) != 12 {
		return nil, bz.Invalid("Invalid match ID.")
	}
	// The cursor is exclusive. Its successor includes this match in the page.
	before := ""
	for i := len(idBytes) - 1; i >= 0; i-- {
		idBytes[i]++
		if idBytes[i] != 0 {
			before = hex.EncodeToString(idBytes)
			break
		}
	}
	rows, _, _, err := publicTable(client, before, nil)
	if err != nil {
		return nil, err
	}
	clear(cache)
	for _, row := range rows {
		id := row.String("match_id")
		if prior := cache[id]; prior != nil && !prior.Equal(row) {
			clear(cache)
			return nil, bz.Invalid("Conflicting public records for the same match.")
		}
		cache[id] = row
	}
	return cache[matchID], nil
}

// Detail reads a finished replay and adds public metadata where the seats agree.
// When the listing is unavailable, the replay carries a warning unless the request
// was rate limited.
func Detail(client *bz.Client, matchID string, cache map[string]bz.Object) (bz.Object, error) {
	if cache == nil {
		cache = map[string]bz.Object{}
	}
	html, err := client.Public("/match/" + matchID)
	if err != nil {
		return nil, err
	}
	result, err := parseReplay(html, matchID)
	if err != nil {
		return nil, err
	}
	result.With(bz.Object{"game": nil, "date": nil, "raw_status": nil})
	seats := Players(result)
	for _, player := range seats {
		player["display_name"] = player["name"]
	}
	row, err := lookupMatch(client, matchID, cache)
	if bz.ErrorCode(err) == "RATE_LIMITED" {
		return nil, err
	}
	if row == nil {
		result["warning"] = "Could not verify match metadata against the public list. Returning only the public replay."
		return result, nil
	}
	for _, k := range []string{"game", "date", "raw_status"} {
		result[k] = row[k]
	}
	if len(Players(row)) != len(seats) {
		result["warning"] = "Player counts differ between the public list and replay. No player details were added."
		return result, nil
	}
	for i, player := range Players(row) {
		seat := seats[i]
		name := player.String("name")
		if author := player.String("author"); author != "" {
			name = "[" + author + "]" + name
		}
		if name != seat["name"] ||
			player["score"] != nil && seat["score"] != nil && !bz.EqualGameJSON(player["score"], seat["score"]) {
			result["warning"] = "Some names or scores differ. No details were added for those seats."
			continue
		}
		seat.With(bz.Object{
			"name":    player["name"],
			"bot_id":  player["bot_id"],
			"author":  bz.OrNull(player.String("author")),
			"version": player["version"],
		})
	}
	return result, nil
}

// VerifyReplay matches the listed seats and scores to the replay. A replay's
// player_id may identify a specific version, while a listing uses a Bot ID.
func VerifyReplay(client *bz.Client, row, bot bz.Object) (bz.Object, error) {
	matchID := row.String("match_id")
	if !bz.ValidID(matchID) || row["game"] != bot["game"] {
		return nil, bz.Invalid("The match source or game does not match.")
	}
	html, err := client.Public("/match/" + matchID)
	if err != nil {
		return nil, err
	}
	result, err := parseReplay(html, matchID)
	if err != nil {
		return nil, err
	}
	if result["malformed_identity"] == true {
		return nil, bz.Invalid("The replay contains an invalid player ID.")
	}
	expected, actual := Players(row), Players(result)
	if len(expected) != 2 || len(actual) != 2 || MatchStatus(row.String("status")) != "finished" {
		return nil, bz.Invalid("Could not verify that the two-player match finished normally.")
	}
	seats := []int{}
	for i, listed := range expected {
		replayed := actual[i]
		if listed["seat"] != i ||
			replayed["seat"] != i ||
			listed["score"] == nil ||
			!bz.EqualGameJSON(listed["score"], replayed["score"]) ||
			listed["version"] == nil ||
			listed.String("bot_id") == "" ||
			replayed["name"] != fmt.Sprintf("[%s]%s", listed.String("author"), listed.String("name")) {
			return nil, bz.Invalid("The replay and match list disagree on identity, seats or scores.")
		}
		replayVersionID := replayed["player_id"]
		if listed["bot_id"] != bot["bot_id"] && replayVersionID == bot["version_id"] {
			return nil, bz.Invalid("Conflicting opponent version ID.")
		}
		if listed["bot_id"] == bot["bot_id"] {
			if !bz.Same(listed["version"], bot["version"]) ||
				listed["name"] != bot["name"] ||
				listed["author"] != bot["author"] ||
				replayVersionID != nil && replayVersionID != bot["version_id"] ||
				replayed["account_id"] != nil && replayed["account_id"] != bot["author_id"] {
				return nil, bz.Invalid("The replay does not match the specified Bot or version.")
			}
			seats = append(seats, i)
		}
	}
	if len(seats) == 0 {
		return nil, bz.Invalid("Missing target Bot.")
	}
	result["seats"] = seats
	return result, nil
}
