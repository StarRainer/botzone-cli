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

// botSnapshot cross-checks the account listing and live Bot details before an edit or
// deletion. The snapshot includes a digest of the version history so a new release
// invalidates an older preview.
func botSnapshot(client *bz.Client, src, id, accountID string, expectPrivate bool) (bz.Object, error) {
	bots, err := query.Inventory(src)
	if err != nil {
		return nil, err
	}
	row, err := query.SingleBot(bots, id)
	if err != nil {
		return nil, err
	}
	if err = checkVisibility(row, expectPrivate); err != nil {
		return nil, err
	}
	live, err := query.Public(client, id, true)
	if err != nil {
		return nil, err
	}
	if live["author_id"] != accountID || live["bot_id"] != id || live["deleted"] != false {
		return nil, bz.Invalid("The Bot, owner or deletion status does not match.")
	}
	if err = checkVisibility(live, expectPrivate); err != nil {
		return nil, err
	}
	if !slices.Equal(matching(bots, live.String("game_id"), live.String("name")), []string{id}) {
		return nil, bz.Invalid("Check for duplicate Bot names in this game and verify the target.")
	}
	if err = query.CheckListing(bots, live); err != nil {
		return nil, err
	}
	for _, k := range []string{
		"name",
		"game_id",
		"description",
		"version",
		"open_source",
		"simple_io",
		"persistent",
	} {
		if row[k] == nil || row[k] != live[k] {
			return nil, bz.Invalid("Your Bot list and version details disagree or omit settings. Stopped.")
		}
	}
	history := live["history"].([][]any)
	ids := []string{}
	for _, v := range history {
		ids = append(ids, v[0].(string))
	}
	return bz.Subset(live, "bot_id", "name", "game", "game_id", "version_id", "ranked").With(bz.Object{
		"account_id":      accountID,
		"version_count":   len(history),
		"version_ids":     ids,
		"history_sha256":  fileio.Digest([]byte(opstate.LegacyJSON(history))),
		"latest_disabled": live["disabled"],
		"language":        live["latest_extension"],
		"settings":        settings(live),
	}), nil
}

// changePlan builds a preview against the current Bot and its form controls.
// Deleting a Bot or submitting a change that leaves its source public requires
// separate confirmation.
func changePlan(client *bz.Client, target botTarget, request Request, value any) (bz.Object, error) {
	current, err := botSnapshot(client, target.html, request.BotID, target.accountID, false)
	if err != nil {
		return nil, err
	}
	controls, err := parseControls(target.html)
	if err != nil {
		return nil, err
	}
	if request.Action == "delete" {
		bots, err := query.Inventory(target.html)
		if err != nil {
			return nil, err
		}
		if err = controls.verifyList(bots); err != nil {
			return nil, err
		}
		if !controls.removable[request.BotID] {
			return nil, bz.Invalid("Could not find the Bot deletion control.")
		}
		return current.With(bz.Object{
			"action":                "delete",
			"change_required":       true,
			"confirmation_required": true,
			"warning": "This will delete the entire Bot and all its versions. " +
				"Recovery is not guaranteed. Confirm deletion separately.",
		}), nil
	}
	before := current.Map("settings")
	after := before.Clone()
	after[ops.SettingKeys[request.Field]] = value
	if err = controls.verifyEdit(current.String("game_id"), after["simple_io"] == true); err != nil {
		return nil, err
	}
	change := !before.Equal(after)
	public := change && after["open_source"] == true
	plan := current.With(bz.Object{
		"action":                "edit",
		"field":                 request.Field,
		"after":                 after,
		"change_required":       change,
		"confirmation_required": public,
	})
	var warnings []string
	if request.Field == "persistent" || request.Field == "protocol" {
		warnings = append(warnings, "Runtime and protocol changes take effect immediately for all versions.")
	}
	if public {
		if before["open_source"] == true {
			warnings = append(
				warnings,
				"Submitting this form keeps the source public. "+
					"If another client makes it private, this could expose it again. "+
					"Obtain separate approval to make the source public.",
			)
		} else {
			warnings = append(
				warnings,
				"This will make private source code visible to everyone. "+
					"Obtain separate approval. Making it private again cannot recall existing copies.",
			)
		}
		warnings = append(warnings, "Do not edit settings or publish a version from another client at the same time.")
	}
	if len(warnings) > 0 {
		plan["warning"] = strings.Join(warnings, " ")
	}
	return plan, nil
}

