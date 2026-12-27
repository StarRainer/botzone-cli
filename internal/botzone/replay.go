package botzone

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
		return nil, Invalid("The replay is missing " + name + ". Check visibility and page structure.")
	}
	var v any
	d := json.NewDecoder(strings.NewReader(html[pos[1]:]))
	d.UseNumber()
	if d.Decode(&v) != nil {
		return nil, InvalidResponse()
	}
	return v, nil
}
func validateLog(log, people []any) (Object, error) {
	if len(log) == 0 || len(people) == 0 {
		return nil, Invalid("Could not read the replay.")
	}
	for _, p := range people {
		if AsObject(p) == nil {
			return nil, Invalid("Invalid replay players.")
		}
	}
	last := AsObject(log[len(log)-1]).Map("output")
	if last["command"] != "finish" {
		return nil, Invalid("The replay is unfinished or the judge did not finish normally.")
	}
	actions := false
	for _, event := range log {
		m := AsObject(event)
		if m == nil {
			return nil, Invalid("Invalid replay actions.")
		}
		for k, v := range m {
			if decimalRE.MatchString(k) {
				n, e := strconv.Atoi(k)
				if e != nil || n >= len(people) || AsObject(v) == nil {
					return nil, Invalid("Invalid action or player index in the replay.")
				}
				actions = true
			}
		}
	}
	if !actions {
		return nil, Invalid("No recognizable player actions in the replay.")
	}
	return last, nil
}
func truth(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case json.Number:
		mantissa, _, _ := strings.Cut(strings.ToLower(x.String()), "e")
		return strings.Trim(mantissa, "-0.") != ""
	case float64:
		return x != 0
	case int:
		return x != 0
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return true
}
func parseReplay(html, mid string) (Object, error) {
	if ids := matchIdentity.FindStringSubmatch(html); len(ids) > 0 && ids[1] != mid {
		return nil, Invalid("The replay does not match the requested match ID.")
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
		if !decodeGameJSON(s, &raw) {
			return nil, InvalidResponse()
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
	seats := []Object{}
	bad := false
	for i, person := range people {
		v := AsObject(person)
		name := v.String("name")
		if strings.TrimSpace(name) == "" {
			return nil, Invalid("Missing player name in the replay.")
		}
		pid := v.String("id")
		if !ValidID(pid) {
			pid = ""
			if v["id"] != nil && v["id"] != "" {
				bad = true
			}
		}
		seats = append(seats, Object{"seat": i, "name": name, "account_id": orNull(capture(avatar, v.String("imgid"))), "player_id": orNull(pid), "score": last.Map("content")[strconv.Itoa(i)], "bot_id": nil, "author": nil, "version": nil})
	}
	return Object{"source": Site + "/match/" + mid, "match_id": mid, "status": "finished", "judge_error": truth(last["error"]) || truth(last.Map("display")["error"]), "malformed_identity": bad, "players": seats, "initdata": init, "log": log}, nil
}

func (c *Client) lookupMatch(mid string, cache map[string]Object) (Object, error) {
	if cache[mid] != nil {
		return cache[mid], nil
	}
	b, e := hex.DecodeString(mid)
	if e != nil || len(b) != 12 {
		return nil, Invalid("Invalid match ID.")
	}
	before := ""
	for i := len(b) - 1; i >= 0; i-- {
		b[i]++
		if b[i] != 0 {
			before = hex.EncodeToString(b)
			break
		}
	}
	rows, _, _, e := c.publicTable(before, nil)
	if e != nil {
		return nil, e
	}
	clear(cache)
	for _, r := range rows {
		id := r.String("match_id")
		if prior := cache[id]; prior != nil && !prior.Equal(r) {
			clear(cache)
			return nil, Invalid("Conflicting public records for the same match.")
		}
		cache[id] = r
	}
	return cache[mid], nil
}
func (c *Client) Match(mid string, cache map[string]Object) (Object, error) {
	if cache == nil {
		cache = map[string]Object{}
	}
	html, e := c.public("/match/" + mid)
	if e != nil {
		return nil, e
	}
	result, e := parseReplay(html, mid)
	if e != nil {
		return nil, e
	}
	result.With(Object{"game": nil, "date": nil, "raw_status": nil})
	seats := players(result)
	for _, p := range seats {
		p["display_name"] = p["name"]
	}
	row, e := c.lookupMatch(mid, cache)
	if ErrorCode(e) == "RATE_LIMITED" {
		return nil, e
	}
	if row == nil {
		result["warning"] = "Could not verify match metadata against the public list. Returning only the public replay."
		return result, nil
	}
	for _, k := range []string{"game", "date", "raw_status"} {
		result[k] = row[k]
	}
	if len(players(row)) != len(seats) {
		result["warning"] = "Player counts differ between the public list and replay. No player details were added."
		return result, nil
	}
	for i, p := range players(row) {
		seat := seats[i]
		name := p.String("name")
		if author := p.String("author"); author != "" {
			name = "[" + author + "]" + name
		}
		if name != seat["name"] || p["score"] != nil && seat["score"] != nil && !equalGameJSON(p["score"], seat["score"]) {
			result["warning"] = "Some names or scores differ. No details were added for those seats."
			continue
		}
		seat.With(Object{"name": p["name"], "bot_id": p["bot_id"], "author": orNull(p.String("author")), "version": p["version"]})
	}
	return result, nil
}
func existingMatch(path, mid string) (Object, error) {
	stat, e := os.Lstat(path)
	if e != nil || !stat.Mode().IsRegular() {
		return nil, Invalid("The existing path is not a regular file.")
	}
	b, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	var obj Object
	if !utf8.Valid(b) || invalidSurrogates(b) || !decodeGameJSON(strings.TrimPrefix(string(b), "\ufeff"), &obj) || obj == nil {
		return nil, Invalid("The existing file is not valid UTF-8 JSON.")
	}
	if obj["match_id"] != mid || obj["source"] != Site+"/match/"+mid {
		return nil, Invalid("The existing file has a different match ID or replay URL.")
	}
	if w, ok := obj["warning"]; ok {
		if _, ok = w.(string); !ok {
			return nil, Invalid("Invalid warning field in the existing file.")
		}
	}
	if obj["status"] != "finished" {
		return nil, Invalid("The existing file does not show a finished match.")
	}
	people := obj.List("players")
	last, e := validateLog(obj.List("log"), people)
	if e != nil {
		return nil, e
	}
	for i, v := range people {
		p := AsObject(v)
		if !equalGameJSON(p["seat"], i) || strings.TrimSpace(p.String("name")) == "" {
			return nil, Invalid("Invalid seat or player name in the existing file.")
		}
		if scores := last.Map("content"); scores != nil && !equalGameJSON(p["score"], scores[strconv.Itoa(i)]) {
			return nil, Invalid("The existing scores do not match the final result.")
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
func (c *Client) saveMatch(path, mid string, cache map[string]Object) (Object, string, error) {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		obj, e := c.Match(mid, cache)
		if e != nil {
			return nil, "download", e
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if e = enc.Encode(obj); e != nil {
			return nil, "save", e
		}
		_, e = saveNew(path, buf.Bytes())
		if !errors.Is(e, os.ErrExist) {
			return obj, "save", e
		}
	}
	v, e := existingMatch(path, mid)
	return v, "existing", e
}
func (c *Client) DownloadMatches(dir string, ids []string) Object {
	items := []string{}
	seen := map[string]bool{}
	for _, id := range ids {
		if !seen[id] {
			items = append(items, id)
			seen[id] = true
		}
	}
	saved, skipped, remaining := []string{}, []string{}, []string{}
	failures, warnings := []Object{}, []Object{}
	cache := map[string]Object{}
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
			failures = append(failures, Object{"match_id": mid, "stage": "directory", "reason": "Could not open or create the download directory."})
			continue
		}
		data, stage, err := c.saveMatch(filepath.Join(dir, mid+".json"), mid, cache)
		if err != nil {
			reason := Report(err)["message"]
			if ErrorCode(err) == "" {
				reason = "Could not read or save the replay."
			}
			failure := Object{"match_id": mid, "stage": stage, "reason": reason}
			failures = append(failures, failure)
			if ErrorCode(err) == "RATE_LIMITED" {
				failure.With(ErrorInfo(err))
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
			warnings = append(warnings, Object{"match_id": mid, "reason": w})
		}
	}
	return Object{"directory": dir, "requested": len(items), "duplicates": len(ids) - len(items), "downloaded": len(saved), "skipped": len(skipped), "failed": len(failures), "existing_check": "local_structure", "downloaded_ids": saved, "skipped_ids": skipped, "failures": failures, "pending_ids": remaining, "warnings": warnings}
}
