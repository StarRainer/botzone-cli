package botzone

import (
	"net/url"
	"path/filepath"
	"strings"
)

type LadderRequest struct {
	Action, BotID, Choice, Game string
	Wait                        int
	AcceptScoreReset            bool
	WriteOptions
}
type ladderTarget struct {
	uid, html, dir, path string
	original             Object
	slot                 *preview
}

func (c *Client) historyRows(botID, uid string) ([]Object, error) {
	src, uid, e := c.listing(uid)
	if e != nil {
		return nil, e
	}
	bots, e := inventory(src)
	if e != nil {
		return nil, e
	}
	owned, e := singleBot(bots, botID)
	if e != nil {
		return nil, e
	}
	gid := owned.String("game_id")
	b, e := c.get("/mybots/detail/"+botID, true)
	if e != nil {
		return nil, e
	}
	doc, e := ParseObject(b)
	if e != nil {
		return nil, e
	}
	bot := doc.Map("bot")
	table, ok := doc["table"].(string)
	if !ok || doc["success"] != true || bot["_id"] != botID || bot.Map("user")["_id"] != uid {
		return nil, Invalid("Could not load your ladder history. Check your login.")
	}
	if id, ok := bot.Map("game")["_id"]; ok && id != gid {
		return nil, Invalid("Your Bot list and match history show different games.")
	}
	rows, _, e := matchTable(table, true)
	if e != nil {
		return nil, e
	}
	if strings.TrimSpace(table) != "" && len(rows) == 0 {
		return nil, Invalid("Unexpected ladder history table format.")
	}
	for _, r := range rows {
		if r["game_id"] != nil && r["game_id"] != gid {
			return nil, Invalid("The ladder match is for a different game.")
		}
		for _, p := range players(r) {
			if p["bot_id"] == botID && p["author_id"] != nil && p["author_id"] != uid {
				return nil, Invalid("The account in the ladder match does not match yours.")
			}
		}
	}
	return rows, nil
}
func (c *Client) History(botID string) (Object, error) {
	return c.history(botID, "")
}
func (c *Client) history(botID, uid string) (Object, error) {
	rows, e := c.historyRows(botID, uid)
	if e != nil {
		return nil, e
	}
	matches := []Object{}
	ids := []string{}
	seen := map[string]Object{}
	for _, r := range rows {
		p := players(r)
		seats := []int{}
		for i, v := range p {
			if v["bot_id"] == botID {
				seats = append(seats, i)
			}
		}
		if len(p) > 0 && len(seats) != 1 {
			return nil, Invalid("Could not uniquely identify your Bot in the ladder match.")
		}
		r["seat"] = nil
		r["result"] = nil
		if len(seats) == 1 {
			r["seat"] = seats[0]
			if r["status"] == "回放" {
				r["result"] = resultFor(p, seats[0])
			}
		}
		mid := r.String("match_id")
		if prior := seen[mid]; prior != nil {
			if !prior.Equal(r) {
				return nil, Invalid("Conflicting ladder records for the same match.")
			}
			continue
		}
		matches = append(matches, r)
		ids = append(ids, mid)
		seen[mid] = r
	}
	return Object{"bot_id": botID, "source": Site + "/mybots/detail/" + botID, "fetched_at": Timestamp(), "scope": "recent", "match_ids": ids, "matches": matches}, nil
}
func ladderCompatible(a, b Object) bool {
	for _, k := range []string{"version_id", "version", "game_id", "simple_io", "persistent", "open_source"} {
		if !same(a[k], b[k]) {
			return false
		}
	}
	return a["opponent_id"] != b["opponent_id"] || a["opponent_version_id"] == b["opponent_version_id"]
}
func (c *Client) withLadder(q LadderRequest, fn func(ladderTarget) (Object, error)) (Object, error) {
	if e := c.Persistent(); e != nil {
		return nil, e
	}
	x := ladderTarget{uid: q.Apply}
	var e error
	if x.uid == "" {
		x.html, x.uid, e = c.listing("")
		if e != nil {
			return nil, e
		}
	}
	x.dir, e = c.accountDirectory("ladder", x.uid)
	if e != nil {
		return nil, e
	}
	lock, e := exclusive(x.dir)
	if e != nil {
		return nil, e
	}
	defer lock.Close()
	botDir, e := c.accountDirectory("bot", x.uid)
	if e != nil {
		return nil, e
	}
	botLock, e := exclusive(botDir)
	if e != nil {
		return nil, e
	}
	defer botLock.Close()
	if q.Apply != "" {
		x.html, _, e = c.listing(x.uid)
		if e != nil {
			return nil, e
		}
	}
	if !q.Reconcile {
		bots, e := inventory(x.html)
		if e != nil {
			return nil, e
		}
		row, _ := singleBot(bots, q.BotID)
		if e = ensureAvailable(botDir, x.uid, q.BotID, row.String("game_id"), row.String("name"), ""); e != nil {
			return nil, e
		}
	}
	pending, e := unresolved(x.dir, x.uid)
	if e != nil {
		return nil, e
	}
	x.path = filepath.Join(x.dir, q.BotID+".json")
	if pending != nil {
		if !q.Reconcile || q.Action != pending.action || q.BotID != pending.botID {
			return nil, pending.problem()
		}
		x.original = pending.record
	} else if q.Reconcile {
		return nil, Invalid("No pending operation for this account and Bot. Check the original machine, session and target.")
	} else {
		x.slot, e = newPreview(x.path, x.uid, q.Action, orNull(q.Choice))
		if e != nil {
			return nil, e
		}
		if q.Apply != "" {
			x.original, e = x.slot.take("")
		} else {
			e = x.slot.begin(true)
		}
		if e != nil {
			return nil, e
		}
	}
	return fn(x)
}
func (c *Client) membership(src, uid string, q LadderRequest) (Object, Object, error) {
	bots, e := inventory(src)
	if e != nil {
		return nil, nil, e
	}
	if _, e = singleBot(bots, q.BotID); e != nil {
		return nil, nil, e
	}
	info, e := c.LadderStatus(q.BotID)
	if e != nil {
		return nil, nil, e
	}
	if info["author_id"] != uid || info["bot_id"] != q.BotID {
		return nil, nil, Invalid("The owner or Bot does not match. Ladder status was not changed.")
	}
	if e = checkListing(bots, info); e != nil {
		return nil, nil, e
	}
	if info["ranked"] == true && info["latest_on_ladder"] != true {
		return nil, nil, Invalid("The ranked version differs from the latest version. Check with status first.")
	}
	if q.Action == "join" && info["ranked"] == false {
		if info["disabled"] != false {
			return nil, nil, Invalid("Could not verify that this version is available.")
		}
		for _, other := range bots {
			if other["game_id"] == info["game_id"] && other["bot_id"] != q.BotID {
				live, e := c.publicBot(other.String("bot_id"), false)
				if e != nil {
					return nil, nil, e
				}
				if live["ranked"] == true {
					return nil, nil, Invalid("You already have another Bot on this game's ladder. Obtain permission before leaving.")
				}
			}
		}
	}
	plan := subset(info, "bot_id", "game_id", "game", "name", "version_id", "version", "ranked", "ranked_version_id", "simple_io", "persistent", "open_source")
	plan.With(Object{"action": q.Action, "account_id": uid})
	return plan, plan.Clone().With(subset(info, "rank", "score", "latest_on_ladder")), nil
}
func (c *Client) confirmSwitch(x ladderTarget, q LadderRequest, plan Object, path string) (Object, error) {
	if truth(plan["conflict"]) {
		return nil, Uncertain("The ladder receipt conflicts with the target. Verify manually. Do not resubmit.", Object{"error_code": "TARGET_CONFLICT", "status": "conflict"})
	}
	now, out, e := c.membership(x.html, x.uid, q)
	if e != nil {
		return nil, e
	}
	keys := []string{"account_id", "bot_id", "game_id", "version_id", "version", "simple_io", "persistent", "open_source"}
	if now["ranked"] != (q.Action == "join") || !subset(now, keys...).Equal(subset(plan, keys...)) {
		return nil, Uncertain("Could not verify ladder status for the original version. The record was kept. Do not toggle again.")
	}
	if e = RemoveFile(path); e != nil {
		return nil, e
	}
	return out.With(Object{"dry_run": false, "changed": true, "reconciled": q.Reconcile}), nil
}
func (c *Client) Membership(q LadderRequest) (Object, error) {
	if q.AcceptScoreReset && q.Apply == "" {
		return nil, Invalid("Use --accept-score-reset only with --apply ACCOUNT_ID.")
	}
	return c.withLadder(q, func(x ladderTarget) (Object, error) {
		path := filepath.Join(x.dir, "switch.json")
		if q.Reconcile {
			return c.confirmSwitch(x, q, x.original, path)
		}
		plan, result, e := c.membership(x.html, x.uid, q)
		if e != nil {
			return nil, e
		}
		desired := q.Action == "join"
		change := plan["ranked"] != desired
		if q.Apply != "" && !x.original.Equal(plan) {
			return nil, Invalid("The target, version or status differs from the preview. Preview again.")
		}
		if q.Apply == "" {
			if e = x.slot.save(plan, ladderCompatible); e != nil {
				return nil, e
			}
		}
		if q.Apply == "" || !change {
			return result.With(Object{"dry_run": q.Apply == "", "change_required": change, "changed": false, "score_reset_risk": change}), nil
		}
		if !q.AcceptScoreReset {
			return nil, Invalid("This may reset your score. Obtain explicit approval. Preview again before applying with --accept-score-reset.")
		}
		src, _, e := c.listing(x.uid)
		if e != nil {
			return nil, e
		}
		latest, _, e := c.membership(src, x.uid, q)
		if e != nil {
			return nil, e
		}
		if !latest.Equal(plan) {
			return nil, Invalid("Ladder status or target changed before submission. Check again.")
		}
		if e = invalidate(x.path); e != nil {
			return nil, e
		}
		if _, e = savePending(path, plan, nil); e != nil {
			return nil, e
		}
		phase, status := "submit", "pending"
		reply, e := c.submit("/mybots/rankbot", url.Values{"botid": {q.BotID}})
		if ErrorCode(e) == "REJECTED" {
			if err := RemoveFile(path); err != nil {
				return nil, err
			}
			return nil, e
		}
		if e == nil {
			switch {
			case receipt(reply, plan)["receipt_conflict"] == true:
				if _, e = savePending(path, plan.Clone().With(Object{"conflict": true}), nil); e != nil {
					return nil, e
				}
				e = Uncertain("The receipt does not match the target.", Object{"error_code": "TARGET_CONFLICT"})
				status = "conflict"
			case reply.Map("bot")["ranked"] != desired:
				e = Uncertain("The membership change is unconfirmed.")
			default:
				phase = "verify"
				x.html, _, e = c.listing(x.uid)
				if e == nil {
					var out Object
					out, e = c.confirmSwitch(x, q, plan, path)
					if e == nil {
						return out.With(Object{"previous_score": result["score"]}), nil
					}
				}
			}
		}
		return nil, Uncertain("Ladder status is unconfirmed. Verify the pending change with --reconcile. Do not resubmit.", ErrorInfo(e), Object{"action": q.Action, "phase": phase, "status": status, "account_id": x.uid, "bot_id": q.BotID, "next_command": []string{"botzone", "ladder", q.Action, q.BotID, "--reconcile"}})
	})
}
