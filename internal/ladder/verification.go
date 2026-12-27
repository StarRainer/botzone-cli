package ladder

import (
	"context"
	"slices"
	"time"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	matchdata "github.com/StarRainer/botzone-cli/internal/matches"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

// verifyChallenge looks up the receipt's match in ladder history, falling back to a
// public replay for an early result.
// A nil result without an error means the match is not ready to verify.
func verifyChallenge(c *bz.Client, q Request, accountID string, record bz.Object) (bz.Object, error) {
	matchID := record.String("match_id")
	me, opponent := record.Map("bot"), record.Map("opponent")
	if !bz.ValidID(matchID) || !bz.ValidID(opponent.String("bot_id")) ||
		!bz.ValidID(opponent.String("version_id")) || opponent["bot_id"] == me["bot_id"] {
		return nil, opstate.InvalidPending()
	}

	rows, err := historyRows(c, q.BotID, accountID)
	if err != nil {
		return nil, err
	}
	var row bz.Object
	for _, r := range rows {
		if r["match_id"] == matchID {
			if row != nil {
				return nil, bz.Invalid("The receipt matches multiple ladder entries.")
			}
			row = r
		}
	}
	ranked := row != nil
	if ranked {
		if row["status"] != "回放" {
			return nil, nil
		}
		if row["game_id"] != nil && row["game_id"] != me["game_id"] {
			return nil, bz.Invalid("The ladder match is for a different game.")
		}
		row.With(bz.Object{"game": me["game"], "status": "finished", "selfplay": false})
	} else {
		// A public replay can establish a result before the ladder lists it.
		// Only the ladder history can confirm that the result was ranked.
		recent, err := matchdata.Recent(c, 0, me, me.String("bot_id"), me.Int("version"), "", 1)
		if err != nil {
			return nil, err
		}
		for _, r := range recent.Objects("matches") {
			if r["match_id"] == matchID {
				row = r
				break
			}
		}
		if row == nil || matchdata.MatchStatus(row.String("status")) != "finished" {
			return nil, nil
		}
	}
	return verifyPlayers(c, row, me, opponent, ranked)
}

// verifyPlayers checks both Bots and their versions against the saved challenge and
// public replay before reporting the result from the challenger's seat.
func verifyPlayers(c *bz.Client, row, me, opponent bz.Object, ranked bool) (bz.Object, error) {
	players := matchdata.Players(row)
	if len(players) != 2 || players[0]["bot_id"] == players[1]["bot_id"] {
		return nil, bz.Invalid("The receipt does not match both Bots.")
	}
	for _, player := range players {
		expected := opponent
		if player["bot_id"] == me["bot_id"] {
			expected = me
		} else if player["bot_id"] != opponent["bot_id"] {
			return nil, bz.Invalid("The receipt does not match both Bots.")
		}
		if player["author_id"] != nil && player["author_id"] != expected["author_id"] {
			return nil, bz.Invalid("The match owner differs from the challenge record.")
		}
	}

	proof, err := matchdata.VerifyReplay(c, row, me)
	if err != nil {
		return nil, err
	}
	seats := proof["seats"].([]int)
	if len(seats) != 1 {
		return nil, bz.InvalidResponse()
	}
	seat := seats[0]
	replayOpponent := matchdata.Players(proof)[1-seat]
	replayVersionID := replayOpponent["player_id"]
	listedOpponent := players[1-seat]
	if proof["judge_error"] == true ||
		!bz.Same(listedOpponent["version"], opponent["version"]) ||
		listedOpponent["name"] != opponent["name"] || listedOpponent["author"] != opponent["author"] ||
		(replayVersionID != nil && replayVersionID != opponent["version_id"]) ||
		(replayOpponent["account_id"] != nil && replayOpponent["account_id"] != opponent["author_id"]) {
		return nil, bz.Invalid("The opponent version, account or final result does not match.")
	}
	return bz.Object{
		"finished":         true,
		"ranked_confirmed": ranked,
		"seat":             seat,
		"result":           matchdata.ResultFor(players, seat),
		"scores":           []any{players[0]["score"], players[1]["score"]},
	}, nil
}

// followChallenge checks the saved challenge without submitting. A sending
// event has no receipt, so possible matches are reported but never committed
// to the journal as a result.
func followChallenge(c *bz.Client, q Request, target ladderTarget, record bz.Object) (bz.Object, error) {
	if record["event"] == "verified" || record["event"] == "rejected" {
		return record, nil
	}
	ctx, cancel := context.WithTimeout(c.Ctx, time.Duration(q.Wait)*time.Second)
	defer cancel()
	probe := *c
	probe.Ctx = ctx

	// Without a receipt, new history entries are only leads for reconciliation.
	if record["event"] == "sending" {
		result := record.Clone().With(bz.Object{"event": "uncertain", "submitted": nil})
		ids, err := recentIDs(&probe, q.BotID, target.accountID)
		if err != nil {
			return result.With(bz.ErrorInfo(err)).With(bz.Object{
				"phase":   "verify",
				"warning": "Could not confirm the receipt or ladder record. Check later with --reconcile. Do not resubmit.",
			}), nil
		}
		unconfirmed := []string{}
		for _, id := range ids {
			if !containsID(record["before"], id) {
				unconfirmed = append(unconfirmed, id)
			}
		}
		return result.With(bz.Object{
			"unconfirmed_ids": unconfirmed,
			"warning":         "No verifiable receipt. Check the ladder history before starting another match.",
		}), nil
	}

	deadline, _ := ctx.Deadline()
	result := record.Clone()
	for {
		confirmed, err := verifyChallenge(&probe, q, target.accountID, record)
		if err != nil {
			return result.With(bz.ErrorInfo(err)).With(bz.Object{
				"phase":   "verify",
				"warning": "Receipt saved, but verification failed or was rate limited. Check later with --reconcile. Do not resubmit.",
			}), nil
		}
		if ctx.Err() != nil {
			return result, nil
		}
		if confirmed != nil {
			result.With(confirmed)
			if confirmed["ranked_confirmed"] == true {
				return transition(target.dir, result, "verified", nil)
			}
		}
		if time.Now().Add(5 * time.Second).After(deadline) {
			return result, nil
		}
		if err = probe.Sleep(5 * time.Second); err != nil {
			return result, nil
		}
	}
}

// containsID checks both in-memory string lists and arrays decoded from a saved JSON
// record for a match ID.
func containsID(list any, id string) bool {
	switch v := list.(type) {
	case []string:
		return slices.Contains(v, id)
	case []any:
		return slices.Contains(v, any(id))
	}
	return false
}
