package ladder

import (
	"strings"

	"github.com/StarRainer/botzone-cli/internal/bot/query"
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	matchdata "github.com/StarRainer/botzone-cli/internal/matches"
)

// historyRows checks the signed-in owner's listing, Bot details and game before
// returning rows from the private ladder history.
func historyRows(c *bz.Client, botID, accountID string) ([]bz.Object, error) {
	src, accountID, err := c.Listing(accountID)
	if err != nil {
		return nil, err
	}
	bots, err := query.Inventory(src)
	if err != nil {
		return nil, err
	}
	owned, err := query.SingleBot(bots, botID)
	if err != nil {
		return nil, err
	}
	gameID := owned.String("game_id")
	body, err := c.Get("/mybots/detail/"+botID, true)
	if err != nil {
		return nil, err
	}
	response, err := bz.ParseObject(body)
	if err != nil {
		return nil, err
	}
	bot := response.Map("bot")
	table, ok := response["table"].(string)
	if !ok || response["success"] != true || bot["_id"] != botID || bot.Map("user")["_id"] != accountID {
		return nil, bz.Invalid("Could not load your ladder history. Check your login.")
	}
	if id, ok := bot.Map("game")["_id"]; ok && id != gameID {
		return nil, bz.Invalid("Your Bot list and match history show different games.")
	}
	rows, _, err := matchdata.MatchTable(table, true)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(table) != "" && len(rows) == 0 {
		return nil, bz.Invalid("Unexpected ladder history table format.")
	}
	for _, row := range rows {
		if row["game_id"] != nil && row["game_id"] != gameID {
			return nil, bz.Invalid("The ladder match is for a different game.")
		}
		for _, player := range matchdata.Players(row) {
			if player["bot_id"] == botID && player["author_id"] != nil && player["author_id"] != accountID {
				return nil, bz.Invalid("The account in the ladder match does not match yours.")
			}
		}
	}
	return rows, nil
}

// History returns recent ladder matches for one of the signed-in account's Bots.
func History(c *bz.Client, botID string) (bz.Object, error) {
	return history(c, botID, "")
}

// history deduplicates history by match ID and computes the outcome from the
// requested Bot's seat. Conflicting copies of a row invalidate the result.
func history(c *bz.Client, botID, accountID string) (bz.Object, error) {
	rows, err := historyRows(c, botID, accountID)
	if err != nil {
		return nil, err
	}
	matches := []bz.Object{}
	matchIDs := []string{}
	seen := map[string]bz.Object{}
	for _, row := range rows {
		players := matchdata.Players(row)
		seats := []int{}
		for i, player := range players {
			if player["bot_id"] == botID {
				seats = append(seats, i)
			}
		}
		if len(players) > 0 && len(seats) != 1 {
			return nil, bz.Invalid("Could not uniquely identify your Bot in the ladder match.")
		}
		row["seat"] = nil
		row["result"] = nil
		if len(seats) == 1 {
			row["seat"] = seats[0]
			if row["status"] == "回放" {
				row["result"] = matchdata.ResultFor(players, seats[0])
			}
		}
		matchID := row.String("match_id")
		if prior := seen[matchID]; prior != nil {
			if !prior.Equal(row) {
				return nil, bz.Invalid("Conflicting ladder records for the same match.")
			}
			continue
		}
		matches = append(matches, row)
		matchIDs = append(matchIDs, matchID)
		seen[matchID] = row
	}
	return bz.Object{
		"bot_id":     botID,
		"source":     bz.Site + "/mybots/detail/" + botID,
		"fetched_at": bz.Timestamp(),
		"scope":      "recent",
		"match_ids":  matchIDs,
		"matches":    matches,
	}, nil
}
