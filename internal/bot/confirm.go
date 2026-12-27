package bot

import (
	"errors"

	"github.com/StarRainer/botzone-cli/internal/bot/query"
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	ops "github.com/StarRainer/botzone-cli/internal/operations"
)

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

// confirmChange validates the receipt and checks the current remote state
// without resubmitting the change. The receipt phase only labels a conflict in
// the immediate response or a saved receipt during later reconciliation.
func confirmChange(client *bz.Client, target botTarget, receiptPhase string) (bz.Object, error) {
	state := target.state
	if code, msg := receiptConflict(state); code != "" {
		failure := bz.Uncertain(msg, bz.Object{"status": "conflict", "error_code": code})
		return nil, target.recordChangeFailure(receiptPhase, failure)
	}
	if state["response_id"] != nil && state["response_id"] != state.Map("plan")["bot_id"] {
		failure := bz.Uncertain("The receipt does not match the target. Check it manually.",
			bz.Object{"status": "conflict", "error_code": "TARGET_CONFLICT"})
		return nil, target.recordChangeFailure(receiptPhase, failure)
	}
	evidence, err := verifyChange(client, target)
	if err != nil {
		return nil, target.recordChangeFailure("verify", err)
	}
	if err = bz.RemoveFile(target.path); err != nil {
		return nil, err
	}
	return evidence, nil
}

// recordChangeFailure keeps the last observed differences if a later attempt
// fails before reading the settings. Only successful verification clears them.
func (target botTarget) recordChangeFailure(phase string, err error) error {
	state := target.state
	plan := state.Map("plan")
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
		return err
	}
	info.With(bz.Subset(plan, "action", "bot_id", "account_id")).With(bz.Object{
		"phase":        phase,
		"repairable":   false,
		"next_command": recoveryCommand(state),
	})
	return failure
}
