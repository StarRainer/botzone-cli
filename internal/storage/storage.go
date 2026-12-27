// Package storage manages account files and verifies transfers against local digests.
package storage

import (
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

// Request describes a remote path and the files involved in one operation.
// Target is a new name for rename, a root-relative path for copy or move.
// Local is an existing upload or verification source. Out must be a new file.
type Request struct {
	Action string
	Remote string
	Target string
	Local  string
	Out    string
	opstate.WriteOptions
}

// preparePreview binds the action to its paths. Only uploads include a local source
// in the legacy request fingerprint. Starting a new preview retires old approvals.
func (q Request) preparePreview(record, accountID string) (*opstate.Preview, error) {
	var source any
	if q.Action == "upload" {
		source = opstate.LocalPath(q.Local)
	}
	slot, err := opstate.NewPreview(record, accountID, q.Action, q.Remote, bz.OrNull(q.Target), source)
	if err != nil {
		return nil, err
	}
	if q.ApplyAccountID == "" {
		if err := slot.Begin(false); err != nil {
			return nil, err
		}
	}
	return slot, nil
}

// saveOrConsumePreview records a dry run or consumes the exact matching approval.
// Only compare a fresh plan against the approval when applying the operation.
func (q Request) saveOrConsumePreview(slot *opstate.Preview, plan bz.Object, match opstate.Compatible) error {
	if q.ApplyAccountID == "" {
		return slot.Save(plan, nil)
	}
	return slot.ConsumeAndCompare(plan, q.Confirmation, match)
}

// Run validates paths and dispatches a storage request for one account.
// It holds the account lock while handling previews and pending upload records.
func Run(c *bz.Client, q Request) (bz.Object, error) {
	if err := q.validatePaths(); err != nil {
		return nil, err
	}

	accountID := q.ApplyAccountID
	apply := accountID != ""
	if !apply {
		_, id, err := c.Listing("")
		if err != nil {
			return nil, err
		}
		accountID = id
	}

	var record string
	var plans []bz.Object
	var slot *opstate.Preview
	var err error
	if q.Action != "list" && q.Action != "download" {
		folder, err := c.AccountDirectory("storage", accountID)
		if err != nil {
			return nil, err
		}
		lock, err := opstate.Exclusive(folder)
		if err != nil {
			return nil, err
		}
		defer lock.Close()
		if apply {
			if _, _, err = c.Listing(accountID); err != nil {
				return nil, err
			}
		}
		record, plans, err = storageJournals(folder, accountID, q)
		if err != nil {
			return nil, err
		}
		if q.Action != "verify" && q.Action != "usage" {
			slot, err = q.preparePreview(record, accountID)
			if err != nil {
				return nil, err
			}
		}
	}

	var result bz.Object
	switch q.Action {
	case "usage", "list":
		d, err := readDirectory(c, q.Remote, false)
		if err != nil {
			return nil, err
		}
		result = d.info()
		if q.Action == "usage" {
			delete(result, "entries")
			result["pending_uploads"] = plans
		}
	case "mkdir":
		result, err = createDirectory(c, q, slot)
	case "upload":
		result, err = upload(c, q, accountID, record, slot)
	case "download", "verify":
		result, err = downloadOrVerify(c, q, record, plans)
	case "delete":
		result, err = deleteTarget(c, q, slot)
	case "move", "rename", "copy":
		result, err = transferTree(c, q, slot)
	default:
		return nil, bz.Invalid("Unknown storage operation.")
	}
	if err != nil {
		return nil, err
	}

	if slot != nil && q.Action != "upload" {
		result["verified"] = apply
		result["verification"] = "plan"
		if apply {
			result["verification"] = "tree"
		}
	}
	return result.With(bz.Object{
		"action":     q.Action,
		"account_id": accountID,
		"dry_run":    slot != nil && !apply,
	}), nil
}

// createDirectory previews any missing parents and verifies the final directory
// after creation. An existing directory requires no remote change.
func createDirectory(c *bz.Client, q Request, slot *opstate.Preview) (bz.Object, error) {
	_, _, paths, err := directoryPlan(c, q.Remote)
	if err != nil {
		return nil, err
	}
	plan := bz.Object{"remote": q.Remote, "new_directories": paths}
	if err = q.saveOrConsumePreview(slot, plan, nil); err != nil {
		return nil, err
	}
	if q.ApplyAccountID != "" && len(paths) > 0 {
		if _, err = makeDirs(c, paths); err != nil {
			return nil, err
		}
		if _, err = readDirectory(c, q.Remote, true); err != nil {
			return nil, err
		}
	}
	return plan, nil
}
