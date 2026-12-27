package bot

import (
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
	pending, err := ops.UnresolvedLadder(ladder, accountID)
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
			"next_command": pending.ReconcileArgs(),
		})
	}
	return bz.Object{
		"action":     "pending",
		"account_id": accountID,
		"operations": operations,
	}, nil
}
