package operations

import bz "github.com/StarRainer/botzone-cli/internal/botzone"

func identifier(v any) any {
	if m := bz.AsObject(v); m != nil {
		return m["_id"]
	}
	return v
}

// Receipt checks the server's Bot and version identifiers against the approved plan.
func Receipt(data, plan bz.Object) bz.Object {
	result := bz.Object{}
	bad := func() { result["receipt_conflict"] = true }
	bot := data.Map("bot")
	if _, ok := data["bot"]; ok && bot == nil {
		bad()
	}
	pin := func(k string, v, want any) {
		s, _ := v.(string)
		if !bz.ValidID(s) || want != nil && want != s || result[k] != nil && result[k] != s {
			bad()
		} else {
			result[k] = s
		}
	}
	for _, r := range []bz.Object{data, bot} {
		for _, k := range []string{"botid", "bot_id"} {
			if v, ok := r[k]; ok {
				pin("response_id", v, plan["bot_id"])
			}
		}
		if v, ok := r["version_id"]; ok {
			pin("version_id", v, plan["version_id"])
		}
		for k, expected := range map[string]string{"author_id": "account_id", "game_id": "game_id"} {
			if v, ok := r[k]; ok && !bz.Same(v, plan[expected]) {
				bad()
			}
		}
	}
	if v, ok := bot["_id"]; ok {
		pin("response_id", v, plan["bot_id"])
	}
	if v, ok := bot["user"]; ok && identifier(v) != plan["account_id"] {
		bad()
	}
	if v, ok := bot["game"]; ok && identifier(v) != plan["game_id"] && identifier(v) != plan["game"] {
		bad()
	}
	if v, ok := bot["name"]; ok && v != plan["name"] {
		bad()
	}
	if v, ok := bot["extension"]; ok && plan["language"] != nil && v != plan["language"] {
		bad()
	}
	expected := plan
	if plan.Map("after") != nil {
		expected = plan.Map("after")
	} else if plan.Map("settings") != nil {
		expected = plan.Map("settings")
	}
	if expected["open_source"] == false && bot["opensource"] == true {
		result["visibility_conflict"] = true
		bad()
	}
	if _, ok := bot["versions"]; ok {
		items := bot.List("versions")
		count := plan.Int("version_count")
		if count == 0 {
			count = plan.Int("version") + 1
			if plan["expected_version"] != nil {
				count = plan.Int("expected_version") + 1
			}
		}
		if len(items) == 0 || len(items) != count {
			bad()
			return result
		}
		ids := []string{}
		seen := map[string]bool{}
		for i, v := range items {
			id, _ := identifier(v).(string)
			if !bz.ValidID(id) || seen[id] {
				bad()
				return result
			}
			if order, ok := bz.AsObject(v)["ver"]; ok && !bz.Same(order, i) {
				bad()
				return result
			}
			ids = append(ids, id)
			seen[id] = true
		}
		if plan["version_ids"] != nil && !bz.Same(ids, plan["version_ids"]) || plan["base_version_id"] != nil && (count < 2 || ids[count-2] != plan["base_version_id"]) {
			bad()
		}
		pin("version_id", ids[count-1], plan["version_id"])
	}
	return result
}
