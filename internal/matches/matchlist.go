// Package matches reads public and ranked match tables and verifies replay data.
package matches

import (
	"strings"

	"github.com/StarRainer/botzone-cli/internal/bot/query"
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	games "github.com/StarRainer/botzone-cli/internal/game"
)

// publicTable fetches one public page, optionally filtered by game and an exclusive
// match ID cursor. It returns the next cursor and source URL with the parsed rows.
func publicTable(client *bz.Client, before string, game bz.Object) ([]bz.Object, string, string, error) {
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
	html, err := client.Public(path)
	if err != nil {
		return nil, "", "", err
	}
	rows, next, err := MatchTable(html, false)
	return rows, next, bz.Site + path, err
}

// List resolves the requested game or Bot before scanning public match pages.
func List(client *bz.Client, scope, target string, count, version int, before string) (bz.Object, error) {
	var game bz.Object
	var botID string
	var err error
	maxPages := 0
	switch scope {
	case "game":
		game, err = games.Select(client, target)
	case "bot":
		botID = target
		details, lookupErr := query.DetailsForBot(client, botID, false)
		if lookupErr != nil {
			return nil, lookupErr
		}
		if version >= len(query.VersionRows(details)) {
			return nil, bz.Issue("USAGE", "validate", "This Bot has no such version.")
		}
		// Bot matches are filtered locally from pages of the whole game.
		game = details
		maxPages = max(50, (count+19)/20)
	}
	if err != nil {
		return nil, err
	}
	return Recent(client, count, game, botID, version, before, maxPages)
}

// includesBot matches a player by Bot ID and, for a nonnegative version number, by
// the exact release that played the game.
func includesBot(players []bz.Object, botID string, version int) bool {
	for _, player := range players {
		if player["bot_id"] == botID && (version < 0 || player["version"] == version) {
			return true
		}
	}
	return false
}

// Recent scans newest first. A zero count asks for the full scan within the
// page budget and propagates errors instead of returning partial evidence.
func Recent(client *bz.Client, count int, game bz.Object, botID string, version int, before string, maxPages int) (bz.Object, error) {
	matches := []bz.Object{}
	sources := []string{}
	seen := map[string]bool{}
	cursors := map[string]bool{}
	cursor, reason := before, ""
	var warning any
	var limit bz.Object
	for reason == "" {
		cursors[cursor] = true
		rows, next, source, err := publicTable(client, cursor, game)
		if err != nil {
			if len(sources) == 0 || count == 0 {
				return nil, err
			}
			reason = "interrupted"
			if bz.ErrorCode(err) == "RATE_LIMITED" {
				reason = "rate_limited"
				limit = bz.ErrorInfo(err)
			}
			warning = bz.Report(err)["message"]
			break
		}
		sources = append(sources, source)
		for i, row := range rows {
			matchID := row.String("match_id")
			if matchID == before || seen[matchID] {
				continue
			}
			seen[matchID] = true
			if game != nil && bz.Key(row.String("game")) != bz.Key(game.String("game")) {
				return nil, bz.Invalid("The match does not belong to the requested game.")
			}
			players := Players(row)
			if botID != "" && !includesBot(players, botID, version) {
				continue
			}
			row["selfplay"] = len(players) == 2 && players[0]["bot_id"] != nil && players[0]["bot_id"] == players[1]["bot_id"]
			matches = append(matches, row)
			if len(matches) == count {
				cursor = ""
				if i+1 < len(rows) || next != "" {
					cursor = matchID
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
		} else if maxPages > 0 && len(sources) >= maxPages {
			reason = "scan_limit"
		}
	}
	var requested any = count
	if count == 0 {
		requested = nil
	}
	return bz.Object{
		"sources":     sources,
		"fetched_at":  bz.Timestamp(),
		"requested":   requested,
		"scanned":     len(seen),
		"returned":    len(matches),
		"matches":     matches,
		"next_before": bz.OrNull(cursor),
		"stop_reason": reason,
		"warning":     warning,
	}.With(limit), nil
}
