package matches

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
)

var matchIdentity = regexp.MustCompile(`(?m)^[ \t]*(?:(?:var|let|const)\s+)?matchID\s*=\s*['"]([^'"]*)['"]`)

var avatar = regexp.MustCompile(`^/avatar/([a-f0-9]{24})\.png$`)

func replayField(html, name string, optional bool) (any, error) {
	re := regexp.MustCompile(`(?m)^[ \t]*(?:(?:var|let|const)\s+)?` + name + `\s*=\s*`)
	pos := re.FindStringIndex(html)
	if pos == nil {
		if optional {
			return nil, nil
		}
		return nil, bz.Invalid("The replay is missing " + name + ". Check visibility and page structure.")
	}
	var v any
	d := json.NewDecoder(strings.NewReader(html[pos[1]:]))
	d.UseNumber()
	if d.Decode(&v) != nil {
		return nil, bz.InvalidResponse()
	}
	return v, nil
}

func validateLog(log, people []any) (bz.Object, error) {
	if len(log) == 0 || len(people) == 0 {
		return nil, bz.Invalid("Could not read the replay.")
	}
	for _, p := range people {
		if bz.AsObject(p) == nil {
			return nil, bz.Invalid("Invalid replay players.")
		}
	}
	last := bz.AsObject(log[len(log)-1]).Map("output")
	if last["command"] != "finish" {
		return nil, bz.Invalid("The replay is unfinished or the judge did not finish normally.")
	}
	actions := false
	for _, event := range log {
		m := bz.AsObject(event)
		if m == nil {
			return nil, bz.Invalid("Invalid replay actions.")
		}
		for k, v := range m {
			if DecimalRE.MatchString(k) {
				n, e := strconv.Atoi(k)
				if e != nil || n >= len(people) || bz.AsObject(v) == nil {
					return nil, bz.Invalid("Invalid action or player index in the replay.")
				}
				actions = true
			}
		}
	}
	if !actions {
		return nil, bz.Invalid("No recognizable player actions in the replay.")
	}
	return last, nil
}

func parseReplay(html, mid string) (bz.Object, error) {
	if ids := matchIdentity.FindStringSubmatch(html); len(ids) > 0 && ids[1] != mid {
		return nil, bz.Invalid("The replay does not match the requested match ID.")
	}
	p, e := replayField(html, "playerNames", false)
	if e != nil {
		return nil, e
	}
	raw, e := replayField(html, "_rawLogJSON", false)
	if e != nil {
		return nil, e
	}
	if s, ok := raw.(string); ok {
		if !bz.DecodeGameJSON(s, &raw) {
			return nil, bz.InvalidResponse()
		}
	}
	log, _ := raw.([]any)
	people, _ := p.([]any)
	last, e := validateLog(log, people)
	if e != nil {
		return nil, e
	}
	init, e := replayField(html, "initdata", true)
	if e != nil {
		return nil, e
	}
	seats := []bz.Object{}
	bad := false
	for i, person := range people {
		v := bz.AsObject(person)
		name := v.String("name")
		if strings.TrimSpace(name) == "" {
			return nil, bz.Invalid("Missing player name in the replay.")
		}
		pid := v.String("id")
		if !bz.ValidID(pid) {
			pid = ""
			if v["id"] != nil && v["id"] != "" {
				bad = true
			}
		}
		seats = append(seats, bz.Object{"seat": i, "name": name, "account_id": bz.OrNull(bz.Capture(avatar, v.String("imgid"))), "player_id": bz.OrNull(pid), "score": last.Map("content")[strconv.Itoa(i)], "bot_id": nil, "author": nil, "version": nil})
	}
	return bz.Object{"source": bz.Site + "/match/" + mid, "match_id": mid, "status": "finished", "judge_error": bz.Truth(last["error"]) || bz.Truth(last.Map("display")["error"]), "malformed_identity": bad, "players": seats, "initdata": init, "log": log}, nil
}

func lookupMatch(c *bz.Client, mid string, cache map[string]bz.Object) (bz.Object, error) {
	if cache[mid] != nil {
		return cache[mid], nil
	}
	b, e := hex.DecodeString(mid)
	if e != nil || len(b) != 12 {
		return nil, bz.Invalid("Invalid match ID.")
	}
	before := ""
	for i := len(b) - 1; i >= 0; i-- {
		b[i]++
		if b[i] != 0 {
			before = hex.EncodeToString(b)
			break
		}
	}
	rows, _, _, e := publicTable(c, before, nil)
	if e != nil {
		return nil, e
	}
	clear(cache)
	for _, r := range rows {
		id := r.String("match_id")
		if prior := cache[id]; prior != nil && !prior.Equal(r) {
			clear(cache)
			return nil, bz.Invalid("Conflicting public records for the same match.")
		}
		cache[id] = r
	}
	return cache[mid], nil
}

func Detail(c *bz.Client, mid string, cache map[string]bz.Object) (bz.Object, error) {
	if cache == nil {
		cache = map[string]bz.Object{}
	}
	html, e := c.Public("/match/" + mid)
	if e != nil {
		return nil, e
	}
	result, e := parseReplay(html, mid)
	if e != nil {
		return nil, e
	}
	result.With(bz.Object{"game": nil, "date": nil, "raw_status": nil})
	seats := Players(result)
	for _, p := range seats {
		p["display_name"] = p["name"]
	}
	row, e := lookupMatch(c, mid, cache)
	if bz.ErrorCode(e) == "RATE_LIMITED" {
		return nil, e
	}
	if row == nil {
		result["warning"] = "Could not verify match metadata against the public list. Returning only the public replay."
		return result, nil
	}
	for _, k := range []string{"game", "date", "raw_status"} {
		result[k] = row[k]
	}
	if len(Players(row)) != len(seats) {
		result["warning"] = "Player counts differ between the public list and replay. No player details were added."
		return result, nil
	}
	for i, p := range Players(row) {
		seat := seats[i]
		name := p.String("name")
		if author := p.String("author"); author != "" {
			name = "[" + author + "]" + name
		}
		if name != seat["name"] || p["score"] != nil && seat["score"] != nil && !bz.EqualGameJSON(p["score"], seat["score"]) {
			result["warning"] = "Some names or scores differ. No details were added for those seats."
			continue
		}
		seat.With(bz.Object{"name": p["name"], "bot_id": p["bot_id"], "author": bz.OrNull(p.String("author")), "version": p["version"]})
	}
	return result, nil
}

