package bot

import (
	"net/url"
	"slices"
	"strings"

	"github.com/StarRainer/botzone-cli/internal/bot/query"
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
	ops "github.com/StarRainer/botzone-cli/internal/operations"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

// snapshotHistory reproduces the ordered [version_id, disabled] pairs used by
// existing previews. Unknown switch values must hash as null rather than false.
func snapshotHistory(history query.VersionHistory) ([]string, string) {
	ids := make([]string, len(history))
	pairs := make([][2]any, len(history))
	for i, version := range history {
		ids[i] = version.ID
		pairs[i] = [2]any{version.ID, version.Disabled}
	}
	return ids, fileio.Digest([]byte(opstate.LegacyJSON(pairs)))
}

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
	live, history, err := query.PublicWithHistory(client, id)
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
	ids, digest := snapshotHistory(history)
	return bz.Subset(live, "bot_id", "name", "game", "game_id", "version_id", "ranked").With(bz.Object{
		"account_id":      accountID,
		"version_count":   len(history),
		"version_ids":     ids,
		"history_sha256":  digest,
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

// saveChangePreview binds a short-lived code to destructive or public writes.
func saveChangePreview(slot *opstate.Preview, plan bz.Object) (bz.Object, error) {
	if plan["confirmation_required"] == true {
		prefix := "public"
		if plan["action"] == "delete" {
			prefix = "delete"
		}
		plan.With(bz.Object{
			"confirmation": prefix + "-" + opstate.RandomKey(8),
			"expires_at":   opstate.UnixTime() + opstate.PreviewLifetime,
		})
	}
	if err := slot.Save(plan, nil); err != nil {
		return nil, err
	}
	return plan.With(bz.Object{"dry_run": true, "changed": false}), nil
}

// submitChange sends a single approved edit or deletion. Re-read sensitive
// targets and check expiry again just before committing the pending record.
func submitChange(client *bz.Client, target botTarget, request Request, value any, plan, saved bz.Object) (bz.Object, error) {
	var err error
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
	response, err := client.Submit(endpoint, fields)
	if bz.ErrorCode(err) == "REJECTED" {
		if removeErr := bz.RemoveFile(target.path); removeErr != nil {
			return nil, removeErr
		}
		return nil, err
	}
	if err == nil {
		target.state.With(ops.Receipt(response, plan))
		err = opstate.Persist(target.path, target.state)
	}
	if err != nil {
		return nil, target.recordChangeFailure("submit", err)
	}
	target.html = ""
	return confirmChange(client, target, "submit")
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
			evidence, err := confirmChange(client, target, "verify")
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
			return saveChangePreview(slot, plan)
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
		evidence, err := submitChange(client, target, request, value, plan, saved)
		if err != nil {
			return nil, err
		}
		return result.With(evidence).With(bz.Object{"dry_run": false, "changed": true}), nil
	})
}