// verifyChange compares the live Bot with the approved edit.
// For deletion, both the account listing and the detail page must confirm removal,
// since an incomplete listing can also hide a Bot.
func verifyChange(client *bz.Client, target botTarget) (bz.Object, error) {
	plan := target.state.Map("plan")
	botID := plan.String("bot_id")
	if target.html == "" {
		src, _, err := client.Listing(target.accountID)
		if err != nil {
			return nil, err
		}
		target.html = src
	}
	if plan["action"] == "delete" {
		bots, err := query.Inventory(target.html)
		if err != nil {
			return nil, err
		}
		form, err := parseControls(target.html)
		if err != nil {
			return nil, err
		}
		if err = form.verifyList(bots); err != nil {
			return nil, err
		}
		for _, b := range bots {
			if b["bot_id"] == botID {
				return nil, bz.Uncertain("The Bot is still listed in your account. Deletion is unconfirmed.")
			}
		}
		b, err := client.Get("/mybots/detail/"+botID, false)
		if err != nil {
			return nil, err
		}
		doc, err := bz.ParseObject(b)
		if err != nil {
			return nil, err
		}
		bot := doc.Map("bot")
		if doc["success"] != true ||
			bot["_id"] != botID ||
			bot["deleted"] != true ||
			bot.Map("user")["_id"] != target.accountID {
			return nil, bz.Uncertain("The details do not confirm deletion. Check the result manually. Do not resubmit.")
		}
		if v, ok := bot["versions"]; ok &&
			ops.Receipt(bz.Object{"bot": bz.Object{"versions": v}}, plan)["receipt_conflict"] == true {
			return nil, bz.Uncertain(
				"The deleted Bot's version history differs from the preview. Check for versions missing from your backup.",
				bz.Object{
					"status":     "conflict",
					"phase":      "verify",
					"error_code": "TARGET_CONFLICT",
				},
			)
		}
		return bz.Object{"removed_from_list": true, "deleted": true}, nil
	}
	after := plan.Map("after")
	actual, err := botSnapshot(client, target.html, botID, target.accountID, after["open_source"] == false)
	if err != nil {
		return nil, err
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
		return nil, bz.Uncertain("The saved settings or version differ from the plan. Check the Bot details.", bz.Object{
			"phase":             "verify",
			"error_code":        code,
			"status":            status,
			"differences":       bz.Differences(after, actual.Map("settings")),
			"repairable":        false,
			"settings_verified": false,
		})
	}
	return bz.Object{"settings": actual["settings"]}, nil
}

