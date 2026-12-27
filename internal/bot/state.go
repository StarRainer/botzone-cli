package bot

import (
	"path/filepath"
	"slices"
	"strings"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	ops "github.com/StarRainer/botzone-cli/internal/operations"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

// recoveryCommand reconstructs the argument list for verification.
// Release records use the operation ID so recovery does not
// need the original source file.
func recoveryCommand(state bz.Object) []string {
	plan := state.Map("plan")
	action := plan.String("action")
	if action == "create" || action == "publish" {
		return []string{
			"botzone",
			"bot",
			"repair",
			state.String("operation_id"),
			"--reconcile",
		}
	}
	cmd := []string{"botzone", "bot", action, plan.String("bot_id")}
	if action == "edit" {
		field := plan.String("field")
		value := settingArgument(field, plan.Map("after"))
		if strings.HasPrefix(value, "-") {
			return append(cmd, "--reconcile", field, "--", value)
		}
		cmd = append(cmd, field, value)
	}
	return append(cmd, "--reconcile")
}

// Pending lists unresolved Bot and ladder operations for the signed-in account.
func Pending(client *bz.Client) (bz.Object, error) {
	_, accountID, err := client.Listing("")
	if err != nil {
		return nil, err
	}
	dir, err := client.AccountDirectory("bot", accountID)
	if err != nil {
		return nil, err
	}
	lock, err := opstate.Exclusive(dir)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	records, err := ops.PendingBots(dir, accountID)
	if err != nil {
		return nil, err
	}
	operations := []bz.Object{}
	for _, record := range records {
		state := record.State
		plan := state.Map("plan")
		row := bz.Subset(plan, "action", "bot_id", "game_id", "game", "name")
		if row["bot_id"] == nil {
			row["bot_id"] = state["observed_id"]
			if row["bot_id"] == nil {
				row["bot_id"] = state["response_id"]
			}
		}
		row.With(bz.Subset(state, "operation_id", "differences", "previous_differences",
			"repairable", "repair_status", "version_id", "source_verified",
			"settings_verified", "error_code", "phase", "status"))
		if row["status"] == nil {
			row["status"] = "pending"
		}
		row["next_command"] = recoveryCommand(state)
		if code, _ := receiptConflict(state); code != "" {
			row.With(bz.Object{
				"status":     "conflict",
				"error_code": code,
				"repairable": false,
			})
		} else if row["repairable"] == true {
			row["next_command"] = []string{"botzone", "bot", "repair", state.String("operation_id")}
		}
		operations = append(operations, row)
	}
	ladder, err := client.AccountDirectory("ladder", accountID)
	if err != nil {
		return nil, err
	}
	pending, err := ops.Unresolved(ladder, accountID)
	if err != nil {
		return nil, err
	}
	if pending != nil {
		status := "pending"
		if bz.Truth(pending.Record["conflict"]) {
			status = "conflict"
		}
		operations = append(operations, bz.Object{
			"action":       pending.Action,
			"bot_id":       pending.BotID,
			"status":       status,
			"next_command": pending.Next(),
		})
	}
	return bz.Object{
		"action":     "pending",
		"account_id": accountID,
		"operations": operations,
	}, nil
}

type botTarget struct {
	accountID, dir, path, html string
	state                      bz.Object
}

// withBot holds the account lock while loading the operation record and running the
// handler. A new Bot has no ID yet, so creation records use the game and name.
func withBot(client *bz.Client, request Request, run func(botTarget) (bz.Object, error)) (bz.Object, error) {
	target := botTarget{accountID: request.ApplyAccountID}
	var err error
	if target.accountID == "" {
		target.html, target.accountID, err = client.Listing("")
		if err != nil {
			return nil, err
		}
	}
	target.dir, err = client.AccountDirectory("bot", target.accountID)
	if err != nil {
		return nil, err
	}
	lock, err := opstate.Exclusive(target.dir)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	if request.ApplyAccountID != "" {
		target.html, _, err = client.Listing(target.accountID)
		if err != nil {
			return nil, err
		}
	}
	if request.Action == "repair" {
		records, err := ops.PendingBots(target.dir, target.accountID)
		if err != nil {
			return nil, err
		}
		for _, record := range records {
			if record.State["operation_id"] == request.OperationID {
				if target.state != nil {
					return nil, opstate.InvalidPending()
				}
				target.path = record.Path
				target.state = record.State
			}
		}
		if target.state == nil ||
			!slices.Contains([]string{"create", "publish"}, target.state.Map("plan").String("action")) {
			return nil, bz.Invalid("No matching submission found for the current account. Check botzone bot pending.")
		}
	} else {
		recordKey := request.BotID
		if request.Action == "create" {
			recordKey = opstate.CreationKey(request.Game, request.Name)
		} else if !bz.ValidID(recordKey) {
			return nil, bz.Invalid("A full Bot ID is required.")
		}
		target.path = filepath.Join(target.dir, recordKey+".json")
		target.state, err = ops.LoadBot(target.path, target.accountID)
		if err != nil {
			return nil, err
		}
		if target.state != nil {
			plan := target.state.Map("plan")
			if !request.Reconcile ||
				plan["action"] != request.Action ||
				plan["bot_id"] != bz.OrNull(request.BotID) {
				return nil, bz.Uncertain(
					"This target has a pending operation. Verify it with the original command and --reconcile. Do not repeat it.",
					bz.Object{
						"error_code":   "PENDING_OPERATION",
						"phase":        "preflight",
						"next_command": recoveryCommand(target.state),
					},
				)
			}
		} else if request.Reconcile {
			return nil, bz.Invalid("No pending operation for this account and target. Check the original environment, account and target.")
		}
	}
	return run(target)
}
