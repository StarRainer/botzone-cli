package botzone

import (
	"bytes"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

func readSource(path string) ([]byte, error) {
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() {
		return nil, Invalid("Provide one prepared source file. Directories and links are not accepted.")
	}
	data, e := readLocal(path, 4<<20)
	if e != nil {
		return nil, e
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 || strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff")) == "" {
		return nil, Invalid("The source is empty, contains binary data or exceeds 4 MiB.")
	}
	return data, nil
}

var checkOrder = []string{"form", "game", "name_length", "name_available", "description", "switches", "language", "protocol", "account", "no_pending", "source"}

func (c *Client) CheckBot(q BotRequest) (Object, error) {
	if (q.Language != "" || q.Protocol != "") && q.Source == "" {
		return nil, Invalid("For a full check, provide the language, protocol and source file together.")
	}
	src, uid, e := c.listing("")
	if e != nil {
		return nil, e
	}
	f, e := parseControls(src)
	if e != nil {
		return nil, e
	}
	bots, e := inventory(src)
	if e != nil {
		return nil, e
	}
	result := f.checks(bots, q)
	checks := result.Map("checks")
	checks["account"] = true
	if e = c.checkLadder(uid, ""); e != nil {
		return nil, e
	}
	folder, e := c.accountDirectory("bot", uid)
	if e != nil {
		return nil, e
	}
	gid, name := result.String("game_id"), strings.TrimSpace(q.Name)
	checks["no_pending"] = nil
	conflicts := result["conflicts"].([]string)
	if gid != "" {
		lock, e := exclusive(folder)
		if e != nil {
			return nil, e
		}
		e = ensureAvailable(folder, uid, "", gid, name, "")
		for _, id := range conflicts {
			if e == nil {
				e = ensureAvailable(folder, uid, id, gid, name, "")
			}
			if e == nil {
				e = c.checkLadder(uid, id)
			}
		}
		lock.Close()
		if e != nil && ErrorCode(e) == "" {
			return nil, e
		}
		checks["no_pending"] = e == nil
	}
	checks["source"] = nil
	if q.Source != "" {
		source, e := readSource(q.Source)
		checks["source"] = e == nil
		if e == nil {
			result.With(metadata(source))
		}
	}
	blockers := []string{}
	complete := q.Source != ""
	for _, k := range checkOrder {
		if checks[k] == false {
			blockers = append(blockers, k)
		}
		if checks[k] == nil {
			complete = false
		}
	}
	return result.With(Object{"action": "check", "account_id": uid, "game": strings.TrimSpace(q.Game), "name": name, "dry_run": true, "language": orNull(q.Language), "protocol": orNull(q.Protocol), "persistent": q.Persistent, "open_source": q.Public, "blockers": blockers, "complete": complete, "ready_to_create": complete && len(blockers) == 0, "only_name_conflict": complete && slices.Equal(blockers, []string{"name_available"}) && len(conflicts) == 1, "ready_to_submit": false}), nil
}

var fileExtension = regexp.MustCompile(`^\.[A-Za-z0-9_-]{1,16}$`)

func (c *Client) releasePlan(x botTarget, q BotRequest, data []byte) (Object, error) {
	form, e := parseControls(x.html)
	if e != nil {
		return nil, e
	}
	if !form.complete() {
		return nil, Invalid("Could not recognize the Bot submission form.")
	}
	for _, k := range []string{"source", "id", "code", "description"} {
		if form.disabled[k] {
			return nil, Invalid("The source, target or description field is disabled. Submission stopped.")
		}
	}
	bots, e := inventory(x.html)
	if e != nil {
		return nil, e
	}
	var plan Object
	if q.Action == "create" {
		report := form.checks(bots, q)
		reasons := []string{}
		checks := report.Map("checks")
		for _, k := range checkOrder {
			if v, ok := checks[k]; ok && v != true {
				reasons = append(reasons, k)
			}
		}
		if len(reasons) > 0 {
			return nil, Invalid("Creation checks failed (" + strings.Join(reasons, ", ") + "). Run botzone bot check for details.")
		}
		game := strings.TrimSpace(q.Game)
		plan = Object{"bot_id": nil, "game": game, "game_id": report["game_id"], "name": strings.TrimSpace(q.Name), "language": q.Language, "simple_io": q.Protocol == "simple", "persistent": q.Persistent, "open_source": q.Public, "base_version_id": nil, "expected_version": 0, "description": game}
	} else {
		if _, e := singleBot(bots, q.BotID); e != nil {
			return nil, e
		}
		live, e := c.publicBot(q.BotID, false)
		if e != nil {
			return nil, e
		}
		if e = checkListing(bots, live); e != nil {
			return nil, e
		}
		if live["author_id"] != x.uid || live["disabled"] != false || !slices.Equal(matching(bots, live.String("game_id"), live.String("name")), []string{q.BotID}) {
			return nil, Invalid("The remote owner, game, name or version status does not match.")
		}
		if q.Public && live["open_source"] != true {
			return nil, Invalid("Publishing a new version cannot make private source code public.")
		}
		plan = settings(live).With(subset(live, "bot_id", "game", "game_id", "name"))
		plan.With(Object{"language": live["latest_extension"], "base_version_id": live["version_id"], "base_description": live["description"], "expected_version": live.Int("version") + 1})
	}
	if !form.compilers[plan.String("language")] {
		return nil, Invalid("Could not identify the Botzone compiler ID.")
	}
	if q.Description != nil {
		plan["description"] = strings.TrimSpace(*q.Description)
	}
	if plan.String("description") == "" || utf8.RuneCountInString(plan.String("description")) > 100 {
		return nil, Invalid("Use --description with 1 to 100 characters.")
	}
	filename := "submission"
	if ext := filepath.Ext(q.Source); fileExtension.MatchString(ext) && ext != filepath.Base(q.Source) {
		filename += ext
	}
	return plan.With(metadata(data)).With(Object{"action": q.Action, "account_id": x.uid, "filename": filename}), nil
}
func submission(p Object, data []byte) ([]byte, string, error) {
	fields := url.Values{"id": {p.String("bot_id")}, "description": {p.String("description")}, "code": {""}}
	if p["bot_id"] == nil {
		fields.Set("name", p.String("name"))
		fields.Set("game", p.String("game_id"))
		fields.Set("extension", p.String("language"))
		values, e := switchFields(p)
		if e != nil {
			return nil, "", e
		}
		for k, v := range values {
			fields[k] = v
		}
	}
	return fileForm(fields, "source", p.String("filename"), data, "")
}
func (c *Client) reconcileBot(x botTarget, q BotRequest) (Object, error) {
	p := x.state.Map("plan")
	if q.Action == "create" && (q.Language != p["language"] || (q.Protocol == "simple") != p["simple_io"] || q.Persistent != p["persistent"] || q.Public != p["open_source"]) {
		return nil, Invalid("Use the original creation arguments or look up the operation ID with botzone bot pending.")
	}
	if q.Action != "repair" {
		if q.Description != nil && strings.TrimSpace(*q.Description) != p["description"] {
			return nil, Invalid("Check the original submission arguments.")
		}
		folders, e := os.ReadDir(filepath.Dir(x.dir))
		if e != nil {
			return nil, e
		}
		for _, dir := range folders {
			if !dir.IsDir() || dir.Name() == x.uid {
				continue
			}
			if _, e := os.Lstat(filepath.Join(filepath.Dir(x.dir), dir.Name(), filepath.Base(x.path))); e == nil || !os.IsNotExist(e) {
				return nil, Invalid("Multiple accounts may have the same target. Use botzone bot pending and verify by operation ID.")
			}
		}
	}
	out, e := c.confirmRelease(x)
	if e != nil {
		return nil, e
	}
	return out.With(Object{"reconciled": true}), nil
}
func (c *Client) Release(q BotRequest) (Object, error) {
	var data []byte
	var e error
	if !q.Reconcile && q.Action != "repair" {
		data, e = readSource(q.Source)
		if e != nil {
			return nil, e
		}
	}
	return c.withBot(q, func(x botTarget) (Object, error) {
		if q.Reconcile {
			return c.reconcileBot(x, q)
		}
		if q.Action == "repair" {
			return c.repair(x, q)
		}
		var desc, lang, protocol, persistent any
		if q.Description != nil {
			desc = *q.Description
		}
		if q.Action == "create" {
			lang = q.Language
			protocol = q.Protocol
			persistent = q.Persistent
		}
		slot, e := newPreview(x.path, x.uid, q.Action, localPath(q.Source), desc, q.Public, lang, protocol, persistent)
		if e != nil {
			return nil, e
		}
		if q.Apply == "" {
			if e = slot.begin(false); e != nil {
				return nil, e
			}
		}
		plan, e := c.releasePlan(x, q, data)
		if e != nil {
			return nil, e
		}
		if e = c.checkTarget(x.dir, plan, "", ""); e != nil {
			return nil, e
		}
		if plan["open_source"] == true && !q.Public {
			warning := "This Bot's source is public. Obtain separate approval for public release, then preview again with --public."
			if q.Apply != "" {
				return nil, Invalid(warning)
			}
			return plan.With(Object{"dry_run": true, "status": "preview", "ready_to_submit": false, "warning": warning}), nil
		}
		if q.Apply == "" {
			if e = slot.save(plan, nil); e != nil {
				return nil, e
			}
			return plan.With(Object{"dry_run": true, "status": "preview", "ready_to_submit": true}), nil
		}
		previous, e := slot.take("")
		if e != nil {
			return nil, e
		}
		if !previous.Equal(plan) {
			return nil, Invalid("The source, target or settings have changed. Preview again.")
		}
		body, kind, e := submission(plan, data)
		if e != nil {
			return nil, e
		}
		if e = invalidate(x.path); e != nil {
			return nil, e
		}
		x.state, e = savePending(x.path, plan, Object{"operation_id": "release-" + randomKey(12), "status": "pending", "phase": "submit"})
		if e != nil {
			return nil, e
		}
		r, e := c.exchange(request{path: "/mybots/create", private: true, data: body, contentType: kind})
		var reply Object
		if e == nil {
			reply, e = formResult(r.Body)
		}
		if ErrorCode(e) == "REJECTED" {
			if err := RemoveFile(x.path); err != nil {
				return nil, err
			}
			return nil, e
		}
		if e == nil {
			x.state["acknowledged"] = true
			x.state.With(receipt(reply, plan))
			e = persist(x.path, x.state)
		}
		if e != nil {
			return nil, x.uncertain(e, "submit")
		}
		x.html = ""
		result, e := c.confirmRelease(x)
		if e != nil {
			return nil, e
		}
		return result.With(Object{"has_warnings": truth(reply["warnings"])}), nil
	})
}