// completeChange submits an edit or deletion once and verifies the outcome.
// An empty path selects recovery, which checks the saved receipt and live state
// without sending the change again.
func completeChange(client *bz.Client, target botTarget, path string, fields url.Values) (bz.Object, error) {
	state := target.state
	p := state.Map("plan")
	phase := "verify"
	var err error
	var evidence bz.Object
	if path != "" {
		phase = "submit"
		var response bz.Object
		response, err = client.Submit(path, fields)
		if bz.ErrorCode(err) == "REJECTED" {
			if err := bz.RemoveFile(target.path); err != nil {
				return nil, err
			}
			return nil, err
		}
		if err == nil {
			state.With(ops.Receipt(response, p))
			err = opstate.Persist(target.path, state)
		}
		target.html = ""
	}
	if err == nil {
		if code, msg := receiptConflict(state); code != "" {
			err = bz.Uncertain(msg, bz.Object{"status": "conflict", "error_code": code})
		} else if state["response_id"] != nil && state["response_id"] != p["bot_id"] {
			err = bz.Uncertain(
				"The receipt does not match the target. Check it manually.",
				bz.Object{"status": "conflict", "error_code": "TARGET_CONFLICT"},
			)
		}
	}
	if err == nil {
		phase = "verify"
		evidence, err = verifyChange(client, target)
	}
	if err == nil {
		if err = bz.RemoveFile(target.path); err != nil {
			return nil, err
		}
		return evidence, nil
	}
	var failure *bz.Problem
	if !errors.As(err, &failure) || failure.Details["status"] == nil {
		failure = bz.Uncertain("The result is unconfirmed. Follow next_command to verify it. Do not retry.", bz.ErrorInfo(err))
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
	if err = target.record(info.String("status"), info.String("error_code"), phase, false); err != nil {
		return nil, err
	}
	info.With(bz.Subset(p, "action", "bot_id", "account_id")).With(bz.Object{
		"phase":        phase,
		"repairable":   false,
		"next_command": recoveryCommand(state),
	})
	return nil, failure
}

// checkConfirmation requires an unexpired code from the saved preview when approval
// is necessary and rejects unsolicited codes for other changes.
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

// Change previews, applies or reconciles one edit or deletion.
// It compares the approved plan with a fresh snapshot before writing and skips edits
// that already match the live settings.
func Change(client *bz.Client, request Request) (bz.Object, error) {
	var value any
	var err error
	if request.Action == "edit" {
		value, err = settingValue(request.Field, request.Value)
		if err != nil {
			return nil, err
		}
	} else if request.Action != "delete" {
		return nil, bz.Invalid("Unknown Bot operation.")
	}
	return withBot(client, request, func(target botTarget) (bz.Object, error) {
		result := bz.Object{
			"action":     request.Action,
			"bot_id":     request.BotID,
			"account_id": target.accountID,
		}
		if request.Reconcile {
			p := target.state.Map("plan")
			if request.Action == "edit" &&
				(p["field"] != request.Field || p.Map("after")[ops.SettingKeys[request.Field]] != value) {
				return nil, bz.Invalid("Use the original edit command with --reconcile.")
			}
			evidence, err := completeChange(client, target, "", nil)
			if err != nil {
				return nil, err
			}
			return result.With(evidence).With(bz.Object{"reconciled": true}), nil
		}
		slot, err := opstate.NewPreview(target.path, target.accountID, request.Action, bz.OrNull(request.Field), value)
		if err != nil {
			return nil, err
		}
		var saved bz.Object
		if request.ApplyAccountID == "" {
			err = slot.Begin(false)
		} else {
			saved, err = slot.Take(request.Confirmation)
		}
		if err != nil {
			return nil, err
		}
		plan, err := changePlan(client, target, request, value)
		if err != nil {
			return nil, err
		}
		if err = ops.CheckTarget(client, target.dir, plan, "", ""); err != nil {
			return nil, err
		}
		if request.ApplyAccountID == "" {
			if plan["confirmation_required"] == true {
				prefix := "public"
				if request.Action == "delete" {
					prefix = "delete"
				}
				plan.With(bz.Object{
					"confirmation": prefix + "-" + opstate.RandomKey(8),
					"expires_at":   time.Now().Unix() + opstate.PreviewLifetime,
				})
			}
			if err = slot.Save(plan, nil); err != nil {
				return nil, err
			}
			return plan.With(bz.Object{"dry_run": true, "changed": false}), nil
		}
		if !opstate.Stable(saved).Equal(plan) {
			return nil, bz.Invalid("The target, version or settings have changed. Preview again.")
		}
		if err = checkConfirmation(saved, request.Confirmation); err != nil {
			return nil, err
		}
		if plan["change_required"] == false {
			return plan.With(bz.Object{"dry_run": false, "changed": false}), nil
		}
		endpoint := "/mybots/delete"
		fields := url.Values{"botid": {request.BotID}}
		if request.Action == "edit" {
			endpoint = "/mybots/modify"
			fields, err = editForm(plan)
			if err != nil {
				return nil, err
			}
		}
		if plan["confirmation_required"] == true {
			target.html, _, err = client.Listing(target.accountID)
			if err != nil {
				return nil, err
			}
			latest, err := changePlan(client, target, request, value)
			if err != nil {
				return nil, err
			}
			if !latest.Equal(plan) {
				return nil, bz.Invalid("The target or settings changed before submission. Preview again.")
			}
			if err = checkConfirmation(saved, request.Confirmation); err != nil {
				return nil, err
			}
		}
		if err = opstate.Invalidate(target.path); err != nil {
			return nil, err
		}
		target.state, err = opstate.SavePending(target.path, plan, bz.Object{"status": "pending", "phase": "submit"})
		if err != nil {
			return nil, err
		}
		evidence, err := completeChange(client, target, endpoint, fields)
		if err != nil {
			return nil, err
		}
		return result.With(evidence).With(bz.Object{"dry_run": false, "changed": true}), nil
	})
}
