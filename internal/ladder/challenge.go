package ladder

import (
	"net/url"
	"slices"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	ops "github.com/StarRainer/botzone-cli/internal/operations"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

// challengeBinding selects the account, Bot version, settings and opponent
// choice that must still match the preview at submission time.
func challengeBinding(q Request, result bz.Object) bz.Object {
	me := result.Map("bot")
	plan := bz.Subset(me, "bot_id", "game_id", "version_id", "version", "simple_io", "persistent", "open_source")
	return plan.With(bz.Object{"action": q.Action, "account_id": me["author_id"], "choice": q.Choice})
}

// transition appends a challenge event to the local journal. A failed append
// leaves the outcome uncertain and must not trigger another submission.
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

// reconcileCommand omits the opponent choice and original approval so
// recovery can only inspect the recorded request.
func (q Request) reconcileCommand() []string {
	return []string{"botzone", "ladder", "challenge", q.BotID, "--reconcile"}
}

// recheckOpponent validates a refreshed roster and verifies the selection
// again before the write. A strategy may select a new opponent, but each
// previously observed Bot must keep its original version.
func recheckOpponent(c *bz.Client, q Request, target ladderTarget) (bz.Object, error) {
	approved := target.approvedPlan
	versions := map[string]string{approved.String("opponent_id"): approved.String("opponent_version_id")}
	var result bz.Object
	var err error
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
		if len(bz.Differences(challengeBinding(q, result), approved)) != 0 {
			return nil, bz.Invalid("The account, game, Bot or version differs from the preview. Preview again.")
		}
		opponent := result.Map("selected")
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

	return result, nil
}

// challengeFailure reports an explicit rejection or retains the sending record
// for reconciliation. Unknown delivery must never trigger a second submission.
func challengeFailure(c *bz.Client, q Request, target ladderTarget, record bz.Object, err error) (bz.Object, error) {
	switch bz.ErrorCode(err) {
	case "REJECTED":
		return transition(target.dir, record, "rejected", bz.Object{"submitted": false})
	case "RATE_LIMITED", "AUTH_REQUIRED":
		return nil, bz.Uncertain("Pause requests. Resume with --reconcile to verify the result. Do not resubmit.",
			bz.ErrorInfo(err), bz.Object{"next_command": q.reconcileCommand()})
	}
	out, followErr := followChallenge(c, q, target, record)
	if followErr == nil && out["error_code"] == nil {
		out.With(bz.ErrorInfo(err))
		out["phase"] = "submit"
	}
	return out, followErr
}

// newMatchID requires a match absent from both the preceding ladder history
// and receipts already attributed to other requests.
func newMatchID(id string, before []string, journal map[string]bz.Object) bool {
	if !bz.ValidID(id) || slices.Contains(before, id) {
		return false
	}
	for _, record := range journal {
		if record["match_id"] == id {
			return false
		}
	}
	return true
}

// submitChallenge rechecks the approved Bot and current opponent, saves the request
// and submits it once. A lost response leaves the request available for verification.
func submitChallenge(c *bz.Client, q Request, target ladderTarget) (bz.Object, error) {
	approved := target.approvedPlan
	if approved["choice"] != q.Choice {
		return nil, bz.Invalid("The opponent selection differs from the preview. Preview again.")
	}
	journal, err := ops.Records(target.dir)
	if err != nil {
		return nil, err
	}
	requestID := approved.String("request_id")
	if !ops.RequestID.MatchString(requestID) || journal[requestID] != nil {
		return nil, bz.Uncertain("This challenge request is invalid or already recorded. Do not resubmit.")
	}
	before, err := recentIDs(c, q.BotID, target.accountID)
	if err != nil {
		return nil, err
	}

	result, err := recheckOpponent(c, q, target)
	if err != nil || result.Map("selected") == nil {
		return result, err
	}
	opponent := result.Map("selected")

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
		return challengeFailure(c, q, target, record, err)
	}

	matchID := reply.String("matchid")
	if !newMatchID(matchID, before, journal) {
		out, err := followChallenge(c, q, target, record)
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
	return followChallenge(c, q, target, row)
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
			result, err = followChallenge(c, q, target, target.pendingRecord)
		case q.ApplyAccountID != "":
			result, err = submitChallenge(c, q, target)
		default:
			result, err = opponents(c, target.html, target.accountID, q)
			if err != nil {
				return nil, err
			}
			chosen := result.Map("selected")
			if chosen != nil {
				plan := challengeBinding(q, result).With(bz.Object{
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
			result.With(bz.Object{"status": "pending", "next_command": q.reconcileCommand()})
			return nil, bz.Uncertain("Challenge outcome unknown. Verify later with --reconcile only. Do not resubmit.",
				bz.Object{"phase": "verify"}, result)
		case "rejected":
			return nil, bz.Issue("REJECTED", "submit", "Botzone explicitly rejected this challenge.",
				bz.Object{"status": "rejected"}, result)
		}
		return result, nil
	})
}
