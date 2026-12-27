package storage

import (
	"errors"
	"os"
	"path/filepath"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

// uploadKey derives a stable record filename from the remote path.
func uploadKey(remote string) string { return fileio.Digest([]byte(remote))[:32] + ".json" }

// storageJournals checks pending uploads and finds the account's target record.
// An overlap blocks changes but still permits usage and verification requests.
func storageJournals(dir, accountID string, q Request) (string, []bz.Object, error) {
	paths, err := opstate.JournalPaths(dir)
	if err != nil {
		return "", nil, err
	}
	plans := []bz.Object{}
	record := ""
	// Usage lists pending uploads and verify can resolve one. Other operations
	// must leave both the pending file and its parent directories untouched.
	checkConflicts := q.Action != "usage" && q.Action != "verify"
	for _, path := range paths {
		state, err := opstate.LoadState(path, accountID, true)
		if err != nil {
			return "", nil, err
		}
		plan := state.Map("plan")
		remote := plan.String("remote")
		if len(plan) != 5 || plan["action"] != "upload" || !fileio.HasDigest(plan) ||
			RemotePath(remote) != nil || filepath.Base(path) != uploadKey(remote) {
			return "", nil, opstate.InvalidPending()
		}
		plans = append(plans, plan)
		if remote == q.Remote {
			if record != "" {
				return "", nil, opstate.InvalidPending()
			}
			record = path
		}
		if checkConflicts && (overlaps(q.Remote, remote) ||
			(q.Target != "" && overlaps(q.destination(), remote))) {
			return "", nil, bz.Uncertain("This path overlaps a pending upload. Use botzone storage verify. Do not resubmit.",
				plan, bz.Object{
					"phase":        "preflight",
					"error_code":   "PENDING_OPERATION",
					"uploaded":     nil,
					"verified":     false,
					"verification": "unverified",
				})
		}
	}
	if record == "" && checkConflicts {
		record = filepath.Join(dir, uploadKey(q.Remote))
		if _, err := os.Lstat(record); !errors.Is(err, os.ErrNotExist) {
			return "", nil, bz.Invalid("Conflicting local storage records. Verify manually.")
		}
	}
	return record, plans, nil
}
