package bot

import (
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	ops "github.com/StarRainer/botzone-cli/internal/operations"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

// canRepairSettings restricts repair to protocol and process mode changes on a newly
// created, enabled, unranked Bot.
// A previous repair still awaiting verification blocks another write.
func canRepairSettings(state, live, differences bz.Object) bool {
	if state.Map("plan")["action"] != "create" ||
		state["repair_status"] == "sending" ||
		state["repair_status"] == "submitted" ||
		live["disabled"] != false ||
		live["ranked"] != false {
		return false
	}
	for field := range differences {
		if field != "simple_io" && field != "persistent" {
			return false
		}
	}
	return true
}

// repairPlan builds a correction for the protocol and process mode while preserving
// the live description and source visibility.
func repairPlan(client *bz.Client, target botTarget, live bz.Object) (bz.Object, error) {
	p := target.state.Map("plan")
	if err := ops.CheckTarget(client, target.dir, p, target.path, live.String("bot_id")); err != nil {
		return nil, err
	}
	f, err := parseControls(target.html)
	if err != nil {
		return nil, err
	}
	if err = f.verifyEdit(p.String("game_id"), p["simple_io"] == true); err != nil {
		return nil, err
	}
	before := settings(live)
	after := before.Clone().With(bz.Subset(p, "simple_io", "persistent"))
	return bz.Subset(live, "bot_id", "version_id", "name", "game", "game_id").With(bz.Object{
		"settings":              before,
		"after":                 after,
		"confirmation_required": after["open_source"],
	}), nil
}

// saveRepairPreview binds public exposure to a fresh confirmation code.
func saveRepairPreview(slot *opstate.Preview, target botTarget, plan bz.Object) (bz.Object, error) {
	warning := "Restore the planned runtime settings for all versions."
	if plan["confirmation_required"] == true {
		plan.With(bz.Object{
			"confirmation": "public-" + opstate.RandomKey(8),
			"expires_at":   opstate.UnixTime() + opstate.PreviewLifetime,
		})
		warning += " This keeps the source public and could expose it again. " +
			"Obtain separate approval for public access."
	}
	if err := slot.Save(plan, nil); err != nil {
		return nil, err
	}
	return target.facts().With(plan).With(bz.Object{
		"action":  "repair",
		"dry_run": true,
		"status":  "preview",
		"warning": warning,
	}), nil
}

// submitRepair persists the sending state before the single settings request.
// Reconciliation never enters this path while delivery remains uncertain.
func submitRepair(client *bz.Client, target botTarget, plan bz.Object) (bz.Object, error) {
	state := target.state
	fields, err := editForm(plan)
	if err != nil {
		return nil, err
	}
	if err = opstate.Invalidate(target.path); err != nil {
		return nil, err
	}
	state.With(bz.Object{
		"repair_status": "sending",
		"repairable":    false,
		"status":        "pending",
		"phase":         "repair",
	})
	if err = opstate.Persist(target.path, state); err != nil {
		return nil, err
	}
	reply, err := client.Submit("/mybots/modify", fields)
	if bz.ErrorCode(err) == "REJECTED" {
		state["repair_status"] = "rejected"
		if err := opstate.Persist(target.path, state); err != nil {
			return nil, err
		}
		return nil, err
	}
	if err == nil {
		receiptTarget := state.Map("plan").Clone().With(bz.Subset(plan, "bot_id", "version_id"))
		state.With(ops.Receipt(reply, receiptTarget))
		state["repair_status"] = "submitted"
		err = opstate.Persist(target.path, state)
	}
	if err != nil {
		return nil, target.uncertain(err, "repair")
	}
	target.html = ""
	out, err := confirmRelease(client, target)
	if err != nil {
		return nil, err
	}
	return out.With(bz.Object{"repaired": true, "changed": true}), nil
}

// repair previews or applies a settings correction after rechecking the remote
// differences. If the settings already match, it resolves the
// pending record without another write.
func repair(client *bz.Client, target botTarget, request Request) (bz.Object, error) {
	state := target.state
	slot, err := opstate.NewPreview(target.path, target.accountID, "repair", request.OperationID)
	if err != nil {
		return nil, err
	}
	var old bz.Object
	if request.ApplyAccountID == "" {
		err = slot.Begin(false)
	} else if state["repair_status"] != "sending" && state["repair_status"] != "submitted" {
		old, err = slot.Take(request.Confirmation)
	}
	if err != nil {
		return nil, err
	}
	state["repairable"] = false
	if err = opstate.Persist(target.path, state); err != nil {
		return nil, err
	}
	finish := func(live bz.Object) (bz.Object, error) {
		r, err := target.finish(live)
		if err != nil {
			return nil, err
		}
		return r.With(bz.Object{"reconciled": true, "changed": false}), nil
	}
	live, err := verifyRelease(client, target, true)
	if err != nil {
		return nil, err
	}
	if len(state.Map("differences")) == 0 {
		return finish(live)
	}
	plan, err := repairPlan(client, target, live)
	if err != nil {
		return nil, err
	}
	if request.ApplyAccountID == "" {
		return saveRepairPreview(slot, target, plan)
	}
	if old == nil || !opstate.Stable(old).Equal(plan) {
		return nil, bz.Invalid("The remote differences have changed. Review them and preview again.")
	}
	if err = checkConfirmation(old, request.Confirmation); err != nil {
		return nil, err
	}
	if plan["confirmation_required"] == true {
		target.html, _, err = client.Listing(target.accountID)
		if err != nil {
			return nil, err
		}
		live, err = verifyRelease(client, target, true)
		if err != nil {
			return nil, err
		}
		if len(state.Map("differences")) == 0 {
			return finish(live)
		}
		current, err := repairPlan(client, target, live)
		if err != nil {
			return nil, err
		}
		if !current.Equal(plan) {
			return nil, bz.Invalid("The remote differences have changed. Review them and preview again.")
		}
		if err = checkConfirmation(old, request.Confirmation); err != nil {
			return nil, err
		}
	}
	return submitRepair(client, target, plan)
}
