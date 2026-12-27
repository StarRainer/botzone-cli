package bot

import (
	"path/filepath"
	"slices"
	"strings"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	ops "github.com/StarRainer/botzone-cli/internal/operations"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

func recoveryCommand(s bz.Object) []string {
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

func Pending(c *bz.Client) (bz.Object, error) {
	_, uid, e := c.Listing("")
	if e != nil {
		return nil, e
	}
	dir, e := c.AccountDirectory("bot", uid)
	if e != nil {
		return nil, e
	}
	lock, e := opstate.Exclusive(dir)
	if e != nil {
		return nil, e
	}
	defer lock.Close()
	records, e := ops.PendingBots(dir, uid)
	if e != nil {
		return nil, e
	}
	operations := []bz.Object{}
	for _, r := range records {
		s := r.State
		p := s.Map("plan")
		row := bz.Subset(p, "action", "bot_id", "game_id", "game", "name")
		if row["bot_id"] == nil {
			row["bot_id"] = s["observed_id"]
			if row["bot_id"] == nil {
				row["bot_id"] = s["response_id"]
			}
		}
		row.With(bz.Subset(s, "operation_id", "differences", "previous_differences", "repairable", "repair_status", "version_id", "source_verified", "settings_verified", "error_code", "phase", "status"))
		if row["status"] == nil {
			row["status"] = "pending"
		}
		row["next_command"] = recoveryCommand(s)
		if code, _ := receiptConflict(s); code != "" {
			row.With(bz.Object{"status": "conflict", "error_code": code, "repairable": false})
		} else if row["repairable"] == true {
			row["next_command"] = []string{"botzone", "bot", "repair", s.String("operation_id")}
		}
		operations = append(operations, row)
	}
	ladder, e := c.AccountDirectory("ladder", uid)
	if e != nil {
		return nil, e
	}
	pending, e := ops.Unresolved(ladder, uid)
	if e != nil {
		return nil, e
	}
	if pending != nil {
		status := "pending"
		if bz.Truth(pending.Record["conflict"]) {
			status = "conflict"
		}
		operations = append(operations, bz.Object{"action": pending.Action, "bot_id": pending.BotID, "status": status, "next_command": pending.Next()})
	}
	return bz.Object{"action": "pending", "account_id": uid, "operations": operations}, nil
}

type botTarget struct {
	uid, dir, path, html string
	state                bz.Object
}

func withBot(c *bz.Client, q Request, fn func(botTarget) (bz.Object, error)) (bz.Object, error) {
	x := botTarget{uid: q.Apply}
	var e error
	if x.uid == "" {
		x.html, x.uid, e = c.Listing("")
		if e != nil {
			return nil, e
		}
	}
	x.dir, e = c.AccountDirectory("bot", x.uid)
	if e != nil {
		return nil, e
	}
	lock, e := opstate.Exclusive(x.dir)
	if e != nil {
		return nil, e
	}
	defer lock.Close()
	if q.Apply != "" {
		x.html, _, e = c.Listing(x.uid)
		if e != nil {
			return nil, e
		}
	}
	if q.Action == "repair" {
		records, e := ops.PendingBots(x.dir, x.uid)
		if e != nil {
			return nil, e
		}
		for _, r := range records {
			if r.State["operation_id"] == q.OperationID {
				if x.state != nil {
					return nil, opstate.InvalidPending()
				}
				x.path = r.Path
				x.state = r.State
			}
		}
		if x.state == nil || !slices.Contains([]string{"create", "publish"}, x.state.Map("plan").String("action")) {
			return nil, bz.Invalid("No matching submission found for the current account. Check botzone bot pending.")
		}
	} else {
		k := q.BotID
		if q.Action == "create" {
			k = opstate.CreationKey(q.Game, q.Name)
		} else if !bz.ValidID(k) {
			return nil, bz.Invalid("A full Bot ID is required.")
		}
		x.path = filepath.Join(x.dir, k+".json")
		x.state, e = ops.LoadBot(x.path, x.uid)
		if e != nil {
			return nil, e
		}
		if x.state != nil {
			p := x.state.Map("plan")
			if !q.Reconcile || p["action"] != q.Action || p["bot_id"] != bz.OrNull(q.BotID) {
				return nil, bz.Uncertain("This target has a pending operation. Verify it with the original command and --reconcile. Do not repeat it.", bz.Object{"error_code": "PENDING_OPERATION", "phase": "preflight", "next_command": recoveryCommand(x.state)})
			}
		} else if q.Reconcile {
			return nil, bz.Invalid("No pending operation for this account and target. Check the original environment, account and target.")
		}
	}
	return fn(x)
}
