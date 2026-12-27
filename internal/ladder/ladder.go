package ladder

import (
	"net/url"
	"path/filepath"
	"strings"

	"github.com/StarRainer/botzone-cli/internal/bot/query"
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	matchdata "github.com/StarRainer/botzone-cli/internal/matches"
	ops "github.com/StarRainer/botzone-cli/internal/operations"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

type Request struct {
	Action, BotID, Choice, Game string
	Wait                        int
	AcceptScoreReset            bool
	opstate.WriteOptions
}

type ladderTarget struct {
	uid, html, dir, path string
	original             bz.Object
	slot                 *opstate.Preview
}

func historyRows(c *bz.Client, botID, uid string) ([]bz.Object, error) {
	src, uid, e := c.Listing(uid)
	if e != nil {
		return nil, e
	}
	bots, e := query.Inventory(src)
	if e != nil {
		return nil, e
	}
	owned, e := query.SingleBot(bots, botID)
	if e != nil {
		return nil, e
	}
	gid := owned.String("game_id")
	b, e := c.Get("/mybots/detail/"+botID, true)
	if e != nil {
		return nil, e
	}
	doc, e := bz.ParseObject(b)
	if e != nil {
		return nil, e
	}
	bot := doc.Map("bot")
	table, ok := doc["table"].(string)
	if !ok || doc["success"] != true || bot["_id"] != botID || bot.Map("user")["_id"] != uid {
		return nil, bz.Invalid("Could not load your ladder history. Check your login.")
	}
	if id, ok := bot.Map("game")["_id"]; ok && id != gid {
		return nil, bz.Invalid("Your Bot list and match history show different games.")
	}
	rows, _, e := matchdata.MatchTable(table, true)
	if e != nil {
		return nil, e
	}
	if strings.TrimSpace(table) != "" && len(rows) == 0 {
		return nil, bz.Invalid("Unexpected ladder history table format.")
	}
	for _, r := range rows {
		if r["game_id"] != nil && r["game_id"] != gid {
			return nil, bz.Invalid("The ladder match is for a different game.")
		}
		for _, p := range matchdata.Players(r) {
			if p["bot_id"] == botID && p["author_id"] != nil && p["author_id"] != uid {
				return nil, bz.Invalid("The account in the ladder match does not match yours.")
			}
		}
	}
	return rows, nil
}

func History(c *bz.Client, botID string) (bz.Object, error) {
	return history(c, botID, "")
}

func history(c *bz.Client, botID, uid string) (bz.Object, error) {
	rows, e := historyRows(c, botID, uid)
	if e != nil {
		return nil, e
	}
	matches := []bz.Object{}
	ids := []string{}
	seen := map[string]bz.Object{}
	for _, r := range rows {
		p := matchdata.Players(r)
		seats := []int{}
		for i, v := range p {
			if v["bot_id"] == botID {
				seats = append(seats, i)
			}
		}
		if len(p) > 0 && len(seats) != 1 {
			return nil, bz.Invalid("Could not uniquely identify your Bot in the ladder match.")
		}
		r["seat"] = nil
		r["result"] = nil
		if len(seats) == 1 {
			r["seat"] = seats[0]
			if r["status"] == "回放" {
				r["result"] = matchdata.ResultFor(p, seats[0])
			}
		}
		mid := r.String("match_id")
		if prior := seen[mid]; prior != nil {
			if !prior.Equal(r) {
				return nil, bz.Invalid("Conflicting ladder records for the same match.")
			}
			continue
		}
		matches = append(matches, r)
		ids = append(ids, mid)
		seen[mid] = r
	}
	return bz.Object{"bot_id": botID, "source": bz.Site + "/mybots/detail/" + botID, "fetched_at": bz.Timestamp(), "scope": "recent", "match_ids": ids, "matches": matches}, nil
}

func ladderCompatible(a, b bz.Object) bool {
	for _, k := range []string{"version_id", "version", "game_id", "simple_io", "persistent", "open_source"} {
		if !bz.Same(a[k], b[k]) {
			return false
		}
	}
	return a["opponent_id"] != b["opponent_id"] || a["opponent_version_id"] == b["opponent_version_id"]
}

func withLadder(c *bz.Client, q Request, fn func(ladderTarget) (bz.Object, error)) (bz.Object, error) {
	if e := c.Persistent(); e != nil {
		return nil, e
	}
	x := ladderTarget{uid: q.Apply}
	var e error
	if x.uid == "" {
		x.html, x.uid, e = c.Listing("")
		if e != nil {
			return nil, e
		}
	}
	x.dir, e = c.AccountDirectory("ladder", x.uid)
	if e != nil {
		return nil, e
	}
	lock, e := opstate.Exclusive(x.dir)
	if e != nil {
		return nil, e
	}
	defer lock.Close()
	botDir, e := c.AccountDirectory("bot", x.uid)
	if e != nil {
		return nil, e
	}
	botLock, e := opstate.Exclusive(botDir)
	if e != nil {
		return nil, e
	}
	defer botLock.Close()
	if q.Apply != "" {
		x.html, _, e = c.Listing(x.uid)
		if e != nil {
			return nil, e
		}
	}
	if !q.Reconcile {
		bots, e := query.Inventory(x.html)
		if e != nil {
			return nil, e
		}
		row, _ := query.SingleBot(bots, q.BotID)
		if e = ops.EnsureAvailable(botDir, x.uid, q.BotID, row.String("game_id"), row.String("name"), ""); e != nil {
			return nil, e
		}
	}
	pending, e := ops.Unresolved(x.dir, x.uid)
	if e != nil {
		return nil, e
	}
	x.path = filepath.Join(x.dir, q.BotID+".json")
	if pending != nil {
		if !q.Reconcile || q.Action != pending.Action || q.BotID != pending.BotID {
			return nil, pending.Problem()
		}
		x.original = pending.Record
	} else if q.Reconcile {
		return nil, bz.Invalid("No pending operation for this account and Bot. Check the original machine, session and target.")
	} else {
		x.slot, e = opstate.NewPreview(x.path, x.uid, q.Action, bz.OrNull(q.Choice))
		if e != nil {
			return nil, e
		}
		if q.Apply != "" {
			x.original, e = x.slot.Take("")
		} else {
			e = x.slot.Begin(true)
		}
		if e != nil {
			return nil, e
		}
	}
	return fn(x)
}

func membership(c *bz.Client, src, uid string, q Request) (bz.Object, bz.Object, error) {
	bots, e := query.Inventory(src)
	if e != nil {
		return nil, nil, e
	}
	if _, e = query.SingleBot(bots, q.BotID); e != nil {
		return nil, nil, e
	}
	info, e := Status(c, q.BotID)
	if e != nil {
		return nil, nil, e
	}
	if info["author_id"] != uid || info["bot_id"] != q.BotID {
		return nil, nil, bz.Invalid("The owner or Bot does not match. Ladder status was not changed.")
	}
	if e = query.CheckListing(bots, info); e != nil {
		return nil, nil, e
	}
	if info["ranked"] == true && info["latest_on_ladder"] != true {
		return nil, nil, bz.Invalid("The ranked version differs from the latest version. Check with status first.")
	}
	if q.Action == "join" && info["ranked"] == false {
		if info["disabled"] != false {
			return nil, nil, bz.Invalid("Could not verify that this version is available.")
		}
		for _, other := range bots {
			if other["game_id"] == info["game_id"] && other["bot_id"] != q.BotID {
				live, e := query.Public(c, other.String("bot_id"), false)
				if e != nil {
					return nil, nil, e
				}
				if live["ranked"] == true {
					return nil, nil, bz.Invalid("You already have another Bot on this game's ladder. Obtain permission before leaving.")
				}
			}
		}
	}
	plan := bz.Subset(info, "bot_id", "game_id", "game", "name", "version_id", "version", "ranked", "ranked_version_id", "simple_io", "persistent", "open_source")
	plan.With(bz.Object{"action": q.Action, "account_id": uid})
	return plan, plan.Clone().With(bz.Subset(info, "rank", "score", "latest_on_ladder")), nil
}

func confirmSwitch(c *bz.Client, x ladderTarget, q Request, plan bz.Object, path string) (bz.Object, error) {
	if bz.Truth(plan["conflict"]) {
		return nil, bz.Uncertain("The ladder receipt conflicts with the target. Verify manually. Do not resubmit.", bz.Object{"error_code": "TARGET_CONFLICT", "status": "conflict"})
	}
	now, out, e := membership(c, x.html, x.uid, q)
	if e != nil {
		return nil, e
	}
	keys := []string{"account_id", "bot_id", "game_id", "version_id", "version", "simple_io", "persistent", "open_source"}
	if now["ranked"] != (q.Action == "join") || !bz.Subset(now, keys...).Equal(bz.Subset(plan, keys...)) {
		return nil, bz.Uncertain("Could not verify ladder status for the original version. The record was kept. Do not toggle again.")
	}
	if e = bz.RemoveFile(path); e != nil {
		return nil, e
	}
	return out.With(bz.Object{"dry_run": false, "changed": true, "reconciled": q.Reconcile}), nil
}

func Membership(c *bz.Client, q Request) (bz.Object, error) {
	if q.AcceptScoreReset && q.Apply == "" {
		return nil, bz.Invalid("Use --accept-score-reset only with --apply ACCOUNT_ID.")
	}
	return withLadder(c, q, func(x ladderTarget) (bz.Object, error) {
		path := filepath.Join(x.dir, "switch.json")
		if q.Reconcile {
			return confirmSwitch(c, x, q, x.original, path)
		}
		plan, result, e := membership(c, x.html, x.uid, q)
		if e != nil {
			return nil, e
		}
		desired := q.Action == "join"
		change := plan["ranked"] != desired
		if q.Apply != "" && !x.original.Equal(plan) {
			return nil, bz.Invalid("The target, version or status differs from the preview. Preview again.")
		}
		if q.Apply == "" {
			if e = x.slot.Save(plan, ladderCompatible); e != nil {
				return nil, e
			}
		}
		if q.Apply == "" || !change {
			return result.With(bz.Object{"dry_run": q.Apply == "", "change_required": change, "changed": false, "score_reset_risk": change}), nil
		}
		if !q.AcceptScoreReset {
			return nil, bz.Invalid("This may reset your score. Obtain explicit approval. Preview again before applying with --accept-score-reset.")
		}
		src, _, e := c.Listing(x.uid)
		if e != nil {
			return nil, e
		}
		latest, _, e := membership(c, src, x.uid, q)
		if e != nil {
			return nil, e
		}
		if !latest.Equal(plan) {
			return nil, bz.Invalid("Ladder status or target changed before submission. Check again.")
		}
		if e = opstate.Invalidate(x.path); e != nil {
			return nil, e
		}
		if _, e = opstate.SavePending(path, plan, nil); e != nil {
			return nil, e
		}
		phase, status := "submit", "pending"
		reply, e := c.Submit("/mybots/rankbot", url.Values{"botid": {q.BotID}})
		if bz.ErrorCode(e) == "REJECTED" {
			if err := bz.RemoveFile(path); err != nil {
				return nil, err
			}
			return nil, e
		}
		if e == nil {
			switch {
			case ops.Receipt(reply, plan)["receipt_conflict"] == true:
				if _, e = opstate.SavePending(path, plan.Clone().With(bz.Object{"conflict": true}), nil); e != nil {
					return nil, e
				}
				e = bz.Uncertain("The receipt does not match the target.", bz.Object{"error_code": "TARGET_CONFLICT"})
				status = "conflict"
			case reply.Map("bot")["ranked"] != desired:
				e = bz.Uncertain("The membership change is unconfirmed.")
			default:
				phase = "verify"
				x.html, _, e = c.Listing(x.uid)
				if e == nil {
					var out bz.Object
					out, e = confirmSwitch(c, x, q, plan, path)
					if e == nil {
						return out.With(bz.Object{"previous_score": result["score"]}), nil
					}
				}
			}
		}
		return nil, bz.Uncertain("Ladder status is unconfirmed. Verify the pending change with --reconcile. Do not resubmit.", bz.ErrorInfo(e), bz.Object{"action": q.Action, "phase": phase, "status": status, "account_id": x.uid, "bot_id": q.BotID, "next_command": []string{"botzone", "ladder", q.Action, q.BotID, "--reconcile"}})
	})
}
