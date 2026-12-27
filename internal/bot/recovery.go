package bot

import (
	"errors"
	"strings"

	"github.com/StarRainer/botzone-cli/internal/bot/query"
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	ops "github.com/StarRainer/botzone-cli/internal/operations"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

// facts collects the saved verification evidence for the caller.
// A Bot ID observed on the platform takes precedence
// over the original plan or receipt.
func (target botTarget) facts() bz.Object {
	plan := target.state.Map("plan")
	out := bz.Subset(target.state, "operation_id", "version_id", "created",
		"source_verified", "settings_verified", "differences", "previous_differences",
		"repairable", "repair_status", "acknowledged")
	out.With(bz.Subset(plan, "action", "account_id", "bot_id"))
	if target.state["observed_id"] != nil {
		out["bot_id"] = target.state["observed_id"]
	} else if out["bot_id"] == nil {
		out["bot_id"] = target.state["response_id"]
	}
	return out
}

// record persists the current phase, outcome and repair eligibility so a later
// invocation can resume verification.
func (target botTarget) record(status, code, phase string, repairable bool) error {
	target.state.With(bz.Object{
		"status":     status,
		"error_code": code,
		"phase":      phase,
		"repairable": repairable,
	})
	return opstate.Persist(target.path, target.state)
}

// uncertain invalidates the preview and records an unresolved write.
// It returns the verification command and preserves any rate limit instructions.
func (target botTarget) uncertain(cause error, phase string) error {
	details := bz.ErrorInfo(cause)
	code := details.String("error_code")
	if err := opstate.Invalidate(target.path); err != nil {
		return err
	}
	if err := target.record("pending", code, phase, false); err != nil {
		return err
	}
	message := "The submission is unconfirmed. Check it with --reconcile. Do not resubmit."
	if code == "RATE_LIMITED" {
		message = "Botzone is rate limiting requests. Pause and verify later with --reconcile. Do not resubmit."
	}
	return bz.Uncertain(message, details, bz.Object{
		"phase":        phase,
		"next_command": recoveryCommand(target.state),
	}, target.facts())
}

// stop saves a verification failure and directs the caller to repair or reconcile the
// original operation. Only a repairable mismatch can retain its repair preview.
func (target botTarget) stop(code, msg, status string, repairable bool) error {
	if !repairable {
		if err := opstate.Invalidate(target.path); err != nil {
			return err
		}
	}
	if err := target.record(status, code, "verify", repairable); err != nil {
		return err
	}
	next := recoveryCommand(target.state)
	if repairable {
		next = []string{
			"botzone",
			"bot",
			"repair",
			target.state.String("operation_id"),
		}
	}
	return bz.Uncertain(strings.TrimRight(msg, ".")+". Check the original submission record. Do not resubmit.", bz.Object{
		"error_code":   code,
		"phase":        "verify",
		"status":       status,
		"next_command": next,
	}, target.facts())
}

// checkVisibility flags a public listing or detail page when the approved plan
// required private source.
func checkVisibility(row bz.Object, private bool) error {
	if private && row["open_source"] == true {
		return bz.Uncertain(
			"The plan requires private source, but the list or details show public access. Verify visibility immediately.",
			bz.Object{
				"error_code":        "VISIBILITY_CONFLICT",
				"status":            "conflict",
				"bot_id":            row["bot_id"],
				"settings_verified": false,
				"differences":       bz.Object{"open_source": bz.Object{"expected": false, "actual": true}},
			},
		)
	}
	return nil
}

// observe compares the account listing, version history and downloaded source digest
// with the saved plan. The submission receipt alone cannot
// identify the new version reliably.
func observe(client *bz.Client, target botTarget) (bz.Object, error) {
	state := target.state
	plan := state.Map("plan")
	if code, msg := receiptConflict(state); code != "" {
		return nil, target.stop(code, msg, "conflict", false)
	}
	if target.html == "" {
		src, _, err := client.Listing(target.accountID)
		if err != nil {
			return nil, err
		}
		target.html = src
	}
	bots, err := query.Inventory(target.html)
	if err != nil {
		return nil, err
	}
	matches := matching(bots, plan.String("game_id"), plan.String("name"))
	if len(matches) == 0 {
		return nil, target.stop("WRITE_UNKNOWN", "The target does not yet appear in your Bot list", "pending", false)
	}
	id := matches[0]
	for _, v := range []any{plan["bot_id"], state["response_id"], state["observed_id"]} {
		if len(matches) != 1 || v != nil && v != id {
			return nil, target.stop("TARGET_CONFLICT", "Could not identify a unique submission target", "conflict", false)
		}
	}
	row, err := query.SingleBot(bots, id)
	if err != nil {
		return nil, err
	}
	if err = checkVisibility(row, plan["open_source"] == false); err != nil {
		return nil, err
	}
	live, err := query.Public(client, id, true)
	if err != nil {
		return nil, err
	}
	if live["author_id"] != target.accountID || live["bot_id"] != id {
		return nil, target.stop("TARGET_CONFLICT", "The Bot or its owner does not match", "conflict", false)
	}
	if err = checkVisibility(live, plan["open_source"] == false); err != nil {
		return nil, err
	}
	if live["name"] != plan["name"] ||
		live["game_id"] != plan["game_id"] ||
		live.Int("version") != plan.Int("expected_version") ||
		live["latest_extension"] != plan["language"] {
		return nil, target.stop("TARGET_CONFLICT", "The account, game, name, language or version does not match", "conflict", false)
	}
	history := live["history"].([][]any)
	base, version := plan["base_version_id"], live["version_id"]
	if base != nil && (len(history) < 2 || history[len(history)-2][0] != base) ||
		version == base ||
		state["version_id"] != nil && state["version_id"] != version {
		return nil, target.stop("TARGET_CONFLICT", "The original or new version ID has changed", "conflict", false)
	}
	state.With(bz.Object{
		"observed_id": id,
		"version_id":  version,
		"created":     true,
	})
	if err = opstate.Persist(target.path, state); err != nil {
		return nil, err
	}
	diff := bz.Differences(settings(plan), live)
	delete(state, "previous_differences")
	state.With(bz.Object{
		"differences":       diff,
		"settings_verified": len(diff) == 0,
	})
	for _, k := range []string{
		"version",
		"name",
		"description",
		"simple_io",
		"persistent",
		"open_source",
	} {
		if row[k] != live[k] {
			state["settings_verified"] = false
			return nil, target.stop("LISTING_MISMATCH", "The Bot list and details disagree. Could not verify the settings", "pending", false)
		}
	}
	if err = query.CheckListing(bots, live); err != nil {
		return nil, err
	}
	_, evidence, err := query.DownloadSource(client, live, live, true)
	if err != nil {
		return nil, err
	}
	state["source_verified"] = evidence["sha256"] == plan["sha256"]
	if state["source_verified"] != true {
		return nil, target.stop("SOURCE_MISMATCH", "The remote source digest differs from the submitted digest", "conflict", false)
	}
	return live, nil
}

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

// verifyRelease checks the source and settings independently.
// A verified upload with different runtime settings may be repairable without
// publishing another version.
func verifyRelease(client *bz.Client, target botTarget, repair bool) (bz.Object, error) {
	state := target.state
	previous := state.Map("differences")
	if len(previous) > 0 {
		state["previous_differences"] = previous
	}
	for _, k := range []string{
		"created",
		"source_verified",
		"settings_verified",
		"differences",
		"repairable",
	} {
		delete(state, k)
	}
	live, err := observe(client, target)
	if err != nil {
		var p *bz.Problem
		if errors.As(err, &p) {
			if p.Details["operation_id"] != nil {
				return nil, err
			}
			if bz.ErrorCode(err) == "VISIBILITY_CONFLICT" {
				delete(state, "previous_differences")
				state.With(bz.Object{
					"observed_id":       p.Details["bot_id"],
					"settings_verified": false,
					"differences":       p.Details["differences"],
				})
				return nil, target.stop("VISIBILITY_CONFLICT", p.Message, "conflict", false)
			}
		}
		return nil, target.uncertain(err, "verify")
	}
	diff := state.Map("differences")
	if len(diff) > 0 {
		repairable := canRepairSettings(state, live, diff)
		if !previous.Equal(diff) {
			if err = opstate.Invalidate(target.path); err != nil {
				return nil, err
			}
		}
		if !repair || !repairable {
			return nil, target.stop(
				"SETTINGS_MISMATCH",
				"The Bot and source are verified, but the runtime settings differ from the plan",
				"partial",
				repairable,
			)
		}
		if err = target.record("partial", "SETTINGS_MISMATCH", "verify", true); err != nil {
			return nil, err
		}
	}
	return live, nil
}

// finish clears the approval and pending record after verification.
// The receipt leaves compilation and runtime status
// unknown because neither was tested.
func (target botTarget) finish(live bz.Object) (bz.Object, error) {
	p := target.state.Map("plan")
	if target.state["repair_status"] == "sending" || target.state["repair_status"] == "submitted" {
		target.state["repair_status"] = "verified"
	}
	r := target.facts().With(bz.Object{
		"status":      "verified",
		"game_id":     p["game_id"],
		"compilation": "unknown",
		"runtime":     "unknown",
		"version":     live["version"],
		"sha256":      p["sha256"],
		"bytes":       p["bytes"],
		"dry_run":     false,
		"settings":    switched(live),
		"verified_at": bz.Timestamp(),
	})
	if err := opstate.Invalidate(target.path); err != nil {
		return nil, err
	}
	if err := bz.RemoveFile(target.path); err != nil {
		return nil, err
	}
	return r, nil
}

// confirmRelease removes the pending record only after the submitted source and
// settings have both been verified.
func confirmRelease(client *bz.Client, target botTarget) (bz.Object, error) {
	live, err := verifyRelease(client, target, false)
	if err != nil {
		return nil, err
	}
	return target.finish(live)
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
		warning := "Restore the planned runtime settings for all versions."
		if plan["confirmation_required"] == true {
			plan.With(bz.Object{
				"confirmation": "public-" + opstate.RandomKey(8),
				"expires_at":   opstate.UnixTime() + opstate.PreviewLifetime,
			})
			warning += " This keeps the source public and could expose it again. " +
				"Obtain separate approval for public access."
		}
		if err = slot.Save(plan, nil); err != nil {
			return nil, err
		}
		return target.facts().With(plan).With(bz.Object{
			"action":  "repair",
			"dry_run": true,
			"status":  "preview",
			"warning": warning,
		}), nil
	}
	if old == nil || !opstate.Stable(old).Equal(plan) {
		return nil, bz.Invalid("The remote differences have changed. Review them and preview again.")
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
		expires, _ := old["expires_at"].(float64)
		if !current.Equal(plan) || opstate.UnixTime() >= expires {
			return nil, bz.Invalid("Approval to make the source public has expired. Preview and confirm again.")
		}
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
	fields, err := editForm(plan)
	if err != nil {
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
