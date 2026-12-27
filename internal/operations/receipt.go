package operations

import bz "github.com/StarRainer/botzone-cli/internal/botzone"

// identifier extracts _id from a nested Botzone reference and leaves a
// directly supplied ID unchanged.
func identifier(value any) any {
	if object := bz.AsObject(value); object != nil {
		return object["_id"]
	}
	return value
}

// Receipt checks Bot and version IDs against the plan and each other. It retains IDs
// for recovery and flags an unexpected public release separately.
func Receipt(data, plan bz.Object) bz.Object {
	result := bz.Object{}
	markConflict := func() { result["receipt_conflict"] = true }
	bot := data.Map("bot")
	if _, present := data["bot"]; present && bot == nil {
		markConflict()
	}

	// The same ID can occur at several levels. Keep the first valid value
	// and flag disagreements even if the plan had no ID yet.
	recordID := func(key string, value, expected any) {
		id, _ := value.(string)
		conflictsWithPlan := expected != nil && expected != id
		conflictsWithReceipt := result[key] != nil && result[key] != id
		if !bz.ValidID(id) || conflictsWithPlan || conflictsWithReceipt {
			markConflict()
			return
		}
		result[key] = id
	}
	for _, source := range []bz.Object{data, bot} {
		for _, key := range []string{"botid", "bot_id"} {
			if id, present := source[key]; present {
				recordID("response_id", id, plan["bot_id"])
			}
		}
		if id, present := source["version_id"]; present {
			recordID("version_id", id, plan["version_id"])
		}
		for key, planKey := range map[string]string{"author_id": "account_id", "game_id": "game_id"} {
			if value, present := source[key]; present && !bz.Same(value, plan[planKey]) {
				markConflict()
			}
		}
	}
	if id, present := bot["_id"]; present {
		recordID("response_id", id, plan["bot_id"])
	}
	if user, present := bot["user"]; present && identifier(user) != plan["account_id"] {
		markConflict()
	}
	if game, present := bot["game"]; present && identifier(game) != plan["game_id"] && identifier(game) != plan["game"] {
		markConflict()
	}
	if name, present := bot["name"]; present && name != plan["name"] {
		markConflict()
	}
	if extension, present := bot["extension"]; present && plan["language"] != nil && extension != plan["language"] {
		markConflict()
	}

	settings := plan
	if after := plan.Map("after"); after != nil {
		settings = after
	} else if saved := plan.Map("settings"); saved != nil {
		settings = saved
	}
	if settings["open_source"] == false && bot["opensource"] == true {
		result["visibility_conflict"] = true
		markConflict()
	}

	if _, present := bot["versions"]; present {
		botID := plan.String("bot_id")
		if botID == "" {
			botID = result.String("response_id")
		}
		ids := receiptVersionIDs(bot.List("versions"), plan, botID)
		if len(ids) == 0 {
			markConflict()
			return result
		}
		if plan["version_ids"] != nil && !bz.Same(ids, plan["version_ids"]) {
			markConflict()
		}
		// A publication must append one version directly after the approved base.
		if baseID := plan["base_version_id"]; baseID != nil && (len(ids) < 2 || ids[len(ids)-2] != baseID) {
			markConflict()
		}
		recordID("version_id", ids[len(ids)-1], plan["version_id"])
	}
	if id := result.String("version_id"); id != "" && (id == plan.String("bot_id") || id == result.String("response_id")) {
		markConflict()
	}
	return result
}

// receiptVersionIDs returns version IDs in server order, or nil if the history has
// the wrong length, repeated IDs or inconsistent version numbers.
func receiptVersionIDs(items []any, plan bz.Object, botID string) []string {
	count := plan.Int("version_count")
	if count == 0 {
		// Botzone numbers versions from zero. A release plan names the new version.
		count = plan.Int("version") + 1
		if plan["expected_version"] != nil {
			count = plan.Int("expected_version") + 1
		}
	}
	if len(items) == 0 || len(items) != count {
		return nil
	}
	ids := make([]string, 0, count)
	for index, item := range items {
		id, _ := identifier(item).(string)
		if order, present := bz.AsObject(item)["ver"]; present && !bz.Same(order, index) {
			return nil
		}
		ids = append(ids, id)
	}
	if !bz.ValidVersionIDs(botID, ids) {
		return nil
	}
	return ids
}
