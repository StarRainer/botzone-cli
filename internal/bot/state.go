package bot

import (
	"path/filepath"
	"slices"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	ops "github.com/StarRainer/botzone-cli/internal/operations"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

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
