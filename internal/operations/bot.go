package operations

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/text/cases"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

var SettingKeys = map[string]string{"description": "description", "protocol": "simple_io", "visibility": "open_source", "persistent": "persistent"}

var OperationID = regexp.MustCompile(`^release-[a-f0-9]{24}$`)

func LoadBot(path, uid string) (bz.Object, error) {
	state, e := opstate.LoadState(path, uid, true)
	if e != nil || state == nil {
		return state, e
	}
	p := state.Map("plan")
	if !bz.ValidID(p.String("game_id")) || p.String("name") == "" || state["repair_status"] != nil && !slices.Contains([]string{"sending", "submitted", "rejected"}, state.String("repair_status")) {
		return nil, opstate.InvalidPending()
	}
	for _, k := range []string{"response_id", "observed_id"} {
		if state[k] != nil && !bz.ValidID(state.String(k)) {
			return nil, opstate.InvalidPending()
		}
	}
	stem := strings.TrimSuffix(filepath.Base(path), ".json")
	if p["action"] == "create" {
		if id, ok := p["bot_id"]; !ok || id != nil || p.String("game") == "" || opstate.CreationKey(p.String("game"), p.String("name")) != stem {
			return nil, opstate.InvalidPending()
		}
	} else if !bz.ValidID(p.String("bot_id")) || p["bot_id"] != stem {
		return nil, opstate.InvalidPending()
	}
	switch p.String("action") {
	case "create", "publish":
		version, ok := bz.Number(p["expected_version"])
		base, has := p["base_version_id"]
		if !ok || !has || !bz.HasSettings(p) || !fileio.HasDigest(p) || p.String("language") == "" || p.String("description") == "" || !OperationID.MatchString(state.String("operation_id")) {
			return nil, opstate.InvalidPending()
		}
		if p["action"] == "create" && (base != nil || version != 0) || p["action"] == "publish" && (!bz.ValidID(p.String("base_version_id")) || version <= 0) {
			return nil, opstate.InvalidPending()
		}
	case "edit", "delete":
		ids := p.List("version_ids")
		if len(ids) == 0 || len(ids) != p.Int("version_count") || !bz.HasSettings(p.Map("settings")) || !bz.ValidID(p.String("version_id")) || !slices.Contains(ids, p["version_id"]) || p["action"] == "edit" && (!bz.HasSettings(p.Map("after")) || SettingKeys[p.String("field")] == "") {
			return nil, opstate.InvalidPending()
		}
		for _, v := range ids {
			if s, ok := v.(string); !ok || !bz.ValidID(s) {
				return nil, opstate.InvalidPending()
			}
		}
	default:
		return nil, opstate.InvalidPending()
	}
	return state, nil
}

type BotRecord struct {
	Path  string
	State bz.Object
}

func PendingBots(dir, uid string) ([]BotRecord, error) {
	paths, e := opstate.JournalPaths(dir)
	if e != nil {
		return nil, e
	}
	var out []BotRecord
	for _, path := range paths {
		state, e := LoadBot(path, uid)
		if e != nil {
			return nil, e
		}
		if state != nil {
			out = append(out, BotRecord{path, state})
		}
	}
	return out, nil
}

func EnsureAvailable(dir, uid, id, gid, name, original string) error {
	records, e := PendingBots(dir, uid)
	if e != nil {
		return e
	}
	fold := cases.Fold()
	for _, record := range records {
		if record.Path == original {
			continue
		}
		s := record.State
		p := s.Map("plan")
		if id != "" && (p["bot_id"] == id || s["response_id"] == id || s["observed_id"] == id) || gid != "" && p["game_id"] == gid && name != "" && fold.String(strings.TrimSpace(p.String("name"))) == fold.String(strings.TrimSpace(name)) {
			return bz.Uncertain("This Bot has a pending operation. Check botzone bot pending and use the original command with --reconcile.", bz.Object{"error_code": "PENDING_OPERATION", "phase": "preflight", "next_command": []string{"botzone", "bot", "pending"}})
		}
	}
	return nil
}

func CheckTarget(c *bz.Client, dir string, p bz.Object, original, id string) error {
	if id == "" {
		id = p.String("bot_id")
	}
	uid := p.String("account_id")
	if e := EnsureAvailable(dir, uid, id, p.String("game_id"), p.String("name"), original); e != nil {
		return e
	}
	return CheckLadder(c, uid, id)
}