func existingMatch(path, mid string) (bz.Object, error) {
	stat, e := os.Lstat(path)
	if e != nil || !stat.Mode().IsRegular() {
		return nil, bz.Invalid("The existing path is not a regular file.")
	}
	b, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	var obj bz.Object
	if !utf8.Valid(b) || invalidSurrogates(b) || !bz.DecodeGameJSON(strings.TrimPrefix(string(b), "\ufeff"), &obj) || obj == nil {
		return nil, bz.Invalid("The existing file is not valid UTF-8 JSON.")
	}
	if obj["match_id"] != mid || obj["source"] != bz.Site+"/match/"+mid {
		return nil, bz.Invalid("The existing file has a different match ID or replay URL.")
	}
	if w, ok := obj["warning"]; ok {
		if _, ok = w.(string); !ok {
			return nil, bz.Invalid("Invalid warning field in the existing file.")
		}
	}
	if obj["status"] != "finished" {
		return nil, bz.Invalid("The existing file does not show a finished match.")
	}
	people := obj.List("players")
	last, e := validateLog(obj.List("log"), people)
	if e != nil {
		return nil, e
	}
	for i, v := range people {
		p := bz.AsObject(v)
		if !bz.EqualGameJSON(p["seat"], i) || strings.TrimSpace(p.String("name")) == "" {
			return nil, bz.Invalid("Invalid seat or player name in the existing file.")
		}
		if scores := last.Map("content"); scores != nil && !bz.EqualGameJSON(p["score"], scores[strconv.Itoa(i)]) {
			return nil, bz.Invalid("The existing scores do not match the final result.")
		}
	}
	return obj, nil
}

// encoding/json silently substitutes unpaired UTF-16 escapes. Reject damaged
// backups instead of reporting them as verified downloads.
func invalidSurrogates(raw []byte) bool {
	for i := 0; i+5 < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		if raw[i+1] != 'u' {
			i++
			continue
		}
		v, _ := strconv.ParseUint(string(raw[i+2:i+6]), 16, 16)
		i += 5
		if v < 0xd800 || v > 0xdfff {
			continue
		}
		if v >= 0xdc00 || i+6 >= len(raw) || string(raw[i+1:i+3]) != "\\u" {
			return true
		}
		w, _ := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
		if w < 0xdc00 || w > 0xdfff {
			return true
		}
		i += 6
	}
	return false
}

func saveMatch(c *bz.Client, path, mid string, cache map[string]bz.Object) (bz.Object, string, error) {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		obj, e := Detail(c, mid, cache)
		if e != nil {
			return nil, "download", e
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if e = enc.Encode(obj); e != nil {
			return nil, "save", e
		}
		_, e = fileio.SaveNew(path, buf.Bytes())
		if !errors.Is(e, os.ErrExist) {
			return obj, "save", e
		}
	}
	v, e := existingMatch(path, mid)
	return v, "existing", e
}

func Download(c *bz.Client, dir string, ids []string) bz.Object {
	items := []string{}
	seen := map[string]bool{}
	for _, id := range ids {
		if !seen[id] {
			items = append(items, id)
			seen[id] = true
		}
	}
	saved, skipped, remaining := []string{}, []string{}, []string{}
	failures, warnings := []bz.Object{}, []bz.Object{}
	cache := map[string]bz.Object{}
	abs, e := filepath.Abs(dir)
	if e == nil {
		e = os.MkdirAll(abs, 0700)
	}
	if e == nil {
		abs, e = filepath.EvalSymlinks(abs)
	}
	if e == nil {
		dir = abs
	}
	for i, mid := range items {
		if e != nil {
			failures = append(failures, bz.Object{"match_id": mid, "stage": "directory", "reason": "Could not open or create the download directory."})
			continue
		}
		data, stage, err := saveMatch(c, filepath.Join(dir, mid+".json"), mid, cache)
		if err != nil {
			reason := bz.Report(err)["message"]
			if bz.ErrorCode(err) == "" {
				reason = "Could not read or save the replay."
			}
			failure := bz.Object{"match_id": mid, "stage": stage, "reason": reason}
			failures = append(failures, failure)
			if bz.ErrorCode(err) == "RATE_LIMITED" {
				failure.With(bz.ErrorInfo(err))
				remaining = items[i+1:]
				break
			}
			continue
		}
		if stage == "existing" {
			skipped = append(skipped, mid)
		} else {
			saved = append(saved, mid)
		}
		if w, ok := data["warning"]; ok {
			if stage == "existing" {
				w = "The existing replay contains a warning. Check its warning field for details."
			}
			warnings = append(warnings, bz.Object{"match_id": mid, "reason": w})
		}
	}
	return bz.Object{"directory": dir, "requested": len(items), "duplicates": len(ids) - len(items), "downloaded": len(saved), "skipped": len(skipped), "failed": len(failures), "existing_check": "local_structure", "downloaded_ids": saved, "skipped_ids": skipped, "failures": failures, "pending_ids": remaining, "warnings": warnings}
}
