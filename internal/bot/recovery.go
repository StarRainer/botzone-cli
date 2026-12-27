package bot

import (
	"errors"
	"strings"

	"github.com/StarRainer/botzone-cli/internal/bot/query"
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	ops "github.com/StarRainer/botzone-cli/internal/operations"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

func (x botTarget) facts() bz.Object {
	p := x.state.Map("plan")
	out := bz.Subset(x.state, "operation_id", "version_id", "created", "source_verified", "settings_verified", "differences", "previous_differences", "repairable", "repair_status", "acknowledged")
	out.With(bz.Subset(p, "action", "account_id", "bot_id"))
	if x.state["observed_id"] != nil {
		out["bot_id"] = x.state["observed_id"]
	} else if out["bot_id"] == nil {
		out["bot_id"] = x.state["response_id"]
	}
	return out
}

func (x botTarget) record(status, code, phase string, repairable bool) error {
	x.state.With(bz.Object{"status": status, "error_code": code, "phase": phase, "repairable": repairable})
	return opstate.Persist(x.path, x.state)
}

func (x botTarget) uncertain(cause error, phase string) error {
	details := bz.ErrorInfo(cause)
	code := details.String("error_code")
	if e := opstate.Invalidate(x.path); e != nil {
		return e
	}
	if e := x.record("pending", code, phase, false); e != nil {
		return e
	}
	message := "The submission is unconfirmed. Check it with --reconcile. Do not resubmit."
	if code == "RATE_LIMITED" {
		message = "Botzone is rate limiting requests. Pause and verify later with --reconcile. Do not resubmit."
	}
	return bz.Uncertain(message, details, bz.Object{"phase": phase, "next_command": recoveryCommand(x.state)}, x.facts())
}

func (x botTarget) stop(code, msg, status string, repairable bool) error {
	if !repairable {
		if e := opstate.Invalidate(x.path); e != nil {
			return e
		}
	}
	if e := x.record(status, code, "verify", repairable); e != nil {
		return e
	}
	next := recoveryCommand(x.state)
	if repairable {
		next = []string{"botzone", "bot", "repair", x.state.String("operation_id")}
	}
	return bz.Uncertain(strings.TrimRight(msg, ".")+". Check the original submission record. Do not resubmit.", bz.Object{"error_code": code, "phase": "verify", "status": status, "next_command": next}, x.facts())
}

func checkVisibility(row bz.Object, private bool) error {
	if private && row["open_source"] == true {
		return bz.Uncertain("The plan requires private source, but the list or details show public access. Verify visibility immediately.", bz.Object{"error_code": "VISIBILITY_CONFLICT", "status": "conflict", "bot_id": row["bot_id"], "settings_verified": false, "differences": bz.Object{"open_source": bz.Object{"expected": false, "actual": true}}})
	}
	return nil
}

func observe(c *bz.Client, x botTarget) (bz.Object, error) {
	state := x.state
	p := state.Map("plan")
	if code, msg := receiptConflict(state); code != "" {
		return nil, x.stop(code, msg, "conflict", false)
	}
	if x.html == "" {
		src, _, e := c.Listing(x.uid)
		if e != nil {
			return nil, e
		}
		x.html = src
	}
	bots, e := query.Inventory(x.html)
	if e != nil {
		return nil, e
	}
	matches := matching(bots, p.String("game_id"), p.String("name"))
	if len(matches) == 0 {
		return nil, x.stop("WRITE_UNKNOWN", "The target does not yet appear in your Bot list", "pending", false)
	}
	id := matches[0]
	for _, v := range []any{p["bot_id"], state["response_id"], state["observed_id"]} {
		if len(matches) != 1 || v != nil && v != id {
			return nil, x.stop("TARGET_CONFLICT", "Could not identify a unique submission target", "conflict", false)
		}
	}
	row, e := query.SingleBot(bots, id)
	if e != nil {
		return nil, e
	}
	if e = checkVisibility(row, p["open_source"] == false); e != nil {
		return nil, e
	}
	live, e := query.Public(c, id, true)
	if e != nil {
		return nil, e
	}
	if live["author_id"] != x.uid || live["bot_id"] != id {
		return nil, x.stop("TARGET_CONFLICT", "The Bot or its owner does not match", "conflict", false)
	}
	if e = checkVisibility(live, p["open_source"] == false); e != nil {
		return nil, e
	}
	if live["name"] != p["name"] || live["game_id"] != p["game_id"] || live.Int("version") != p.Int("expected_version") || live["latest_extension"] != p["language"] {
		return nil, x.stop("TARGET_CONFLICT", "The account, game, name, language or version does not match", "conflict", false)
	}
	history := live["history"].([][]any)
	base, version := p["base_version_id"], live["version_id"]
	if base != nil && (len(history) < 2 || history[len(history)-2][0] != base) || version == base || state["version_id"] != nil && state["version_id"] != version {
		return nil, x.stop("TARGET_CONFLICT", "The original or new version ID has changed", "conflict", false)
	}
	state.With(bz.Object{"observed_id": id, "version_id": version, "created": true})
	if e = opstate.Persist(x.path, state); e != nil {
		return nil, e
	}
	diff := bz.Differences(settings(p), live)
	delete(state, "previous_differences")
	state.With(bz.Object{"differences": diff, "settings_verified": len(diff) == 0})
	for _, k := range []string{"version", "name", "description", "simple_io", "persistent", "open_source"} {
		if row[k] != live[k] {
			state["settings_verified"] = false
			return nil, x.stop("LISTING_MISMATCH", "The Bot list and details disagree. Could not verify the settings", "pending", false)
		}
	}
	if e = query.CheckListing(bots, live); e != nil {
		return nil, e
	}
	_, evidence, e := query.DownloadSource(c, live, live, true)
	if e != nil {
		return nil, e
	}
	state["source_verified"] = evidence["sha256"] == p["sha256"]
	if state["source_verified"] != true {
		return nil, x.stop("SOURCE_MISMATCH", "The remote source digest differs from the submitted digest", "conflict", false)
	}
	return live, nil
}

func verifyRelease(c *bz.Client, x botTarget, repair bool) (bz.Object, error) {
	state := x.state
	previous := state.Map("differences")
	if len(previous) > 0 {
		state["previous_differences"] = previous
	}
	for _, k := range []string{"created", "source_verified", "settings_verified", "differences", "repairable"} {
		delete(state, k)
	}
	live, e := observe(c, x)
	if e != nil {
		var p *bz.Problem
		if errors.As(e, &p) {
			if p.Details["operation_id"] != nil {
				return nil, e
			}
			if bz.ErrorCode(e) == "VISIBILITY_CONFLICT" {
				delete(state, "previous_differences")
				state.With(bz.Object{"observed_id": p.Details["bot_id"], "settings_verified": false, "differences": p.Details["differences"]})
				return nil, x.stop("VISIBILITY_CONFLICT", p.Message, "conflict", false)
			}
		}
		return nil, x.uncertain(e, "verify")
	}
	diff := state.Map("differences")
	if len(diff) > 0 {
		safe := state.Map("plan")["action"] == "create" && state["repair_status"] != "sending" && state["repair_status"] != "submitted" && live["disabled"] == false && live["ranked"] == false
		for k := range diff {
			if k != "simple_io" && k != "persistent" {
				safe = false
			}
		}
		if !previous.Equal(diff) {
			if e = opstate.Invalidate(x.path); e != nil {
				return nil, e
			}
		}
		if !repair || !safe {
			return nil, x.stop("SETTINGS_MISMATCH", "The Bot and source are verified, but the runtime settings differ from the plan", "partial", safe)
		}
		if e = x.record("partial", "SETTINGS_MISMATCH", "verify", true); e != nil {
			return nil, e
		}
	}
	return live, nil
}

func (x botTarget) finish(live bz.Object) (bz.Object, error) {
	p := x.state.Map("plan")
	if x.state["repair_status"] == "sending" || x.state["repair_status"] == "submitted" {
		x.state["repair_status"] = "verified"
	}
	r := x.facts().With(bz.Object{"status": "verified", "game_id": p["game_id"], "compilation": "unknown", "runtime": "unknown", "version": live["version"], "sha256": p["sha256"], "bytes": p["bytes"], "dry_run": false, "settings": switched(live), "verified_at": bz.Timestamp()})
	if e := opstate.Invalidate(x.path); e != nil {
		return nil, e
	}
	if e := bz.RemoveFile(x.path); e != nil {
		return nil, e
	}
	return r, nil
}

func confirmRelease(c *bz.Client, x botTarget) (bz.Object, error) {
	live, e := verifyRelease(c, x, false)
	if e != nil {
		return nil, e
	}
	return x.finish(live)
}

func repairPlan(c *bz.Client, x botTarget, live bz.Object) (bz.Object, error) {
	p := x.state.Map("plan")
	if e := ops.CheckTarget(c, x.dir, p, x.path, live.String("bot_id")); e != nil {
		return nil, e
	}
	f, e := parseControls(x.html)
	if e != nil {
		return nil, e
	}
	if e = f.verifyEdit(p.String("game_id"), p["simple_io"] == true); e != nil {
		return nil, e
	}
	before := settings(live)
	after := before.Clone().With(bz.Subset(p, "simple_io", "persistent"))
	return bz.Subset(live, "bot_id", "version_id", "name", "game", "game_id").With(bz.Object{"settings": before, "after": after, "confirmation_required": after["open_source"]}), nil
}

func repair(c *bz.Client, x botTarget, q Request) (bz.Object, error) {
	state := x.state
	slot, e := opstate.NewPreview(x.path, x.uid, "repair", q.OperationID)
	if e != nil {
		return nil, e
	}
	var old bz.Object
	if q.Apply == "" {
		e = slot.Begin(false)
	} else if state["repair_status"] != "sending" && state["repair_status"] != "submitted" {
		old, e = slot.Take(q.Confirmation)
	}
	if e != nil {
		return nil, e
	}
	state["repairable"] = false
	if e = opstate.Persist(x.path, state); e != nil {
		return nil, e
	}
	finish := func(live bz.Object) (bz.Object, error) {
		r, e := x.finish(live)
		if e != nil {
			return nil, e
		}
		return r.With(bz.Object{"reconciled": true, "changed": false}), nil
	}
	live, e := verifyRelease(c, x, true)
	if e != nil {
		return nil, e
	}
	if len(state.Map("differences")) == 0 {
		return finish(live)
	}
	plan, e := repairPlan(c, x, live)
	if e != nil {
		return nil, e
	}
	if q.Apply == "" {
		warning := "Restore the planned runtime settings for all versions."
		if plan["confirmation_required"] == true {
			plan.With(bz.Object{"confirmation": "public-" + opstate.RandomKey(8), "expires_at": opstate.UnixTime() + opstate.PreviewLifetime})
			warning += " This keeps the source public and could expose it again. Obtain separate approval for public access."
		}
		if e = slot.Save(plan, nil); e != nil {
			return nil, e
		}
		return x.facts().With(plan).With(bz.Object{"action": "repair", "dry_run": true, "status": "preview", "warning": warning}), nil
	}
	if old == nil || !opstate.Stable(old).Equal(plan) {
		return nil, bz.Invalid("The remote differences have changed. Review them and preview again.")
	}
	if plan["confirmation_required"] == true {
		x.html, _, e = c.Listing(x.uid)
		if e != nil {
			return nil, e
		}
		live, e = verifyRelease(c, x, true)
		if e != nil {
			return nil, e
		}
		if len(state.Map("differences")) == 0 {
			return finish(live)
		}
		current, e := repairPlan(c, x, live)
		if e != nil {
			return nil, e
		}
		expires, _ := old["expires_at"].(float64)
		if !current.Equal(plan) || opstate.UnixTime() >= expires {
			return nil, bz.Invalid("Approval to make the source public has expired. Preview and confirm again.")
		}
	}
	if e = opstate.Invalidate(x.path); e != nil {
		return nil, e
	}
	state.With(bz.Object{"repair_status": "sending", "repairable": false, "status": "pending", "phase": "repair"})
	if e = opstate.Persist(x.path, state); e != nil {
		return nil, e
	}
	fields, e := editForm(plan)
	if e != nil {
		return nil, e
	}
	reply, e := c.Submit("/mybots/modify", fields)
	if bz.ErrorCode(e) == "REJECTED" {
		state["repair_status"] = "rejected"
		if err := opstate.Persist(x.path, state); err != nil {
			return nil, err
		}
		return nil, e
	}
	if e == nil {
		target := state.Map("plan").Clone().With(bz.Subset(plan, "bot_id", "version_id"))
		state.With(ops.Receipt(reply, target))
		state["repair_status"] = "submitted"
		e = opstate.Persist(x.path, state)
	}
	if e != nil {
		return nil, x.uncertain(e, "repair")
	}
	x.html = ""
	out, e := confirmRelease(c, x)
	if e != nil {
		return nil, e
	}
	return out.With(bz.Object{"repaired": true, "changed": true}), nil
}
