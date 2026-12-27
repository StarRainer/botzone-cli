// Package ladder reads rankings and manages membership and manual challenges.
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
	accountID, html, dir, path string
	original                   bz.Object
	slot                       *opstate.Preview
}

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

// ladderCompatible compares the game, version and settings across previews.
// A strategy may select a different opponent, but the same
// opponent must keep its version.
func ladderCompatible(a, b bz.Object) bool {
	for _, k := range []string{"version_id", "version", "game_id", "simple_io", "persistent", "open_source"} {
		if !bz.Same(a[k], b[k]) {
			return false
		}
	}
	return a["opponent_id"] != b["opponent_id"] || a["opponent_version_id"] == b["opponent_version_id"]
}

// withLadder holds the Bot and ladder locks through verification so a competing Bot
// change cannot invalidate the version being checked.
func withLadder(c *bz.Client, q Request, fn func(ladderTarget) (bz.Object, error)) (bz.Object, error) {
	if err := c.CheckProfilePath(); err != nil {
		return nil, err
	}
	target := ladderTarget{accountID: q.ApplyAccountID}
	var err error
	if target.accountID == "" {
		target.html, target.accountID, err = c.Listing("")
		if err != nil {
			return nil, err
		}
	}
	target.dir, err = c.AccountDirectory("ladder", target.accountID)
	if err != nil {
		return nil, err
	}

	lock, err := opstate.Exclusive(target.dir)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	botDir, err := c.AccountDirectory("bot", target.accountID)
	if err != nil {
		return nil, err
	}
	botLock, err := opstate.Exclusive(botDir)
	if err != nil {
		return nil, err
	}
	defer botLock.Close()

	if q.ApplyAccountID != "" {
		target.html, _, err = c.Listing(target.accountID)
		if err != nil {
			return nil, err
		}
	}

	if !q.Reconcile {
		bots, err := query.Inventory(target.html)
		if err != nil {
			return nil, err
		}
		row, _ := query.SingleBot(bots, q.BotID)
		err = ops.EnsureAvailable(botDir, target.accountID, q.BotID, row.String("game_id"), row.String("name"), "")
		if err != nil {
			return nil, err
		}
	}

	pending, err := ops.Unresolved(target.dir, target.accountID)
	if err != nil {
		return nil, err
	}
	target.path = filepath.Join(target.dir, q.BotID+".json")
	if pending != nil {
		if !q.Reconcile || q.Action != pending.Action || q.BotID != pending.BotID {
			return nil, pending.Problem()
		}
		target.original = pending.Record
	} else if q.Reconcile {
		return nil, bz.Invalid("No pending operation for this account and Bot. Check the original machine, session and target.")
	} else {
		target.slot, err = opstate.NewPreview(target.path, target.accountID, q.Action, bz.OrNull(q.Choice))
		if err != nil {
			return nil, err
		}
		if q.ApplyAccountID != "" {
			target.original, err = target.slot.Take("")
		} else {
			err = target.slot.Begin(true)
		}
		if err != nil {
			return nil, err
		}
	}
	return fn(target)
}

// membership returns a stable approval plan and a display copy with the current
// rank and score. Those values can change between preview and submission.
func membership(c *bz.Client, src, accountID string, q Request) (bz.Object, bz.Object, error) {
	bots, err := query.Inventory(src)
	if err != nil {
		return nil, nil, err
	}
	if _, err = query.SingleBot(bots, q.BotID); err != nil {
		return nil, nil, err
	}
	info, err := Status(c, q.BotID)
	if err != nil {
		return nil, nil, err
	}
	if info["author_id"] != accountID || info["bot_id"] != q.BotID {
		return nil, nil, bz.Invalid("The owner or Bot does not match. Ladder status was not changed.")
	}
	if err = query.CheckListing(bots, info); err != nil {
		return nil, nil, err
	}
	if info["ranked"] == true && info["latest_on_ladder"] != true {
		return nil, nil, bz.Invalid("The ranked version differs from the latest version. Check with status first.")
	}
	if q.Action == "join" && info["ranked"] == false {
		if info["disabled"] != false {
			return nil, nil, bz.Invalid("Could not verify that this version is available.")
		}
		for _, other := range bots {
			if other["game_id"] != info["game_id"] || other["bot_id"] == q.BotID {
				continue
			}
			live, err := query.Public(c, other.String("bot_id"), false)
			if err != nil {
				return nil, nil, err
			}
			if live["ranked"] == true {
				return nil, nil, bz.Invalid("You already have another Bot on this game's ladder. Obtain permission before leaving.")
			}
		}
	}

	// Rank and score can move between preview and apply. Bind the version and settings.
	plan := bz.Subset(info,
		"bot_id", "game_id", "game", "name", "version_id", "version",
		"ranked", "ranked_version_id", "simple_io", "persistent", "open_source",
	)
	plan.With(bz.Object{"action": q.Action, "account_id": accountID})
	return plan, plan.Clone().With(bz.Subset(info, "rank", "score", "latest_on_ladder")), nil
}

