package bot

import (
	"errors"
	"strings"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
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

// verifyRelease checks the source and settings independently.
// A verified upload with different runtime settings may be repairable without
// publishing another version.
func verifyRelease(client *bz.Client, target botTarget, allowRepairableMismatch bool) (bz.Object, error) {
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
	live, err := collectAndRecordEvidence(client, target)
	if err != nil {
		var mismatch *releaseMismatch
		if errors.As(err, &mismatch) {
			return nil, target.stop(mismatch.code, mismatch.message, mismatch.status, false)
		}
		var p *bz.Problem
		if errors.As(err, &p) && bz.ErrorCode(err) == "VISIBILITY_CONFLICT" {
			delete(state, "previous_differences")
			state.With(bz.Object{
				"observed_id":       p.Details["bot_id"],
				"settings_verified": false,
				"differences":       p.Details["differences"],
			})
			return nil, target.stop("VISIBILITY_CONFLICT", p.Message, "conflict", false)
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
		if !allowRepairableMismatch || !repairable {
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
