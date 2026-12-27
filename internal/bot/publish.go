package bot

import (
	"os"
	"path/filepath"
	"strings"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	ops "github.com/StarRainer/botzone-cli/internal/operations"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

// reconcileBot checks a saved submission against the original arguments and verifies
// its remote outcome. An ambiguous record across accounts requires an operation ID.
func reconcileBot(client *bz.Client, target botTarget, request Request) (bz.Object, error) {
	plan := target.state.Map("plan")
	if request.Action == "create" &&
		(request.Language != plan["language"] ||
			(request.Protocol == "simple") != plan["simple_io"] ||
			request.Persistent != plan["persistent"] ||
			request.Public != plan["open_source"]) {
		return nil, bz.Invalid("Use the original creation arguments or look up the operation ID with botzone bot pending.")
	}
	if request.Action != "repair" {
		if request.Description != nil && strings.TrimSpace(*request.Description) != plan["description"] {
			return nil, bz.Invalid("Check the original submission arguments.")
		}
		folders, err := os.ReadDir(filepath.Dir(target.dir))
		if err != nil {
			return nil, err
		}
		for _, dir := range folders {
			if !dir.IsDir() ||
				dir.Name() == target.accountID {
				continue
			}
			otherRecord := filepath.Join(filepath.Dir(target.dir), dir.Name(), filepath.Base(target.path))
			if _, err := os.Lstat(otherRecord); err == nil || !os.IsNotExist(err) {
				return nil, bz.Invalid("Multiple accounts may have the same target. Use botzone bot pending and verify by operation ID.")
			}
		}
	}
	out, err := confirmRelease(client, target)
	if err != nil {
		return nil, err
	}
	return out.With(bz.Object{"reconciled": true}), nil
}

// Release handles creation, publishing and settings repair. Reconciliation
// uses the saved submission record and never uploads the source again.
func Release(client *bz.Client, request Request) (bz.Object, error) {
	var data []byte
	var err error
	if !request.Reconcile && request.Action != "repair" {
		data, err = readSource(request.Source)
		if err != nil {
			return nil, err
		}
	}
	return withBot(client, request, func(target botTarget) (bz.Object, error) {
		if request.Reconcile {
			return reconcileBot(client, target, request)
		}
		if request.Action == "repair" {
			return repair(client, target, request)
		}
		var desc, lang, protocol, persistent any
		if request.Description != nil {
			desc = *request.Description
		}
		if request.Action == "create" {
			lang = request.Language
			protocol = request.Protocol
			persistent = request.Persistent
		}
		slot, err := opstate.NewPreview(
			target.path,
			target.accountID,
			request.Action,
			opstate.LocalPath(request.Source),
			desc,
			request.Public,
			lang,
			protocol,
			persistent,
		)
		if err != nil {
			return nil, err
		}
		if request.ApplyAccountID == "" {
			if err = slot.Begin(false); err != nil {
				return nil, err
			}
		}
		plan, err := releasePlan(client, target, request, data)
		if err != nil {
			return nil, err
		}
		if err = ops.CheckTarget(client, target.dir, plan, "", ""); err != nil {
			return nil, err
		}
		if plan["open_source"] == true && !request.Public {
			warning := "This Bot's source is public. Obtain separate approval for public release, then preview again with --public."
			if request.ApplyAccountID != "" {
				return nil, bz.Invalid(warning)
			}
			return plan.With(bz.Object{
				"dry_run":         true,
				"status":          "preview",
				"ready_to_submit": false,
				"warning":         warning,
			}), nil
		}
		if request.ApplyAccountID == "" {
			if err = slot.Save(plan, nil); err != nil {
				return nil, err
			}
			return plan.With(bz.Object{
				"dry_run":         true,
				"status":          "preview",
				"ready_to_submit": true,
			}), nil
		}
		previous, err := slot.Take("")
		if err != nil {
			return nil, err
		}
		if !previous.Equal(plan) {
			return nil, bz.Invalid("The source, target or settings have changed. Preview again.")
		}
		return submitRelease(client, target, plan, data)
	})
}

// submitRelease saves a pending record before uploading the approved source.
// A lost response leaves enough evidence to verify the release
// without sending the file again.
func submitRelease(client *bz.Client, target botTarget, plan bz.Object, data []byte) (bz.Object, error) {
	body, kind, err := submission(plan, data)
	if err != nil {
		return nil, err
	}
	if err = opstate.Invalidate(target.path); err != nil {
		return nil, err
	}
	target.state, err = opstate.SavePending(target.path, plan, bz.Object{
		"operation_id": "release-" + opstate.RandomKey(12),
		"status":       "pending",
		"phase":        "submit",
	})
	if err != nil {
		return nil, err
	}
	response, err := client.Exchange(bz.Request{
		Path:        "/mybots/create",
		Private:     true,
		Data:        body,
		ContentType: kind,
	})
	var reply bz.Object
	if err == nil {
		reply, err = bz.FormResult(response.Body)
	}
	if bz.ErrorCode(err) == "REJECTED" {
		if err := bz.RemoveFile(target.path); err != nil {
			return nil, err
		}
		return nil, err
	}
	if err == nil {
		target.state["acknowledged"] = true
		target.state.With(ops.Receipt(reply, plan))
		err = opstate.Persist(target.path, target.state)
	}
	if err != nil {
		return nil, target.uncertain(err, "submit")
	}
	// Force verification to fetch a fresh listing after the write.
	target.html = ""
	result, err := confirmRelease(client, target)
	if err != nil {
		return nil, err
	}
	return result.With(bz.Object{"has_warnings": bz.Truth(reply["warnings"])}), nil
}
