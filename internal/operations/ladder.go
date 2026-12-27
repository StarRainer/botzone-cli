package operations

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

// PendingLadder identifies the sole unresolved challenge or membership change
// for an account. Record is the saved plan or latest challenge event.
type PendingLadder struct {
	Action, BotID string
	Record        bz.Object
}

// AppendEvent appends and syncs a timestamped challenge event, adding the journal
// format only to the copy written to disk.
func AppendEvent(dir, event string, fields bz.Object) (bz.Object, error) {
	row := fields.Clone().With(bz.Object{"event": event, "utc": bz.Timestamp()})
	path := filepath.Join(dir, "events.jsonl")
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return nil, bz.Invalid("Invalid challenge record path.")
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw := opstate.LegacyJSON(row.Clone().With(bz.Object{"format": opstate.JournalFormat}))
	if raw == "" {
		return nil, bz.InvalidResponse()
	}
	if _, err = file.WriteString(raw + "\n"); err != nil {
		return nil, err
	}
	return row, file.Sync()
}

// Records replays the challenge log and returns the last event per request.
// A truncated line may hide a submission, so even the final line needs a newline.
func Records(dir string) (map[string]bz.Object, error) {
	path := filepath.Join(dir, "events.jsonl")
	latest := map[string]bz.Object{}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return latest, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return nil, bz.Invalid("Invalid challenge record path.")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	matchOwners := map[string]string{}
	reader := bufio.NewReader(file)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) == 0 && err == io.EOF {
			break
		}
		if err != nil {
			return nil, opstate.InvalidPending()
		}
		entry, err := bz.ParseObject(line)
		if err != nil || !validEvent(entry) {
			return nil, opstate.InvalidPending()
		}

		requestID := entry.String("request_id")
		if previous := latest[requestID]; previous != nil && !validTransition(previous, entry) {
			return nil, opstate.InvalidPending()
		}
		// The match must be new to this challenge and belong to just one request.
		if _, received := entry["match_id"]; received {
			matchID := entry.String("match_id")
			before := entry.List("before")
			if !bz.ValidID(matchID) || before == nil || slices.Contains(before, any(matchID)) {
				return nil, opstate.InvalidPending()
			}
			if owner := matchOwners[matchID]; owner != "" && owner != requestID {
				return nil, opstate.InvalidPending()
			}
			matchOwners[matchID] = requestID
		}
		latest[requestID] = entry
	}
	return latest, nil
}

// validEvent checks that the receipt and completion flags agree with the challenge
// stage before the event enters the replayed history.
func validEvent(entry bz.Object) bool {
	event := entry.String("event")
	events := []string{"sending", "submitted", "verified", "rejected"}
	if entry.String("request_id") == "" || !slices.Contains(events, event) {
		return false
	}
	received := event == "submitted" || event == "verified"
	if _, hasMatch := entry["match_id"]; hasMatch != received {
		return false
	}
	if submitted, present := entry["submitted"]; present && submitted != received {
		return false
	}
	for _, key := range []string{"ranked_confirmed", "finished"} {
		value, present := entry[key]
		if !present {
			value = false
		}
		if value != (event == "verified") {
			return false
		}
	}
	return true
}

// validTransition allows a sending event to become submitted or rejected, and a
// submitted event to become verified. The participants, strategy and prior
// matches must stay the same.
func validTransition(previous, next bz.Object) bool {
	switch previous["event"] {
	case "sending":
		if next["event"] != "submitted" && next["event"] != "rejected" {
			return false
		}
	case "submitted":
		if next["event"] != "verified" || previous["match_id"] != next.String("match_id") {
			return false
		}
	default:
		return false
	}
	for _, key := range []string{"bot", "opponent", "strategy", "before"} {
		if !bz.Same(next[key], previous[key]) {
			return false
		}
	}
	return true
}

var RequestID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// UnresolvedLadder checks the account's challenge log and join/leave record together.
// More than one outstanding operation makes automatic recovery ambiguous.
func UnresolvedLadder(dir, accountID string) (*PendingLadder, error) {
	latest, err := Records(dir)
	if err != nil {
		return nil, err
	}
	var pending *PendingLadder
	for _, entry := range latest {
		if entry["event"] != "sending" && entry["event"] != "submitted" {
			continue
		}
		if pending != nil || entry["format"] != opstate.JournalFormat || !RequestID.MatchString(entry.String("request_id")) {
			return nil, opstate.InvalidPending()
		}
		bot := entry.Map("bot")
		if !bz.HasSettings(bot) || bot["author_id"] != accountID ||
			!bz.ValidID(bot.String("bot_id")) || !bz.ValidID(bot.String("version_id")) {
			return nil, opstate.InvalidPending()
		}
		pending = &PendingLadder{
			Action: "challenge",
			BotID:  bot.String("bot_id"),
			Record: entry.Without("format"),
		}
	}

	record, err := opstate.LoadState(filepath.Join(dir, "switch.json"), accountID, true)
	if err != nil {
		return nil, err
	}
	if record == nil {
		return pending, nil
	}
	plan := record.Map("plan")
	if pending != nil || !validSwitch(plan) {
		return nil, opstate.InvalidPending()
	}
	return &PendingLadder{
		Action: plan.String("action"),
		BotID:  plan.String("bot_id"),
		Record: plan,
	}, nil
}

// validSwitch checks the Bot and version recorded before a ladder change. A join
// starts unranked and a leave must identify the currently ranked version.
func validSwitch(plan bz.Object) bool {
	if !hasV1Settings(plan) || !bz.ValidID(plan.String("bot_id")) ||
		!bz.ValidID(plan.String("version_id")) || !bz.ValidID(plan.String("game_id")) {
		return false
	}
	version, ok := bz.Number(plan["version"])
	if !ok || version < 0 {
		return false
	}

	// A switch records the state before the write. Joining starts unranked,
	// while leaving must identify the exact version already on the ladder.
	rankedID, present := plan["ranked_version_id"]
	if !present {
		return false
	}
	switch plan["action"] {
	case "join":
		return plan["ranked"] == false && rankedID == nil
	case "leave":
		return plan["ranked"] == true && rankedID == plan["version_id"]
	default:
		return false
	}
}

// ReconcileArgs returns the argument list for reconciling the pending action
// without submitting it again.
func (p *PendingLadder) ReconcileArgs() []string {
	return []string{"botzone", "ladder", p.Action, p.BotID, "--reconcile"}
}

// Problem reports the unresolved ladder action and includes the command
// that can verify its outcome.
func (p *PendingLadder) Problem() error {
	return bz.Uncertain(
		"A ladder operation is pending. Verify the original result. Do not resubmit.",
		bz.Object{"phase": "preflight", "error_code": "PENDING_OPERATION", "next_command": p.ReconcileArgs()},
	)
}

// CheckLadder checks for a pending action on the same Bot when its ID is known. An
// invalid ladder record blocks the check.
func CheckLadder(client *bz.Client, accountID, botID string) error {
	dir, err := client.AccountDirectory("ladder", accountID)
	if err != nil || botID == "" {
		return err
	}
	pending, err := UnresolvedLadder(dir, accountID)
	if err != nil {
		return err
	}
	if pending != nil && pending.BotID == botID {
		return pending.Problem()
	}
	return nil
}
