package bot

import (
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/StarRainer/botzone-cli/internal/bot/query"
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
	ops "github.com/StarRainer/botzone-cli/internal/operations"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

func botSnapshot(c *bz.Client, src, id, uid string, expectPrivate bool) (bz.Object, error) {
	bots, e := query.Inventory(src)
	if e != nil {
		return nil, e
	}
	row, e := query.SingleBot(bots, id)
	if e != nil {
		return nil, e
	}
	if e = checkVisibility(row, expectPrivate); e != nil {
		return nil, e
	}
	live, e := query.Public(c, id, true)
	if e != nil {
		return nil, e
	}
	if live["author_id"] != uid || live["bot_id"] != id || live["deleted"] != false {
		return nil, bz.Invalid("The Bot, owner or deletion status does not match.")
	}
	if e = checkVisibility(live, expectPrivate); e != nil {
		return nil, e
	}
	if !slices.Equal(matching(bots, live.String("game_id"), live.String("name")), []string{id}) {
		return nil, bz.Invalid("Check for duplicate Bot names in this game and verify the target.")
	}
	if e = query.CheckListing(bots, live); e != nil {
		return nil, e
	}
	for _, k := range []string{"name", "game_id", "description", "version", "open_source", "simple_io", "persistent"} {
		if row[k] == nil || row[k] != live[k] {
			return nil, bz.Invalid("Your Bot list and version details disagree or omit settings. Stopped.")
		}
	}
	history := live["history"].([][]any)
	ids := []string{}
	for _, v := range history {
		ids = append(ids, v[0].(string))
	}
	return bz.Subset(live, "bot_id", "name", "game", "game_id", "version_id", "ranked").With(bz.Object{"account_id": uid, "version_count": len(history), "version_ids": ids, "history_sha256": fileio.Digest([]byte(opstate.LegacyJSON(history))), "latest_disabled": live["disabled"], "language": live["latest_extension"], "settings": settings(live)}), nil
}

func changePlan(c *bz.Client, x botTarget, q Request, value any) (bz.Object, error) {
	current, e := botSnapshot(c, x.html, q.BotID, x.uid, false)
	if e != nil {
		return nil, e
	}
	controls, e := parseControls(x.html)
	if e != nil {
		return nil, e
	}
	if q.Action == "delete" {
		bots, e := query.Inventory(x.html)
		if e != nil {
			return nil, e
		}
		if e = controls.verifyList(bots); e != nil {
			return nil, e
		}
		if !controls.removable[q.BotID] {
			return nil, bz.Invalid("Could not find the Bot deletion control.")
		}
		return current.With(bz.Object{"action": "delete", "change_required": true, "confirmation_required": true, "warning": "This will delete the entire Bot and all its versions. Recovery is not guaranteed. Confirm deletion separately."}), nil
	}
	before := current.Map("settings")
	after := before.Clone()
	after[ops.SettingKeys[q.Field]] = value
	if e = controls.verifyEdit(current.String("game_id"), after["simple_io"] == true); e != nil {
		return nil, e
	}
	change := !before.Equal(after)
	public := change && after["open_source"] == true
	plan := current.With(bz.Object{"action": "edit", "field": q.Field, "after": after, "change_required": change, "confirmation_required": public})
	var warnings []string
	if q.Field == "persistent" || q.Field == "protocol" {
		warnings = append(warnings, "Runtime and protocol changes take effect immediately for all versions.")
	}
	if public {
		if before["open_source"] == true {
			warnings = append(warnings, "Submitting this form keeps the source public. If another client makes it private, this could expose it again. Obtain separate approval to make the source public.")
		} else {
			warnings = append(warnings, "This will make private source code visible to everyone. Obtain separate approval. Making it private again cannot recall existing copies.")
		}
		warnings = append(warnings, "Do not edit settings or publish a version from another client at the same time.")
	}
	if len(warnings) > 0 {
		plan["warning"] = strings.Join(warnings, " ")
	}
	return plan, nil
}

func verifyChange(c *bz.Client, x botTarget) (bz.Object, error) {
	plan := x.state.Map("plan")
	id := plan.String("bot_id")
	if x.html == "" {
		src, _, e := c.Listing(x.uid)
		if e != nil {
			return nil, e
		}
		x.html = src
	}
	if plan["action"] == "delete" {
		bots, e := query.Inventory(x.html)
		if e != nil {
			return nil, e
		}
		f, e := parseControls(x.html)
		if e != nil {
			return nil, e
		}
		if e = f.verifyList(bots); e != nil {
			return nil, e
		}
		for _, b := range bots {
			if b["bot_id"] == id {
				return nil, bz.Uncertain("The Bot is still listed in your account. Deletion is unconfirmed.")
			}
		}
		b, e := c.Get("/mybots/detail/"+id, false)
		if e != nil {
			return nil, e
		}
		doc, e := bz.ParseObject(b)
		if e != nil {
			return nil, e
		}
		bot := doc.Map("bot")
		if doc["success"] != true || bot["_id"] != id || bot["deleted"] != true || bot.Map("user")["_id"] != x.uid {
			return nil, bz.Uncertain("The details do not confirm deletion. Check the result manually. Do not resubmit.")
		}
		if v, ok := bot["versions"]; ok && ops.Receipt(bz.Object{"bot": bz.Object{"versions": v}}, plan)["receipt_conflict"] == true {
			return nil, bz.Uncertain("The deleted Bot's version history differs from the preview. Check for versions missing from your backup.", bz.Object{"status": "conflict", "phase": "verify", "error_code": "TARGET_CONFLICT"})
		}
		return bz.Object{"removed_from_list": true, "deleted": true}, nil
	}
	after := plan.Map("after")
	actual, e := botSnapshot(c, x.html, id, x.uid, after["open_source"] == false)
	if e != nil {
		return nil, e
	}
	expected := bz.Object{}
	for k := range actual {
		expected[k] = plan[k]
	}
	expected["settings"] = after
	if !actual.Equal(expected) {
		code, status := "TARGET_CONFLICT", "conflict"
		if actual.Clone().With(bz.Object{"settings": after}).Equal(expected) {
			code, status = "SETTINGS_MISMATCH", "partial"
		}
		return nil, bz.Uncertain("The saved settings or version differ from the plan. Check the Bot details.", bz.Object{"phase": "verify", "error_code": code, "status": status, "differences": bz.Differences(after, actual.Map("settings")), "repairable": false, "settings_verified": false})
	}
	return bz.Object{"settings": actual["settings"]}, nil
}

func completeChange(c *bz.Client, x botTarget, path string, fields url.Values) (bz.Object, error) {
	state := x.state
	p := state.Map("plan")
	phase := "verify"
	var e error
	var evidence bz.Object
	if path != "" {
		phase = "submit"
		var response bz.Object
		response, e = c.Submit(path, fields)
		if bz.ErrorCode(e) == "REJECTED" {
			if err := bz.RemoveFile(x.path); err != nil {
				return nil, err
			}
			return nil, e
		}
		if e == nil {
			state.With(ops.Receipt(response, p))
			e = opstate.Persist(x.path, state)
		}
		x.html = ""
	}
	if e == nil {
		if code, msg := receiptConflict(state); code != "" {
			e = bz.Uncertain(msg, bz.Object{"status": "conflict", "error_code": code})
		} else if state["response_id"] != nil && state["response_id"] != p["bot_id"] {
			e = bz.Uncertain("The receipt does not match the target. Check it manually.", bz.Object{"status": "conflict", "error_code": "TARGET_CONFLICT"})
		}
	}
	if e == nil {
		phase = "verify"
		evidence, e = verifyChange(c, x)
	}
	if e == nil {
		if e = bz.RemoveFile(x.path); e != nil {
			return nil, e
		}
		return evidence, nil
	}
	var failure *bz.Problem
	if !errors.As(e, &failure) || failure.Details["status"] == nil {
		failure = bz.Uncertain("The result is unconfirmed. Follow next_command to verify it. Do not retry.", bz.ErrorInfo(e))
	}
	info := failure.Details
	previous := state["differences"]
	if previous == nil {
		previous = state["previous_differences"]
	}
	delete(state, "differences")
	delete(state, "previous_differences")
	delete(state, "settings_verified")
	if previous != nil && info["differences"] == nil {
		info["previous_differences"] = previous
	}
	state.With(bz.Subset(info, "differences", "previous_differences", "settings_verified"))
	if e = x.record(info.String("status"), info.String("error_code"), phase, false); e != nil {
		return nil, e
	}
	info.With(bz.Subset(p, "action", "bot_id", "account_id")).With(bz.Object{"phase": phase, "repairable": false, "next_command": recoveryCommand(state)})
	return nil, failure
}

func checkConfirmation(saved bz.Object, confirmation string) error {
	if saved["confirmation_required"] == true {
		expires, _ := saved["expires_at"].(float64)
		if confirmation == "" || saved["confirmation"] != confirmation || opstate.UnixTime() >= expires {
			return bz.Invalid("A valid confirmation code is required. Review this preview and obtain separate approval.")
		}
	} else if confirmation != "" {
		return bz.Invalid("This operation does not accept a confirmation code.")
	}
	return nil
}

func Change(c *bz.Client, q Request) (bz.Object, error) {
	var value any
	var e error
	if q.Action == "edit" {
		value, e = settingValue(q.Field, q.Value)
		if e != nil {
			return nil, e
		}
	} else if q.Action != "delete" {
		return nil, bz.Invalid("Unknown Bot operation.")
	}
	return withBot(c, q, func(x botTarget) (bz.Object, error) {
		result := bz.Object{"action": q.Action, "bot_id": q.BotID, "account_id": x.uid}
		if q.Reconcile {
			p := x.state.Map("plan")
			if q.Action == "edit" && (p["field"] != q.Field || p.Map("after")[ops.SettingKeys[q.Field]] != value) {
				return nil, bz.Invalid("Use the original edit command with --reconcile.")
			}
			evidence, e := completeChange(c, x, "", nil)
			if e != nil {
				return nil, e
			}
			return result.With(evidence).With(bz.Object{"reconciled": true}), nil
		}
		slot, e := opstate.NewPreview(x.path, x.uid, q.Action, bz.OrNull(q.Field), value)
		if e != nil {
			return nil, e
		}
		var saved bz.Object
		if q.Apply == "" {
			e = slot.Begin(false)
		} else {
			saved, e = slot.Take(q.Confirmation)
		}
		if e != nil {
			return nil, e
		}
		plan, e := changePlan(c, x, q, value)
		if e != nil {
			return nil, e
		}
		if e = ops.CheckTarget(c, x.dir, plan, "", ""); e != nil {
			return nil, e
		}
		if q.Apply == "" {
			if plan["confirmation_required"] == true {
				prefix := "public"
				if q.Action == "delete" {
					prefix = "delete"
				}
				plan.With(bz.Object{"confirmation": prefix + "-" + opstate.RandomKey(8), "expires_at": time.Now().Unix() + opstate.PreviewLifetime})
			}
			if e = slot.Save(plan, nil); e != nil {
				return nil, e
			}
			return plan.With(bz.Object{"dry_run": true, "changed": false}), nil
		}
		if !opstate.Stable(saved).Equal(plan) {
			return nil, bz.Invalid("The target, version or settings have changed. Preview again.")
		}
		if e = checkConfirmation(saved, q.Confirmation); e != nil {
			return nil, e
		}
		if plan["change_required"] == false {
			return plan.With(bz.Object{"dry_run": false, "changed": false}), nil
		}
		endpoint := "/mybots/delete"
		fields := url.Values{"botid": {q.BotID}}
		if q.Action == "edit" {
			endpoint = "/mybots/modify"
			fields, e = editForm(plan)
			if e != nil {
				return nil, e
			}
		}
		if plan["confirmation_required"] == true {
			x.html, _, e = c.Listing(x.uid)
			if e != nil {
				return nil, e
			}
			latest, e := changePlan(c, x, q, value)
			if e != nil {
				return nil, e
			}
			if !latest.Equal(plan) {
				return nil, bz.Invalid("The target or settings changed before submission. Preview again.")
			}
			if e = checkConfirmation(saved, q.Confirmation); e != nil {
				return nil, e
			}
		}
		if e = opstate.Invalidate(x.path); e != nil {
			return nil, e
		}
		x.state, e = opstate.SavePending(x.path, plan, bz.Object{"status": "pending", "phase": "submit"})
		if e != nil {
			return nil, e
		}
		evidence, e := completeChange(c, x, endpoint, fields)
		if e != nil {
			return nil, e
		}
		return result.With(evidence).With(bz.Object{"dry_run": false, "changed": true}), nil
	})
}
