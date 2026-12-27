package ladder

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/StarRainer/botzone-cli/internal/bot/query"
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	games "github.com/StarRainer/botzone-cli/internal/game"
)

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

// resolveRankedBot resolves the account's Bot from an ID or game filter and requires a unique
// match whose live rank and version agree with the listing.
func resolveRankedBot(c *bz.Client, src, accountID string, q Request) (bz.Object, error) {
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

// chooseOpponent selects an eligible opponent by ID or rank strategy, using live ranks to
// break score ties. A nil result without an error means no candidate matched.
func chooseOpponent(c *bz.Client, me bz.Object, rows []bz.Object, choice string) (bz.Object, error) {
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
	me, err := resolveRankedBot(c, src, accountID, q)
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
		selected, err := chooseOpponent(c, me, result.Objects("candidates"), q.Choice)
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
