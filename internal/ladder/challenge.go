package ladder

import (
	"context"
	"net/url"
	"slices"
	"time"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	matchdata "github.com/StarRainer/botzone-cli/internal/matches"
	ops "github.com/StarRainer/botzone-cli/internal/operations"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

// binding selects the account, Bot version, settings and opponent choice that must
// still match the challenge preview at submission time.
func binding(q Request, result bz.Object) bz.Object {
	me := result.Map("bot")
	plan := bz.Subset(me, "bot_id", "game_id", "version_id", "version", "simple_io", "persistent", "open_source")
	return plan.With(bz.Object{"action": q.Action, "account_id": me["author_id"], "choice": q.Choice})
}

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
		for _, r := range recent["matches"].([]bz.Object) {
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
	listedOpponent := players[1-seat]
	if proof["judge_error"] == true ||
		!bz.Same(listedOpponent["version"], opponent["version"]) ||
		listedOpponent["name"] != opponent["name"] || listedOpponent["author"] != opponent["author"] ||
		(replayOpponent["player_id"] != nil && replayOpponent["player_id"] != opponent["version_id"]) ||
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

// transition appends a challenge event to the local journal.
// A failed append leaves the outcome uncertain and must
// not trigger another submission.
func transition(dir string, record bz.Object, event string, changes bz.Object) (bz.Object, error) {
	row, err := ops.AppendEvent(dir, event, record.Without("event", "utc", "format").With(changes))
	if err != nil {
		return nil, bz.Uncertain("Could not save challenge progress. Check local records and online status. Do not resubmit.")
	}
	return row, nil
}

// recentIDs returns the account's recent ladder match IDs for one Bot, which lets
// recovery identify entries added since submission.
func recentIDs(c *bz.Client, botID, accountID string) ([]string, error) {
	result, err := history(c, botID, accountID)
	if err != nil {
		return nil, err
	}
	return result["match_ids"].([]string), nil
}

// follow checks an existing challenge within the requested time limit.
// Without a receipt, new history entries are only possible matches and cannot
// establish success.
func follow(c *bz.Client, q Request, target ladderTarget, record bz.Object) (bz.Object, error) {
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

// next builds the verification command for this Bot without repeating the opponent
// choice or the original write approval.
func (q Request) next() []string {
	return []string{"botzone", "ladder", "challenge", q.BotID, "--reconcile"}
}

// submitChallenge rechecks the approved Bot and current opponent, saves the request
// and submits it once. A lost response leaves the request available for verification.
func submitChallenge(c *bz.Client, q Request, target ladderTarget) (bz.Object, error) {
	original := target.original
	if original["choice"] != q.Choice {
		return nil, bz.Invalid("The opponent selection differs from the preview. Preview again.")
	}
	journal, err := ops.Records(target.dir)
	if err != nil {
		return nil, err
	}
	requestID := original.String("request_id")
	if !ops.RequestID.MatchString(requestID) || journal[requestID] != nil {
		return nil, bz.Uncertain("This challenge request is invalid or already recorded. Do not resubmit.")
	}
	before, err := recentIDs(c, q.BotID, target.accountID)
	if err != nil {
		return nil, err
	}

	// A strategy may select a different opponent when the roster refreshes.
	// Reject version changes for any Bot already seen during this request.
	versions := map[string]string{original.String("opponent_id"): original.String("opponent_version_id")}
	var result, opponent bz.Object
	for attempt := 0; attempt < 2; attempt++ {
		if attempt == 1 {
			target.html, _, err = c.Listing(target.accountID)
			if err != nil {
				return nil, err
			}
		}
		result, err = opponents(c, target.html, target.accountID, q)
		if err != nil {
			return nil, err
		}
		if len(bz.Differences(binding(q, result), original)) != 0 {
			return nil, bz.Invalid("The account, game, Bot or version differs from the preview. Preview again.")
		}
		opponent = result.Map("selected")
		if opponent == nil {
			return result.With(bz.Object{
				"dry_run":   false,
				"ready":     false,
				"submitted": false,
				"event":     "not_submitted",
			}), nil
		}
		id, version := opponent.String("bot_id"), opponent.String("version_id")
		if prev, ok := versions[id]; ok && prev != version {
			return nil, bz.Invalid("The opponent's version has changed. Preview again.")
		}
		versions[id] = version
	}

	me := result.Map("bot")
	var strategy any = q.Choice
	if bz.ValidID(q.Choice) {
		strategy = nil
	}
	fields := bz.Object{
		"request_id": requestID,
		"bot":        me,
		"opponent":   opponent,
		"strategy":   strategy,
		"before":     before,
	}

	if err = opstate.Invalidate(target.path); err != nil {
		return nil, err
	}
	record, err := transition(target.dir, fields, "sending", nil)
	if err != nil {
		return nil, err
	}
	reply, err := c.Submit("/game/ranklist/match/"+q.BotID, url.Values{
		q.BotID:                   {"true"},
		opponent.String("bot_id"): {"true"},
	})
	if err != nil {
		switch bz.ErrorCode(err) {
		case "REJECTED":
			return transition(target.dir, record, "rejected", bz.Object{"submitted": false})
		case "RATE_LIMITED", "AUTH_REQUIRED":
			return nil, bz.Uncertain("Pause requests. Resume with --reconcile to verify the result. Do not resubmit.",
				bz.ErrorInfo(err), bz.Object{"next_command": q.next()})
		}
		out, followErr := follow(c, q, target, record)
		if followErr == nil && out["error_code"] == nil {
			out.With(bz.ErrorInfo(err))
			out["phase"] = "submit"
		}
		return out, followErr
	}

	matchID := reply.String("matchid")
	invalid := !bz.ValidID(matchID) || slices.Contains(before, matchID)
	for _, r := range journal {
		if r["match_id"] == matchID {
			invalid = true
		}
	}
	if invalid {
		out, err := follow(c, q, target, record)
		if err == nil {
			out["receipt_invalid"] = true
		}
		return out, err
	}
	row, err := transition(target.dir, record, "submitted", bz.Object{
		"submitted":        true,
		"match_id":         matchID,
		"source":           bz.Site + "/match/" + matchID,
		"ranked_confirmed": false,
	})
	if err != nil {
		return nil, err
	}
	return follow(c, q, target, row)
}

// Challenge submits at most once. Reconciliation checks the recorded request
// against match history without starting another match.
func Challenge(c *bz.Client, q Request) (bz.Object, error) {
	if q.Wait > 300 || (q.Wait != 0 && q.ApplyAccountID == "" && !q.Reconcile) {
		return nil, bz.Invalid("Use --wait only with --apply or --reconcile, up to 300 seconds.")
	}
	if q.Wait == 0 {
		q.Wait = 60
	}
	return withLadder(c, q, func(target ladderTarget) (bz.Object, error) {
		var result bz.Object
		var err error
		switch {
		case q.Reconcile:
			result, err = follow(c, q, target, target.original)
		case q.ApplyAccountID != "":
			result, err = submitChallenge(c, q, target)
		default:
			result, err = opponents(c, target.html, target.accountID, q)
			if err != nil {
				return nil, err
			}
			chosen := result.Map("selected")
			if chosen != nil {
				plan := binding(q, result).With(bz.Object{
					"request_id":          opstate.RandomKey(16),
					"opponent_id":         chosen["bot_id"],
					"opponent_version_id": chosen["version_id"],
				})
				if err = target.slot.Save(plan, ladderCompatible); err != nil {
					return nil, err
				}
			}
			return result.With(bz.Object{
				"account_id": target.accountID,
				"kind":       "manual_challenge",
				"dry_run":    true,
				"submitted":  false,
				"ready":      chosen != nil,
			}), nil
		}
		if err != nil {
			return nil, err
		}
		result = result.Without("before", "request_id").With(bz.Object{
			"action":     "challenge",
			"account_id": target.accountID,
			"bot_id":     q.BotID,
		})
		switch result.String("event") {
		case "uncertain", "submitted":
			result.With(bz.Object{"status": "pending", "next_command": q.next()})
			return nil, bz.Uncertain("Challenge outcome unknown. Verify later with --reconcile only. Do not resubmit.",
				bz.Object{"phase": "verify"}, result)
		case "rejected":
			return nil, bz.Issue("REJECTED", "submit", "Botzone explicitly rejected this challenge.",
				bz.Object{"status": "rejected"}, result)
		}
		return result, nil
	})
}
