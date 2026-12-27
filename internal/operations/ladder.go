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

type PendingLadder struct {
	Action, BotID string
	Record        bz.Object
}

func AppendEvent(dir, event string, fields bz.Object) (bz.Object, error) {
	row := fields.Clone().With(bz.Object{"event": event, "utc": bz.Timestamp()})
	path := filepath.Join(dir, "events.jsonl")
	if st, e := os.Lstat(path); e == nil && !st.Mode().IsRegular() {
		return nil, bz.Invalid("Invalid challenge record path.")
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	raw := opstate.LegacyJSON(row.Clone().With(bz.Object{"format": opstate.JournalFormat}))
	if raw == "" {
		return nil, bz.InvalidResponse()
	}
	if _, e = f.WriteString(raw + "\n"); e != nil {
		return nil, e
	}
	return row, f.Sync()
}

func Records(dir string) (map[string]bz.Object, error) {
	path := filepath.Join(dir, "events.jsonl")
	latest := map[string]bz.Object{}
	receipts := map[string]string{}
	st, e := os.Lstat(path)
	if errors.Is(e, os.ErrNotExist) {
		return latest, nil
	}
	if e != nil || !st.Mode().IsRegular() {
		return nil, bz.Invalid("Invalid challenge record path.")
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	reader := bufio.NewReader(f)
	for {
		line, e := reader.ReadBytes('\n')
		if len(line) == 0 && e == io.EOF {
			break
		}
		if e != nil {
			return nil, opstate.InvalidPending()
		}
		entry, e := bz.ParseObject(line)
		if e != nil {
			return nil, opstate.InvalidPending()
		}
		key, ev := entry.String("request_id"), entry.String("event")
		if key == "" || !slices.Contains([]string{"sending", "submitted", "verified", "rejected"}, ev) {
			return nil, opstate.InvalidPending()
		}
		received := ev == "submitted" || ev == "verified"
		_, hasID := entry["match_id"]
		if v, exists := entry["submitted"]; exists && v != received || hasID != received {
			return nil, opstate.InvalidPending()
		}
		for _, k := range []string{"ranked_confirmed", "finished"} {
			v, ok := entry[k]
			if !ok {
				v = false
			}
			if v != (ev == "verified") {
				return nil, opstate.InvalidPending()
			}
		}
		mid := entry.String("match_id")
		if prev := latest[key]; prev != nil {
			allowed := prev["event"] == "sending" && (ev == "submitted" || ev == "rejected") || prev["event"] == "submitted" && ev == "verified"
			if !allowed || prev["match_id"] != nil && prev["match_id"] != mid {
				return nil, opstate.InvalidPending()
			}
			for _, k := range []string{"bot", "opponent", "strategy", "before"} {
				if !bz.Same(entry[k], prev[k]) {
					return nil, opstate.InvalidPending()
				}
			}
		}
		if received {
			if !bz.ValidID(mid) || entry.List("before") == nil || slices.Contains(entry.List("before"), any(mid)) || receipts[mid] != "" && receipts[mid] != key {
				return nil, opstate.InvalidPending()
			}
			receipts[mid] = key
		}
		latest[key] = entry
	}
	return latest, nil
}

var RequestID = regexp.MustCompile(`^[0-9a-f]{32}$`)

func Unresolved(dir, uid string) (*PendingLadder, error) {
	var pending *PendingLadder
	latest, e := Records(dir)
	if e != nil {
		return nil, e
	}
	for _, entry := range latest {
		if entry["event"] != "sending" && entry["event"] != "submitted" {
			continue
		}
		bot := entry.Map("bot")
		if pending != nil || entry["format"] != opstate.JournalFormat || !RequestID.MatchString(entry.String("request_id")) || !bz.HasSettings(bot) || bot["author_id"] != uid || !bz.ValidID(bot.String("bot_id")) || !bz.ValidID(bot.String("version_id")) {
			return nil, opstate.InvalidPending()
		}
		pending = &PendingLadder{"challenge", bot.String("bot_id"), entry.Without("format")}
	}
	state, e := opstate.LoadState(filepath.Join(dir, "switch.json"), uid, true)
	if e != nil {
		return nil, e
	}
	if state != nil {
		plan := state.Map("plan")
		leaving := plan["action"] == "leave"
		var version any
		if leaving {
			version = plan["version_id"]
		}
		v, ok := bz.Number(plan["version"])
		_, has := plan["ranked_version_id"]
		if pending != nil || !leaving && plan["action"] != "join" || !bz.HasSettings(plan) || !bz.ValidID(plan.String("bot_id")) || !bz.ValidID(plan.String("version_id")) || !bz.ValidID(plan.String("game_id")) || !ok || v < 0 || plan["ranked"] != leaving || !has || plan["ranked_version_id"] != version {
			return nil, opstate.InvalidPending()
		}
		pending = &PendingLadder{plan.String("action"), plan.String("bot_id"), plan}
	}
	return pending, nil
}

func (p *PendingLadder) Next() []string {
	return []string{"botzone", "ladder", p.Action, p.BotID, "--reconcile"}
}

func (p *PendingLadder) Problem() error {
	return bz.Uncertain("A ladder operation is pending. Verify the original result. Do not resubmit.", bz.Object{"phase": "preflight", "error_code": "PENDING_OPERATION", "next_command": p.Next()})
}

func CheckLadder(c *bz.Client, uid, id string) error {
	dir, e := c.AccountDirectory("ladder", uid)
	if e != nil || id == "" {
		return e
	}
	pending, e := Unresolved(dir, uid)
	if e != nil {
		return e
	}
	if pending != nil && pending.BotID == id {
		return pending.Problem()
	}
	return nil
}
