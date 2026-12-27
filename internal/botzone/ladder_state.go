package botzone

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
)

type pendingLadder struct {
	action, botID string
	record        Object
}

func appendEvent(dir, event string, fields Object) (Object, error) {
	row := fields.Clone().With(Object{"event": event, "utc": Timestamp()})
	path := filepath.Join(dir, "events.jsonl")
	if st, e := os.Lstat(path); e == nil && !st.Mode().IsRegular() {
		return nil, Invalid("Invalid challenge record path.")
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	raw := legacyJSON(row.Clone().With(Object{"format": journalFormat}))
	if raw == "" {
		return nil, InvalidResponse()
	}
	if _, e = f.WriteString(raw + "\n"); e != nil {
		return nil, e
	}
	return row, f.Sync()
}
func records(dir string) (map[string]Object, error) {
	path := filepath.Join(dir, "events.jsonl")
	latest := map[string]Object{}
	receipts := map[string]string{}
	st, e := os.Lstat(path)
	if errors.Is(e, os.ErrNotExist) {
		return latest, nil
	}
	if e != nil || !st.Mode().IsRegular() {
		return nil, Invalid("Invalid challenge record path.")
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
			return nil, invalidPending()
		}
		entry, e := ParseObject(line)
		if e != nil {
			return nil, invalidPending()
		}
		key, ev := entry.String("request_id"), entry.String("event")
		if key == "" || !slices.Contains([]string{"sending", "submitted", "verified", "rejected"}, ev) {
			return nil, invalidPending()
		}
		received := ev == "submitted" || ev == "verified"
		_, hasID := entry["match_id"]
		if v, exists := entry["submitted"]; exists && v != received || hasID != received {
			return nil, invalidPending()
		}
		for _, k := range []string{"ranked_confirmed", "finished"} {
			v, ok := entry[k]
			if !ok {
				v = false
			}
			if v != (ev == "verified") {
				return nil, invalidPending()
			}
		}
		mid := entry.String("match_id")
		if prev := latest[key]; prev != nil {
			allowed := prev["event"] == "sending" && (ev == "submitted" || ev == "rejected") || prev["event"] == "submitted" && ev == "verified"
			if !allowed || prev["match_id"] != nil && prev["match_id"] != mid {
				return nil, invalidPending()
			}
			for _, k := range []string{"bot", "opponent", "strategy", "before"} {
				if !same(entry[k], prev[k]) {
					return nil, invalidPending()
				}
			}
		}
		if received {
			if !ValidID(mid) || entry.List("before") == nil || slices.Contains(entry.List("before"), any(mid)) || receipts[mid] != "" && receipts[mid] != key {
				return nil, invalidPending()
			}
			receipts[mid] = key
		}
		latest[key] = entry
	}
	return latest, nil
}

var requestID = regexp.MustCompile(`^[0-9a-f]{32}$`)

func unresolved(dir, uid string) (*pendingLadder, error) {
	var pending *pendingLadder
	latest, e := records(dir)
	if e != nil {
		return nil, e
	}
	for _, entry := range latest {
		if entry["event"] != "sending" && entry["event"] != "submitted" {
			continue
		}
		bot := entry.Map("bot")
		if pending != nil || entry["format"] != journalFormat || !requestID.MatchString(entry.String("request_id")) || !hasSettings(bot) || bot["author_id"] != uid || !ValidID(bot.String("bot_id")) || !ValidID(bot.String("version_id")) {
			return nil, invalidPending()
		}
		pending = &pendingLadder{"challenge", bot.String("bot_id"), entry.Without("format")}
	}
	state, e := loadState(filepath.Join(dir, "switch.json"), uid, true)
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
		v, ok := number(plan["version"])
		_, has := plan["ranked_version_id"]
		if pending != nil || !leaving && plan["action"] != "join" || !hasSettings(plan) || !ValidID(plan.String("bot_id")) || !ValidID(plan.String("version_id")) || !ValidID(plan.String("game_id")) || !ok || v < 0 || plan["ranked"] != leaving || !has || plan["ranked_version_id"] != version {
			return nil, invalidPending()
		}
		pending = &pendingLadder{plan.String("action"), plan.String("bot_id"), plan}
	}
	return pending, nil
}
func (p *pendingLadder) next() []string {
	return []string{"botzone", "ladder", p.action, p.botID, "--reconcile"}
}
func (p *pendingLadder) problem() error {
	return Uncertain("A ladder operation is pending. Verify the original result. Do not resubmit.", Object{"phase": "preflight", "error_code": "PENDING_OPERATION", "next_command": p.next()})
}
func (c *Client) checkLadder(uid, id string) error {
	dir, e := c.accountDirectory("ladder", uid)
	if e != nil || id == "" {
		return e
	}
	pending, e := unresolved(dir, uid)
	if e != nil {
		return e
	}
	if pending != nil && pending.botID == id {
		return pending.problem()
	}
	return nil
}
