package botzone

import (
	"golang.org/x/text/cases"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var operationID = regexp.MustCompile(`^release-[a-f0-9]{24}$`)

func loadBot(path, uid string) (Object, error) {
	state, e := loadState(path, uid, true)
	if e != nil || state == nil {
		return state, e
	}
	p := state.Map("plan")
	if !ValidID(p.String("game_id")) || p.String("name") == "" || state["repair_status"] != nil && !slices.Contains([]string{"sending", "submitted", "rejected"}, state.String("repair_status")) {
		return nil, invalidPending()
	}
	for _, k := range []string{"response_id", "observed_id"} {
		if state[k] != nil && !ValidID(state.String(k)) {
			return nil, invalidPending()
		}
	}
	stem := strings.TrimSuffix(filepath.Base(path), ".json")
	if p["action"] == "create" {
		if id, ok := p["bot_id"]; !ok || id != nil || p.String("game") == "" || creationKey(p.String("game"), p.String("name")) != stem {
			return nil, invalidPending()
		}
	} else if !ValidID(p.String("bot_id")) || p["bot_id"] != stem {
		return nil, invalidPending()
	}
	switch p.String("action") {
	case "create", "publish":
		version, ok := number(p["expected_version"])
		base, has := p["base_version_id"]
		if !ok || !has || !hasSettings(p) || !hasDigest(p) || p.String("language") == "" || p.String("description") == "" || !operationID.MatchString(state.String("operation_id")) {
			return nil, invalidPending()
		}
		if p["action"] == "create" && (base != nil || version != 0) || p["action"] == "publish" && (!ValidID(p.String("base_version_id")) || version <= 0) {
			return nil, invalidPending()
		}
	case "edit", "delete":
		ids := p.List("version_ids")
		if len(ids) == 0 || len(ids) != p.Int("version_count") || !hasSettings(p.Map("settings")) || !ValidID(p.String("version_id")) || !slices.Contains(ids, p["version_id"]) || p["action"] == "edit" && (!hasSettings(p.Map("after")) || settingKeys[p.String("field")] == "") {
			return nil, invalidPending()
		}
		for _, v := range ids {
			if s, ok := v.(string); !ok || !ValidID(s) {
				return nil, invalidPending()
			}
		}
	default:
		return nil, invalidPending()
	}
	return state, nil
}

type botRecord struct {
	path  string
	state Object
}

func pendingBots(dir, uid string) ([]botRecord, error) {
	paths, e := journalPaths(dir)
	if e != nil {
		return nil, e
	}
	var out []botRecord
	for _, path := range paths {
		state, e := loadBot(path, uid)
		if e != nil {
			return nil, e
		}
		if state != nil {
			out = append(out, botRecord{path, state})
		}
	}
	return out, nil
}
func ensureAvailable(dir, uid, id, gid, name, original string) error {
	records, e := pendingBots(dir, uid)
	if e != nil {
		return e
	}
	fold := cases.Fold()
	for _, record := range records {
		if record.path == original {
			continue
		}
		s := record.state
		p := s.Map("plan")
		if id != "" && (p["bot_id"] == id || s["response_id"] == id || s["observed_id"] == id) || gid != "" && p["game_id"] == gid && name != "" && fold.String(strings.TrimSpace(p.String("name"))) == fold.String(strings.TrimSpace(name)) {
			return Uncertain("This Bot has a pending operation. Check botzone bot pending and use the original command with --reconcile.", Object{"error_code": "PENDING_OPERATION", "phase": "preflight", "next_command": []string{"botzone", "bot", "pending"}})
		}
	}
	return nil
}
func (c *Client) checkTarget(dir string, p Object, original, id string) error {
	if id == "" {
		id = p.String("bot_id")
	}
	uid := p.String("account_id")
	if e := ensureAvailable(dir, uid, id, p.String("game_id"), p.String("name"), original); e != nil {
		return e
	}
	return c.checkLadder(uid, id)
}
func recoveryCommand(s Object) []string {
	p := s.Map("plan")
	action := p.String("action")
	if action == "create" || action == "publish" {
		return []string{"botzone", "bot", "repair", s.String("operation_id"), "--reconcile"}
	}
	cmd := []string{"botzone", "bot", action, p.String("bot_id")}
	if action == "edit" {
		field := p.String("field")
		value := settingArgument(field, p.Map("after"))
		if strings.HasPrefix(value, "-") {
			return append(cmd, "--reconcile", field, "--", value)
		}
		cmd = append(cmd, field, value)
	}
	return append(cmd, "--reconcile")
}
func (c *Client) Pending() (Object, error) {
	_, uid, e := c.listing("")
	if e != nil {
		return nil, e
	}
	dir, e := c.accountDirectory("bot", uid)
	if e != nil {
		return nil, e
	}
	lock, e := exclusive(dir)
	if e != nil {
		return nil, e
	}
	defer lock.Close()
	records, e := pendingBots(dir, uid)
	if e != nil {
		return nil, e
	}
	operations := []Object{}
	for _, r := range records {
		s := r.state
		p := s.Map("plan")
		row := subset(p, "action", "bot_id", "game_id", "game", "name")
		if row["bot_id"] == nil {
			row["bot_id"] = s["observed_id"]
			if row["bot_id"] == nil {
				row["bot_id"] = s["response_id"]
			}
		}
		row.With(subset(s, "operation_id", "differences", "previous_differences", "repairable", "repair_status", "version_id", "source_verified", "settings_verified", "error_code", "phase", "status"))
		if row["status"] == nil {
			row["status"] = "pending"
		}
		row["next_command"] = recoveryCommand(s)
		if code, _ := receiptConflict(s); code != "" {
			row.With(Object{"status": "conflict", "error_code": code, "repairable": false})
		} else if row["repairable"] == true {
			row["next_command"] = []string{"botzone", "bot", "repair", s.String("operation_id")}
		}
		operations = append(operations, row)
	}
	ladder, e := c.accountDirectory("ladder", uid)
	if e != nil {
		return nil, e
	}
	pending, e := unresolved(ladder, uid)
	if e != nil {
		return nil, e
	}
	if pending != nil {
		status := "pending"
		if truth(pending.record["conflict"]) {
			status = "conflict"
		}
		operations = append(operations, Object{"action": pending.action, "bot_id": pending.botID, "status": status, "next_command": pending.next()})
	}
	return Object{"action": "pending", "account_id": uid, "operations": operations}, nil
}

type botTarget struct {
	uid, dir, path, html string
	state                Object
}

func (c *Client) withBot(q BotRequest, fn func(botTarget) (Object, error)) (Object, error) {
	x := botTarget{uid: q.Apply}
	var e error
	if x.uid == "" {
		x.html, x.uid, e = c.listing("")
		if e != nil {
			return nil, e
		}
	}
	x.dir, e = c.accountDirectory("bot", x.uid)
	if e != nil {
		return nil, e
	}
	lock, e := exclusive(x.dir)
	if e != nil {
		return nil, e
	}
	defer lock.Close()
	if q.Apply != "" {
		x.html, _, e = c.listing(x.uid)
		if e != nil {
			return nil, e
		}
	}
	if q.Action == "repair" {
		records, e := pendingBots(x.dir, x.uid)
		if e != nil {
			return nil, e
		}
		for _, r := range records {
			if r.state["operation_id"] == q.OperationID {
				if x.state != nil {
					return nil, invalidPending()
				}
				x.path = r.path
				x.state = r.state
			}
		}
		if x.state == nil || !slices.Contains([]string{"create", "publish"}, x.state.Map("plan").String("action")) {
			return nil, Invalid("No matching submission found for the current account. Check botzone bot pending.")
		}
	} else {
		k := q.BotID
		if q.Action == "create" {
			k = creationKey(q.Game, q.Name)
		} else if !ValidID(k) {
			return nil, Invalid("A full Bot ID is required.")
		}
		x.path = filepath.Join(x.dir, k+".json")
		x.state, e = loadBot(x.path, x.uid)
		if e != nil {
			return nil, e
		}
		if x.state != nil {
			p := x.state.Map("plan")
			if !q.Reconcile || p["action"] != q.Action || p["bot_id"] != orNull(q.BotID) {
				return nil, Uncertain("This target has a pending operation. Verify it with the original command and --reconcile. Do not repeat it.", Object{"error_code": "PENDING_OPERATION", "phase": "preflight", "next_command": recoveryCommand(x.state)})
			}
		} else if q.Reconcile {
			return nil, Invalid("No pending operation for this account and target. Check the original environment, account and target.")
		}
	}
	return fn(x)
}
