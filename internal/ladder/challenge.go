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

func binding(q Request, result bz.Object) bz.Object {
	me := result.Map("bot")
	return bz.Subset(me, "bot_id", "game_id", "version_id", "version", "simple_io", "persistent", "open_source").With(bz.Object{"action": q.Action, "account_id": me["author_id"], "choice": q.Choice})
}

func verifyChallenge(c *bz.Client, q Request, uid string, record bz.Object) (bz.Object, error) {
	mid, me, op := record.String("match_id"), record.Map("bot"), record.Map("opponent")
	if !bz.ValidID(mid) || !bz.ValidID(op.String("bot_id")) || !bz.ValidID(op.String("version_id")) || op["bot_id"] == me["bot_id"] {
		return nil, opstate.InvalidPending()
	}
	rows, e := historyRows(c, q.BotID, uid)
	if e != nil {
		return nil, e
	}
	var row bz.Object
	for _, r := range rows {
		if r["match_id"] == mid {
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
		recent, e := matchdata.Recent(c, 0, me, me.String("bot_id"), me.Int("version"), "", 1)
		if e != nil {
			return nil, e
		}
		for _, r := range recent["matches"].([]bz.Object) {
			if r["match_id"] == mid {
				row = r
				break
			}
		}
		if row == nil || matchdata.MatchStatus(row.String("status")) != "finished" {
			return nil, nil
		}
	}
	p := matchdata.Players(row)
	if len(p) != 2 || p[0]["bot_id"] == p[1]["bot_id"] {
		return nil, bz.Invalid("The receipt does not match both Bots.")
	}
	for _, v := range p {
		expected := op
		if v["bot_id"] == me["bot_id"] {
			expected = me
		} else if v["bot_id"] != op["bot_id"] {
			return nil, bz.Invalid("The receipt does not match both Bots.")
		}
		if v["author_id"] != nil && v["author_id"] != expected["author_id"] {
			return nil, bz.Invalid("The match owner differs from the challenge record.")
		}
	}
	proof, e := matchdata.VerifyReplay(c, row, me)
	if e != nil {
		return nil, e
	}
	seats := proof["seats"].([]int)
	if len(seats) != 1 {
		return nil, bz.InvalidResponse()
	}
	seat := seats[0]
	other := matchdata.Players(proof)[1-seat]
	rival := p[1-seat]
	if proof["judge_error"] == true || !bz.Same(rival["version"], op["version"]) || rival["name"] != op["name"] || rival["author"] != op["author"] || other["player_id"] != nil && other["player_id"] != op["version_id"] || other["account_id"] != nil && other["account_id"] != op["author_id"] {
		return nil, bz.Invalid("The opponent version, account or final result does not match.")
	}
	return bz.Object{"finished": true, "ranked_confirmed": ranked, "seat": seat, "result": matchdata.ResultFor(p, seat), "scores": []any{p[0]["score"], p[1]["score"]}}, nil
}

func transition(dir string, record bz.Object, event string, changes bz.Object) (bz.Object, error) {
	row, e := ops.AppendEvent(dir, event, record.Without("event", "utc", "format").With(changes))
	if e != nil {
		return nil, bz.Uncertain("Could not save challenge progress. Check local records and online status. Do not resubmit.")
	}
	return row, nil
}

func recentIDs(c *bz.Client, botID, uid string) ([]string, error) {
	result, e := history(c, botID, uid)
	if e != nil {
		return nil, e
	}
	return result["match_ids"].([]string), nil
}

func follow(c *bz.Client, q Request, x ladderTarget, record bz.Object) (bz.Object, error) {
	if record["event"] == "verified" || record["event"] == "rejected" {
		return record, nil
	}
	ctx, cancel := context.WithTimeout(c.Ctx, time.Duration(q.Wait)*time.Second)
	defer cancel()
	probe := *c
	probe.Ctx = ctx
	if record["event"] == "sending" {
		result := record.Clone().With(bz.Object{"event": "uncertain", "submitted": nil})
		ids, e := recentIDs(&probe, q.BotID, x.uid)
		if e != nil {
			return result.With(bz.ErrorInfo(e)).With(bz.Object{"phase": "verify", "warning": "Could not confirm the receipt or ladder record. Check later with --reconcile. Do not resubmit."}), nil
		}
		extra := []string{}
		for _, id := range ids {
			if !containsID(record["before"], id) {
				extra = append(extra, id)
			}
		}
		return result.With(bz.Object{"unconfirmed_ids": extra, "warning": "No verifiable receipt. Check the ladder history before starting another match."}), nil
	}
	deadline, _ := ctx.Deadline()
	result := record.Clone()
	for {
		confirmed, e := verifyChallenge(&probe, q, x.uid, record)
		if e != nil {
			return result.With(bz.ErrorInfo(e)).With(bz.Object{"phase": "verify", "warning": "Receipt saved, but verification failed or was rate limited. Check later with --reconcile. Do not resubmit."}), nil
		}
		if ctx.Err() != nil {
			return result, nil
		}
		if confirmed != nil {
			result.With(confirmed)
			if confirmed["ranked_confirmed"] == true {
				return transition(x.dir, result, "verified", nil)
			}
		}
		if time.Now().Add(5 * time.Second).After(deadline) {
			return result, nil
		}
		if e = probe.Sleep(5 * time.Second); e != nil {
			return result, nil
		}
	}
}

func containsID(list any, id string) bool {
	switch v := list.(type) {
	case []string:
		return slices.Contains(v, id)
	case []any:
		return slices.Contains(v, any(id))
	}
	return false
}

func (q Request) next() []string {
	return []string{"botzone", "ladder", "challenge", q.BotID, "--reconcile"}
}

func submitChallenge(c *bz.Client, q Request, x ladderTarget) (bz.Object, error) {
	original := x.original
	if original["choice"] != q.Choice {
		return nil, bz.Invalid("The opponent selection differs from the preview. Preview again.")
	}
	journal, e := ops.Records(x.dir)
	if e != nil {
		return nil, e
	}
	request := original.String("request_id")
	if !ops.RequestID.MatchString(request) || journal[request] != nil {
		return nil, bz.Uncertain("This challenge request is invalid or already recorded. Do not resubmit.")
	}
	before, e := recentIDs(c, q.BotID, x.uid)
	if e != nil {
		return nil, e
	}
	versions := map[string]string{original.String("opponent_id"): original.String("opponent_version_id")}
	var result, op bz.Object
	for attempt := 0; attempt < 2; attempt++ {
		if attempt == 1 {
			x.html, _, e = c.Listing(x.uid)
			if e != nil {
				return nil, e
			}
		}
		result, e = opponents(c, x.html, x.uid, q)
		if e != nil {
			return nil, e
		}
		if len(bz.Differences(binding(q, result), original)) != 0 {
			return nil, bz.Invalid("The account, game, Bot or version differs from the preview. Preview again.")
		}
		op = result.Map("selected")
		if op == nil {
			return result.With(bz.Object{"dry_run": false, "ready": false, "submitted": false, "event": "not_submitted"}), nil
		}
		id, version := op.String("bot_id"), op.String("version_id")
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
	fields := bz.Object{"request_id": request, "bot": me, "opponent": op, "strategy": strategy, "before": before}
	if e = opstate.Invalidate(x.path); e != nil {
		return nil, e
	}
	record, e := transition(x.dir, fields, "sending", nil)
	if e != nil {
		return nil, e
	}
	reply, e := c.Submit("/game/ranklist/match/"+q.BotID, url.Values{q.BotID: {"true"}, op.String("bot_id"): {"true"}})
	if e != nil {
		switch bz.ErrorCode(e) {
		case "REJECTED":
			return transition(x.dir, record, "rejected", bz.Object{"submitted": false})
		case "RATE_LIMITED", "AUTH_REQUIRED":
			return nil, bz.Uncertain("Pause requests. Resume with --reconcile to verify the result. Do not resubmit.", bz.ErrorInfo(e), bz.Object{"next_command": q.next()})
		}
		out, err := follow(c, q, x, record)
		if err == nil && out["error_code"] == nil {
			out.With(bz.ErrorInfo(e))
			out["phase"] = "submit"
		}
		return out, err
	}
	mid := reply.String("matchid")
	invalid := !bz.ValidID(mid) || slices.Contains(before, mid)
	for _, r := range journal {
		if r["match_id"] == mid {
			invalid = true
		}
	}
	if invalid {
		out, e := follow(c, q, x, record)
		if e == nil {
			out["receipt_invalid"] = true
		}
		return out, e
	}
	row, e := transition(x.dir, record, "submitted", bz.Object{"submitted": true, "match_id": mid, "source": bz.Site + "/match/" + mid, "ranked_confirmed": false})
	if e != nil {
		return nil, e
	}
	return follow(c, q, x, row)
}

func Challenge(c *bz.Client, q Request) (bz.Object, error) {
	if q.Wait > 300 || q.Wait != 0 && q.Apply == "" && !q.Reconcile {
		return nil, bz.Invalid("Use --wait only with --apply or --reconcile, up to 300 seconds.")
	}
	if q.Wait == 0 {
		q.Wait = 60
	}
	return withLadder(c, q, func(x ladderTarget) (bz.Object, error) {
		var result bz.Object
		var e error
		switch {
		case q.Reconcile:
			result, e = follow(c, q, x, x.original)
		case q.Apply != "":
			result, e = submitChallenge(c, q, x)
		default:
			result, e = opponents(c, x.html, x.uid, q)
			if e != nil {
				return nil, e
			}
			chosen := result.Map("selected")
			if chosen != nil {
				plan := binding(q, result).With(bz.Object{"request_id": opstate.RandomKey(16), "opponent_id": chosen["bot_id"], "opponent_version_id": chosen["version_id"]})
				if e = x.slot.Save(plan, ladderCompatible); e != nil {
					return nil, e
				}
			}
			return result.With(bz.Object{"account_id": x.uid, "kind": "manual_challenge", "dry_run": true, "submitted": false, "ready": chosen != nil}), nil
		}
		if e != nil {
			return nil, e
		}
		result = result.Without("before", "request_id").With(bz.Object{"action": "challenge", "account_id": x.uid, "bot_id": q.BotID})
		switch result.String("event") {
		case "uncertain", "submitted":
			result.With(bz.Object{"status": "pending", "next_command": q.next()})
			return nil, bz.Uncertain("Challenge outcome unknown. Verify later with --reconcile only. Do not resubmit.", bz.Object{"phase": "verify"}, result)
		case "rejected":
			return nil, bz.Issue("REJECTED", "submit", "Botzone explicitly rejected this challenge.", bz.Object{"status": "rejected"}, result)
		}
		return result, nil
	})
}