// confirmSwitch clears the pending record only when the requested membership state is
// visible for the original Bot version and settings.
func confirmSwitch(c *bz.Client, target ladderTarget, q Request, plan bz.Object, path string) (bz.Object, error) {
	if bz.Truth(plan["conflict"]) {
		return nil, bz.Uncertain("The ladder receipt conflicts with the target. Verify manually. Do not resubmit.",
			bz.Object{"error_code": "TARGET_CONFLICT", "status": "conflict"})
	}
	now, out, err := membership(c, target.html, target.accountID, q)
	if err != nil {
		return nil, err
	}
	keys := []string{"account_id", "bot_id", "game_id", "version_id", "version", "simple_io", "persistent", "open_source"}
	if now["ranked"] != (q.Action == "join") || !bz.Subset(now, keys...).Equal(bz.Subset(plan, keys...)) {
		return nil, bz.Uncertain("Could not verify ladder status for the original version. The record was kept. Do not toggle again.")
	}
	if err = bz.RemoveFile(path); err != nil {
		return nil, err
	}
	return out.With(bz.Object{"dry_run": false, "changed": true, "reconciled": q.Reconcile}), nil
}

// Membership previews, applies or verifies a change in ladder participation.
func Membership(c *bz.Client, q Request) (bz.Object, error) {
	if q.AcceptScoreReset && q.ApplyAccountID == "" {
		return nil, bz.Invalid("Use --accept-score-reset only with --apply ACCOUNT_ID.")
	}
	return withLadder(c, q, func(target ladderTarget) (bz.Object, error) {
		path := filepath.Join(target.dir, "switch.json")
		if q.Reconcile {
			return confirmSwitch(c, target, q, target.original, path)
		}
		plan, result, err := membership(c, target.html, target.accountID, q)
		if err != nil {
			return nil, err
		}
		desired := q.Action == "join"
		change := plan["ranked"] != desired
		if q.ApplyAccountID != "" && !target.original.Equal(plan) {
			return nil, bz.Invalid("The target, version or status differs from the preview. Preview again.")
		}
		if q.ApplyAccountID == "" {
			if err = target.slot.Save(plan, ladderCompatible); err != nil {
				return nil, err
			}
		}
		if q.ApplyAccountID == "" || !change {
			return result.With(bz.Object{
				"dry_run":          q.ApplyAccountID == "",
				"change_required":  change,
				"changed":          false,
				"score_reset_risk": change,
			}), nil
		}
		if !q.AcceptScoreReset {
			return nil, bz.Invalid("This may reset your score. Obtain explicit approval. Preview again before applying with --accept-score-reset.")
		}
		return applyMembership(c, target, q, plan, result["score"], path)
	})
}

// applyMembership rechecks and records the approved change before toggling
// membership. Repeating an uncertain toggle could undo a successful change, so
// recovery only verifies the result.
func applyMembership(c *bz.Client, target ladderTarget, q Request, plan bz.Object, previousScore any, path string) (bz.Object, error) {
	src, _, err := c.Listing(target.accountID)
	if err != nil {
		return nil, err
	}
	latest, _, err := membership(c, src, target.accountID, q)
	if err != nil {
		return nil, err
	}
	if !latest.Equal(plan) {
		return nil, bz.Invalid("Ladder status or target changed before submission. Check again.")
	}
	if err = opstate.Invalidate(target.path); err != nil {
		return nil, err
	}
	if _, err = opstate.SavePending(path, plan, nil); err != nil {
		return nil, err
	}

	phase, status := "submit", "pending"
	reply, err := c.Submit("/mybots/rankbot", url.Values{"botid": {q.BotID}})
	if bz.ErrorCode(err) == "REJECTED" {
		if removeErr := bz.RemoveFile(path); removeErr != nil {
			return nil, removeErr
		}
		return nil, err
	}
	if err == nil {
		switch {
		case ops.Receipt(reply, plan)["receipt_conflict"] == true:
			if _, err = opstate.SavePending(path, plan.Clone().With(bz.Object{"conflict": true}), nil); err != nil {
				return nil, err
			}
			err = bz.Uncertain("The receipt does not match the target.", bz.Object{"error_code": "TARGET_CONFLICT"})
			status = "conflict"
		case reply.Map("bot")["ranked"] != (q.Action == "join"):
			err = bz.Uncertain("The membership change is unconfirmed.")
		default:
			phase = "verify"
			target.html, _, err = c.Listing(target.accountID)
			if err == nil {
				var out bz.Object
				out, err = confirmSwitch(c, target, q, plan, path)
				if err == nil {
					return out.With(bz.Object{"previous_score": previousScore}), nil
				}
			}
		}
	}
	return nil, bz.Uncertain(
		"Ladder status is unconfirmed. Verify the pending change with --reconcile. Do not resubmit.",
		bz.ErrorInfo(err), bz.Object{
			"action":       q.Action,
			"phase":        phase,
			"status":       status,
			"account_id":   target.accountID,
			"bot_id":       q.BotID,
			"next_command": []string{"botzone", "ladder", q.Action, q.BotID, "--reconcile"},
		})
}
