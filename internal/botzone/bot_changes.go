package botzone

import (
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"
)

func (c *Client) botSnapshot(src, id, uid string, expectPrivate bool) (Object, error) {
	bots, e := inventory(src)
	if e != nil {
		return nil, e
	}
	row, e := singleBot(bots, id)
	if e != nil {
		return nil, e
	}
	if e = checkVisibility(row, expectPrivate); e != nil {
		return nil, e
	}
	live, e := c.publicBot(id, true)
	if e != nil {
		return nil, e
	}
	if live["author_id"] != uid || live["bot_id"] != id || live["deleted"] != false {
		return nil, Invalid("The Bot, owner or deletion status does not match.")
	}
	if e = checkVisibility(live, expectPrivate); e != nil {
		return nil, e
	}
	if !slices.Equal(matching(bots, live.String("game_id"), live.String("name")), []string{id}) {
		return nil, Invalid("Check for duplicate Bot names in this game and verify the target.")
	}
	if e = checkListing(bots, live); e != nil {
		return nil, e
	}
	for _, k := range []string{"name", "game_id", "description", "version", "open_source", "simple_io", "persistent"} {
		if row[k] == nil || row[k] != live[k] {
			return nil, Invalid("Your Bot list and version details disagree or omit settings. Stopped.")
		}
	}
	history := live["history"].([][]any)
	ids := []string{}
	for _, v := range history {
		ids = append(ids, v[0].(string))
	}
	return subset(live, "bot_id", "name", "game", "game_id", "version_id", "ranked").With(Object{"account_id": uid, "version_count": len(history), "version_ids": ids, "history_sha256": digest([]byte(legacyJSON(history))), "latest_disabled": live["disabled"], "language": live["latest_extension"], "settings": settings(live)}), nil
}
func (c *Client) changePlan(x botTarget, q BotRequest, value any) (Object, error) {
	current, e := c.botSnapshot(x.html, q.BotID, x.uid, false)
	if e != nil {
		return nil, e
	}
	controls, e := parseControls(x.html)
	if e != nil {
		return nil, e
	}
	if q.Action == "delete" {
		bots, e := inventory(x.html)
		if e != nil {
			return nil, e
		}
		if e = controls.verifyList(bots); e != nil {
			return nil, e
		}
		if !controls.removable[q.BotID] {
			return nil, Invalid("Could not find the Bot deletion control.")
		}
		return current.With(Object{"action": "delete", "change_required": true, "confirmation_required": true, "warning": "This will delete the entire Bot and all its versions. Recovery is not guaranteed. Confirm deletion separately."}), nil
	}
	before := current.Map("settings")
	after := before.Clone()
	after[settingKeys[q.Field]] = value
	if e = controls.verifyEdit(current.String("game_id"), after["simple_io"] == true); e != nil {
		return nil, e
	}
	change := !before.Equal(after)
	public := change && after["open_source"] == true
	plan := current.With(Object{"action": "edit", "field": q.Field, "after": after, "change_required": change, "confirmation_required": public})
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
func (c *Client) verifyChange(x botTarget) (Object, error) {
	plan := x.state.Map("plan")
	id := plan.String("bot_id")
	if x.html == "" {
		src, _, e := c.listing(x.uid)
		if e != nil {
			return nil, e
		}
		x.html = src
	}
	if plan["action"] == "delete" {
		bots, e := inventory(x.html)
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
				return nil, Uncertain("The Bot is still listed in your account. Deletion is unconfirmed.")
			}
		}
		b, e := c.get("/mybots/detail/"+id, false)
		if e != nil {
			return nil, e
		}
		doc, e := ParseObject(b)
		if e != nil {
			return nil, e
		}
		bot := doc.Map("bot")
		if doc["success"] != true || bot["_id"] != id || bot["deleted"] != true || bot.Map("user")["_id"] != x.uid {
			return nil, Uncertain("The details do not confirm deletion. Check the result manually. Do not resubmit.")
		}
		if v, ok := bot["versions"]; ok && receipt(Object{"bot": Object{"versions": v}}, plan)["receipt_conflict"] == true {
			return nil, Uncertain("The deleted Bot's version history differs from the preview. Check for versions missing from your backup.", Object{"status": "conflict", "phase": "verify", "error_code": "TARGET_CONFLICT"})
		}
		return Object{"removed_from_list": true, "deleted": true}, nil
	}
	after := plan.Map("after")
	actual, e := c.botSnapshot(x.html, id, x.uid, after["open_source"] == false)
	if e != nil {
		return nil, e
	}
	expected := Object{}
	for k := range actual {
		expected[k] = plan[k]
	}
	expected["settings"] = after
	if !actual.Equal(expected) {
		code, status := "TARGET_CONFLICT", "conflict"
		if actual.Clone().With(Object{"settings": after}).Equal(expected) {
			code, status = "SETTINGS_MISMATCH", "partial"
		}
		return nil, Uncertain("The saved settings or version differ from the plan. Check the Bot details.", Object{"phase": "verify", "error_code": code, "status": status, "differences": differences(after, actual.Map("settings")), "repairable": false, "settings_verified": false})
	}
	return Object{"settings": actual["settings"]}, nil
}
func (c *Client) completeChange(x botTarget, path string, fields url.Values) (Object, error) {
	state := x.state
	p := state.Map("plan")
	phase := "verify"
	var e error
	var evidence Object
	if path != "" {
		phase = "submit"
		var response Object
		response, e = c.submit(path, fields)
		if ErrorCode(e) == "REJECTED" {
			if err := RemoveFile(x.path); err != nil {
				return nil, err
			}
			return nil, e
		}
		if e == nil {
			state.With(receipt(response, p))
			e = persist(x.path, state)
		}
		x.html = ""
	}
	if e == nil {
		if code, msg := receiptConflict(state); code != "" {
			e = Uncertain(msg, Object{"status": "conflict", "error_code": code})
		} else if state["response_id"] != nil && state["response_id"] != p["bot_id"] {
			e = Uncertain("The receipt does not match the target. Check it manually.", Object{"status": "conflict", "error_code": "TARGET_CONFLICT"})
		}
	}
	if e == nil {
		phase = "verify"
		evidence, e = c.verifyChange(x)
	}
	if e == nil {
		if e = RemoveFile(x.path); e != nil {
			return nil, e
		}
		return evidence, nil
	}
	var failure *Problem
	if !errors.As(e, &failure) || failure.Details["status"] == nil {
		failure = Uncertain("The result is unconfirmed. Follow next_command to verify it. Do not retry.", ErrorInfo(e))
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
	state.With(subset(info, "differences", "previous_differences", "settings_verified"))
	if e = x.record(info.String("status"), info.String("error_code"), phase, false); e != nil {
		return nil, e
	}
	info.With(subset(p, "action", "bot_id", "account_id")).With(Object{"phase": phase, "repairable": false, "next_command": recoveryCommand(state)})
	return nil, failure
}
func checkConfirmation(saved Object, confirmation string) error {
	if saved["confirmation_required"] == true {
		expires, _ := saved["expires_at"].(float64)
		if confirmation == "" || saved["confirmation"] != confirmation || unixTime() >= expires {
			return Invalid("A valid confirmation code is required. Review this preview and obtain separate approval.")
		}
	} else if confirmation != "" {
		return Invalid("This operation does not accept a confirmation code.")
	}
	return nil
}
func (c *Client) ChangeBot(q BotRequest) (Object, error) {
	var value any
	var e error
	if q.Action == "edit" {
		value, e = settingValue(q.Field, q.Value)
		if e != nil {
			return nil, e
		}
	} else if q.Action != "delete" {
		return nil, Invalid("Unknown Bot operation.")
	}
	return c.withBot(q, func(x botTarget) (Object, error) {
		result := Object{"action": q.Action, "bot_id": q.BotID, "account_id": x.uid}
		if q.Reconcile {
			p := x.state.Map("plan")
			if q.Action == "edit" && (p["field"] != q.Field || p.Map("after")[settingKeys[q.Field]] != value) {
				return nil, Invalid("Use the original edit command with --reconcile.")
			}
			evidence, e := c.completeChange(x, "", nil)
			if e != nil {
				return nil, e
			}
			return result.With(evidence).With(Object{"reconciled": true}), nil
		}
		slot, e := newPreview(x.path, x.uid, q.Action, orNull(q.Field), value)
		if e != nil {
			return nil, e
		}
		var saved Object
		if q.Apply == "" {
			e = slot.begin(false)
		} else {
			saved, e = slot.take(q.Confirmation)
		}
		if e != nil {
			return nil, e
		}
		plan, e := c.changePlan(x, q, value)
		if e != nil {
			return nil, e
		}
		if e = c.checkTarget(x.dir, plan, "", ""); e != nil {
			return nil, e
		}
		if q.Apply == "" {
			if plan["confirmation_required"] == true {
				prefix := "public"
				if q.Action == "delete" {
					prefix = "delete"
				}
				plan.With(Object{"confirmation": prefix + "-" + randomKey(8), "expires_at": time.Now().Unix() + previewLifetime})
			}
			if e = slot.save(plan, nil); e != nil {
				return nil, e
			}
			return plan.With(Object{"dry_run": true, "changed": false}), nil
		}
		if !stable(saved).Equal(plan) {
			return nil, Invalid("The target, version or settings have changed. Preview again.")
		}
		if e = checkConfirmation(saved, q.Confirmation); e != nil {
			return nil, e
		}
		if plan["change_required"] == false {
			return plan.With(Object{"dry_run": false, "changed": false}), nil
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
			x.html, _, e = c.listing(x.uid)
			if e != nil {
				return nil, e
			}
			latest, e := c.changePlan(x, q, value)
			if e != nil {
				return nil, e
			}
			if !latest.Equal(plan) {
				return nil, Invalid("The target or settings changed before submission. Preview again.")
			}
			if e = checkConfirmation(saved, q.Confirmation); e != nil {
				return nil, e
			}
		}
		if e = invalidate(x.path); e != nil {
			return nil, e
		}
		x.state, e = savePending(x.path, plan, Object{"status": "pending", "phase": "submit"})
		if e != nil {
			return nil, e
		}
		evidence, e := c.completeChange(x, endpoint, fields)
		if e != nil {
			return nil, e
		}
		return result.With(evidence).With(Object{"dry_run": false, "changed": true}), nil
	})
}
