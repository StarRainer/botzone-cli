package bot

import (
	"slices"
	"strings"

	"github.com/StarRainer/botzone-cli/internal/bot/query"
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
	ops "github.com/StarRainer/botzone-cli/internal/operations"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

var checkOrder = []string{
	"form",
	"game",
	"name_length",
	"name_available",
	"description",
	"switches",
	"language",
	"protocol",
	"account",
	"no_pending",
	"source",
}

// checkPending checks for unresolved writes against the proposed name and each
// existing Bot with that name. The caller holds the account lock.
func checkPending(client *bz.Client, folder, accountID, gameID, name string, conflicts []string) error {
	if err := ops.EnsureAvailable(folder, accountID, "", gameID, name, ""); err != nil {
		return err
	}
	for _, botID := range conflicts {
		if err := ops.EnsureAvailable(folder, accountID, botID, gameID, name, ""); err != nil {
			return err
		}
		if err := ops.CheckLadder(client, accountID, botID); err != nil {
			return err
		}
	}
	return nil
}

// Check reports creation blockers without reserving a preview. A missing
// source file argument allows callers to discover supported compilers first.
func Check(client *bz.Client, request Request) (bz.Object, error) {
	if (request.Language != "" || request.Protocol != "") && request.Source == "" {
		return nil, bz.Invalid("For a full check, provide the language, protocol and source file together.")
	}
	html, accountID, err := client.Listing("")
	if err != nil {
		return nil, err
	}
	form, err := parseControls(html)
	if err != nil {
		return nil, err
	}
	bots, err := query.Inventory(html)
	if err != nil {
		return nil, err
	}
	result := form.checks(bots, request)
	checks := result.Map("checks")
	checks["account"] = true
	if err = ops.CheckLadder(client, accountID, ""); err != nil {
		return nil, err
	}
	folder, err := client.AccountDirectory("bot", accountID)
	if err != nil {
		return nil, err
	}
	gameID, name := result.String("game_id"), strings.TrimSpace(request.Name)
	checks["no_pending"] = nil
	conflicts := result["conflicts"].([]string)
	if gameID != "" {
		// A lock failure prevents the check itself. Only a completed lookup
		// can classify a pending operation as a creation blocker.
		lock, err := opstate.Exclusive(folder)
		if err != nil {
			return nil, err
		}
		err = checkPending(client, folder, accountID, gameID, name, conflicts)
		lock.Close()
		if err != nil && bz.ErrorCode(err) == "" {
			return nil, err
		}
		checks["no_pending"] = err == nil
	}
	checks["source"] = nil
	if request.Source != "" {
		source, err := readSource(request.Source)
		checks["source"] = err == nil
		if err == nil {
			result.With(fileio.Metadata(source))
		}
	}
	blockers := []string{}
	complete := request.Source != ""
	for _, k := range checkOrder {
		if checks[k] == false {
			blockers = append(blockers, k)
		}
		if checks[k] == nil {
			complete = false
		}
	}
	return result.With(bz.Object{
		"action":             "check",
		"account_id":         accountID,
		"game":               strings.TrimSpace(request.Game),
		"name":               name,
		"dry_run":            true,
		"language":           bz.OrNull(request.Language),
		"protocol":           bz.OrNull(request.Protocol),
		"persistent":         request.Persistent,
		"open_source":        request.Public,
		"blockers":           blockers,
		"complete":           complete,
		"ready_to_create":    complete && len(blockers) == 0,
		"only_name_conflict": complete && slices.Equal(blockers, []string{"name_available"}) && len(conflicts) == 1,
		"ready_to_submit":    false,
	}), nil
}
