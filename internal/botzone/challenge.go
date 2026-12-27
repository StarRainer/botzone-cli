package botzone

import (
	"context"
	"net/url"
	"slices"
	"time"
)

func binding(q LadderRequest, result Object) Object {
	me := result.Map("bot")
	return subset(me, "bot_id", "game_id", "version_id", "version", "simple_io", "persistent", "open_source").With(Object{"action": q.Action, "account_id": me["author_id"], "choice": q.Choice})
}
func (c *Client) verifyChallenge(q LadderRequest, uid string, record Object) (Object, error) {
	mid, me, op := record.String("match_id"), record.Map("bot"), record.Map("opponent")
	if !ValidID(mid) || !ValidID(op.String("bot_id")) || !ValidID(op.String("version_id")) || op["bot_id"] == me["bot_id"] {
		return nil, invalidPending()
	}
	rows, e := c.historyRows(q.BotID, uid)
	if e != nil {
		return nil, e
	}
	var row Object
	for _, r := range rows {
		if r["match_id"] == mid {
			if row != nil {
				return nil, Invalid("The receipt matches multiple ladder entries.")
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
			return nil, Invalid("The ladder match is for a different game.")
		}
		row.With(Object{"game": me["game"], "status": "finished", "selfplay": false})
	} else {
		recent, e := c.recent(0, me, me.String("bot_id"), me.Int("version"), "", 1)
		if e != nil {
			return nil, e
		}
		for _, r := range recent["matches"].([]Object) {
			if r["match_id"] == mid {
				row = r
				break
			}
		}
		if row == nil || matchStatus(row.String("status")) != "finished" {
			return nil, nil
		}
	}
	p := players(row)
	if len(p) != 2 || p[0]["bot_id"] == p[1]["bot_id"] {
		return nil, Invalid("The receipt does not match both Bots.")
	}
	for _, v := range p {
		expected := op
		if v["bot_id"] == me["bot_id"] {
			expected = me
		} else if v["bot_id"] != op["bot_id"] {
			return nil, Invalid("The receipt does not match both Bots.")
		}
		if v["author_id"] != nil && v["author_id"] != expected["author_id"] {
			return nil, Invalid("The match owner differs from the challenge record.")
		}
	}
	proof, e := c.verifyReplay(row, me)
	if e != nil {
		return nil, e
	}
	seats := proof["seats"].([]int)
	if len(seats) != 1 {
		return nil, InvalidResponse()
	}
	seat := seats[0]
	other := players(proof)[1-seat]
	rival := p[1-seat]
	if proof["judge_error"] == true || !same(rival["version"], op["version"]) || rival["name"] != op["name"] || rival["author"] != op["author"] || other["player_id"] != nil && other["player_id"] != op["version_id"] || other["account_id"] != nil && other["account_id"] != op["author_id"] {
		return nil, Invalid("The opponent version, account or final result does not match.")
	}
	return Object{"finished": true, "ranked_confirmed": ranked, "seat": seat, "result": resultFor(p, seat), "scores": []any{p[0]["score"], p[1]["score"]}}, nil
}
func transition(dir string, record Object, event string, changes Object) (Object, error) {
	row, e := appendEvent(dir, event, record.Without("event", "utc", "format").With(changes))
	if e != nil {
		return nil, Uncertain("Could not save challenge progress. Check local records and online status. Do not resubmit.")
	}
	return row, nil
}
func (c *Client) recentIDs(botID, uid string) ([]string, error) {
	result, e := c.history(botID, uid)
	if e != nil {
		return nil, e
	}
	return result["match_ids"].([]string), nil
}
func (c *Client) follow(q LadderRequest, x ladderTarget, record Object) (Object, error) {
	if record["event"] == "verified" || record["event"] == "rejected" {
		return record, nil
	}
	ctx, cancel := context.WithTimeout(c.Ctx, time.Duration(q.Wait)*time.Second)
	defer cancel()
	probe := *c
	probe.Ctx = ctx
	if record["event"] == "sending" {
		result := record.Clone().With(Object{"event": "uncertain", "submitted": nil})
		ids, e := probe.recentIDs(q.BotID, x.uid)
		if e != nil {
			return result.With(ErrorInfo(e)).With(Object{"phase": "verify", "warning": "Could not confirm the receipt or ladder record. Check later with --reconcile. Do not resubmit."}), nil
		}
		extra := []string{}
		for _, id := range ids {
			if !containsID(record["before"], id) {
				extra = append(extra, id)
			}
		}
		return result.With(Object{"unconfirmed_ids": extra, "warning": "No verifiable receipt. Check the ladder history before starting another match."}), nil
	}
	deadline, _ := ctx.Deadline()
	result := record.Clone()
	for {
		confirmed, e := probe.verifyChallenge(q, x.uid, record)
		if e != nil {
			return result.With(ErrorInfo(e)).With(Object{"phase": "verify", "warning": "Receipt saved, but verification failed or was rate limited. Check later with --reconcile. Do not resubmit."}), nil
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
		if e = probe.sleep(5 * time.Second); e != nil {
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
func (q LadderRequest) next() []string {
	return []string{"botzone", "ladder", "challenge", q.BotID, "--reconcile"}
}
func (c *Client) submitChallenge(q LadderRequest, x ladderTarget) (Object, error) {
	original := x.original
	if original["choice"] != q.Choice {
		return nil, Invalid("The opponent selection differs from the preview. Preview again.")
	}
	journal, e := records(x.dir)
	if e != nil {
		return nil, e
	}
	request := original.String("request_id")
	if !requestID.MatchString(request) || journal[request] != nil {
		return nil, Uncertain("This challenge request is invalid or already recorded. Do not resubmit.")
	}
	before, e := c.recentIDs(q.BotID, x.uid)
	if e != nil {
		return nil, e
	}
	versions := map[string]string{original.String("opponent_id"): original.String("opponent_version_id")}
	var result, op Object
	for attempt := 0; attempt < 2; attempt++ {
		if attempt == 1 {
			x.html, _, e = c.listing(x.uid)
			if e != nil {
				return nil, e
			}
		}
		result, e = c.opponents(x.html, x.uid, q)
		if e != nil {
			return nil, e
		}
		if len(differences(binding(q, result), original)) != 0 {
			return nil, Invalid("The account, game, Bot or version differs from the preview. Preview again.")
		}
		op = result.Map("selected")
		if op == nil {
			return result.With(Object{"dry_run": false, "ready": false, "submitted": false, "event": "not_submitted"}), nil
		}
		id, version := op.String("bot_id"), op.String("version_id")
		if prev, ok := versions[id]; ok && prev != version {
			return nil, Invalid("The opponent's version has changed. Preview again.")
		}
		versions[id] = version
	}
	me := result.Map("bot")
	var strategy any = q.Choice
	if ValidID(q.Choice) {
		strategy = nil
	}
	fields := Object{"request_id": request, "bot": me, "opponent": op, "strategy": strategy, "before": before}
	if e = invalidate(x.path); e != nil {
		return nil, e
	}
	record, e := transition(x.dir, fields, "sending", nil)
	if e != nil {
		return nil, e
	}
	reply, e := c.submit("/game/ranklist/match/"+q.BotID, url.Values{q.BotID: {"true"}, op.String("bot_id"): {"true"}})
	if e != nil {
		switch ErrorCode(e) {
		case "REJECTED":
			return transition(x.dir, record, "rejected", Object{"submitted": false})
		case "RATE_LIMITED", "AUTH_REQUIRED":
			return nil, Uncertain("Pause requests. Resume with --reconcile to verify the result. Do not resubmit.", ErrorInfo(e), Object{"next_command": q.next()})
		}
		out, err := c.follow(q, x, record)
		if err == nil && out["error_code"] == nil {
			out.With(ErrorInfo(e))
			out["phase"] = "submit"
		}
		return out, err
	}
	mid := reply.String("matchid")
	invalid := !ValidID(mid) || slices.Contains(before, mid)
	for _, r := range journal {
		if r["match_id"] == mid {
			invalid = true
		}
	}
	if invalid {
		out, e := c.follow(q, x, record)
		if e == nil {
			out["receipt_invalid"] = true
		}
		return out, e
	}
	row, e := transition(x.dir, record, "submitted", Object{"submitted": true, "match_id": mid, "source": Site + "/match/" + mid, "ranked_confirmed": false})
	if e != nil {
		return nil, e
	}
	return c.follow(q, x, row)
}
func (c *Client) Challenge(q LadderRequest) (Object, error) {
	if q.Wait > 300 || q.Wait != 0 && q.Apply == "" && !q.Reconcile {
		return nil, Invalid("Use --wait only with --apply or --reconcile, up to 300 seconds.")
	}
	if q.Wait == 0 {
		q.Wait = 60
	}
	return c.withLadder(q, func(x ladderTarget) (Object, error) {
		var result Object
		var e error
		switch {
		case q.Reconcile:
			result, e = c.follow(q, x, x.original)
		case q.Apply != "":
			result, e = c.submitChallenge(q, x)
		default:
			result, e = c.opponents(x.html, x.uid, q)
			if e != nil {
				return nil, e
			}
			chosen := result.Map("selected")
			if chosen != nil {
				plan := binding(q, result).With(Object{"request_id": randomKey(16), "opponent_id": chosen["bot_id"], "opponent_version_id": chosen["version_id"]})
				if e = x.slot.save(plan, ladderCompatible); e != nil {
					return nil, e
				}
			}
			return result.With(Object{"account_id": x.uid, "kind": "manual_challenge", "dry_run": true, "submitted": false, "ready": chosen != nil}), nil
		}
		if e != nil {
			return nil, e
		}
		result = result.Without("before", "request_id").With(Object{"action": "challenge", "account_id": x.uid, "bot_id": q.BotID})
		switch result.String("event") {
		case "uncertain", "submitted":
			result.With(Object{"status": "pending", "next_command": q.next()})
			return nil, Uncertain("Challenge outcome unknown. Verify later with --reconcile only. Do not resubmit.", Object{"phase": "verify"}, result)
		case "rejected":
			return nil, Issue("REJECTED", "submit", "Botzone explicitly rejected this challenge.", Object{"status": "rejected"}, result)
		}
		return result, nil
	})
}
