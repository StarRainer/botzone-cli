package botzone

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/text/cases"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

const journalFormat = "botzone-v1"
const previewLifetime = 600

type WriteOptions struct {
	Apply        string
	Reconcile    bool
	Confirmation string
}

func randomKey(n int) string { b := make([]byte, n); rand.Read(b); return hex.EncodeToString(b) }
func unixTime() float64      { return float64(time.Now().UnixNano()) / 1e9 }
func exclusive(folder string) (*os.File, error) {
	path := filepath.Join(folder, ".lock")
	if s, e := os.Lstat(path); e == nil && !s.Mode().IsRegular() {
		return nil, Invalid("Invalid state lock.")
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	if e = lockFile(f); e != nil {
		f.Close()
		return nil, Invalid("Another process is using this directory.")
	}
	return f, nil
}

// legacyJSON is used only for on-disk keys and hashes shared with CrystaSkills.
// Match Python's json.dumps(sort_keys=True, ensure_ascii=True), including spaces.
func legacyJSON(value any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(value) != nil {
		return ""
	}
	var out strings.Builder
	quoted, escaped := false, false
	for _, r := range strings.TrimSuffix(buf.String(), "\n") {
		if r > 126 {
			for _, v := range utf16.Encode([]rune{r}) {
				fmt.Fprintf(&out, "\\u%04x", v)
			}
			continue
		}
		out.WriteRune(r)
		if escaped {
			escaped = false
			continue
		}
		if r == '\\' {
			escaped = true
		} else if r == '"' {
			quoted = !quoted
		} else if !quoted && (r == ',' || r == ':') {
			out.WriteByte(' ')
		}
	}
	return out.String()
}
func fingerprint(values ...any) string { return digest([]byte(legacyJSON(values))) }
func creationKey(game, name string) string {
	fold := cases.Fold()
	return "c-" + fingerprint(fold.String(strings.TrimSpace(game)), fold.String(strings.TrimSpace(name)))[:32]
}
func callerID() string {
	env := func(keys ...string) []any {
		a := make([]any, len(keys))
		for i, k := range keys {
			if s, ok := os.LookupEnv(k); ok {
				a[i] = s
			}
		}
		return a
	}
	task := env("BOTZONE_TASK_ID", "CODEX_THREAD_ID", "CODEX_SESSION_ID")
	terminal := env("WT_SESSION", "TERM_SESSION_ID", "TMUX_PANE", "SSH_TTY", "STY")
	var parent any = os.Getppid()
	for _, v := range task {
		if v != nil && v != "" {
			parent = nil
		}
	}
	if runtime.GOOS != "windows" {
		host, _ := os.Hostname()
		terminal = append(terminal, host)
		if parent != nil {
			if tty := terminalName(); tty != "" {
				terminal = append(terminal, tty)
			}
		}
	}
	return fingerprint(task, terminal, parent)
}
func localPath(path string) string {
	absolute, e := filepath.Abs(path)
	if e != nil {
		return ""
	}
	if runtime.GOOS == "windows" {
		absolute = strings.ToLower(absolute)
	}
	return absolute
}
func invalidPending() *Problem {
	return Uncertain("Unrecognized pending record. Keep it and manually verify the original account, target and online result. Do not resubmit.", Object{"error_code": "INVALID_PENDING", "phase": "preflight"})
}
func journalPaths(dir string) ([]string, error) {
	entries, e := os.ReadDir(dir)
	if e != nil {
		return nil, e
	}
	paths := []string{}
	for _, item := range entries {
		ext := filepath.Ext(item.Name())
		if strings.EqualFold(ext, ".json") {
			if ext != ".json" || !item.Type().IsRegular() {
				return nil, invalidPending()
			}
			paths = append(paths, filepath.Join(dir, item.Name()))
		}
	}
	return paths, nil
}
func persist(path string, state Object) error {
	b, e := json.Marshal(state)
	if e != nil {
		return e
	}
	return SaveProtected(path, b)
}
func savePending(path string, plan, details Object) (Object, error) {
	st := Object{"format": journalFormat, "pending": true, "plan": plan}.With(details)
	return st, persist(path, st)
}
func loadState(path, account string, pending bool) (Object, error) {
	fi, e := os.Lstat(path)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	if !fi.Mode().IsRegular() {
		return nil, Invalid("Invalid path for the local submission record.")
	}
	b, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	if raw, e := protect(b, true); e == nil {
		st, e := ParseObject(raw)
		if e == nil && st["pending"] == pending && st.Map("plan")["account_id"] == account && (!pending || st["format"] == journalFormat) {
			return st, nil
		}
	}
	if pending {
		return nil, invalidPending()
	}
	return nil, Invalid("Invalid local preview record. Verify the account and environment.")
}
func previewPath(path string) string { return strings.TrimSuffix(path, filepath.Ext(path)) + ".pv" }
func invalidate(path string) error   { return RemoveFile(previewPath(path)) }
func stable(plan Object) Object      { return plan.Without("confirmation", "expires_at", "request_id") }

type preview struct {
	path, account, owner, request string
	previous                      Object
	rows                          []Object
}

func newPreview(path, account, action string, args ...any) (*preview, error) {
	p := &preview{path: previewPath(path), account: account, owner: callerID(), request: fingerprint(append([]any{journalFormat, action}, args...)...)}
	state, e := loadState(p.path, account, false)
	if e != nil {
		return nil, e
	}
	now := unixTime()
	if state != nil {
		entries := state.Map("plan").List("entries")
		if entries == nil {
			return nil, Invalid("Invalid local preview record.")
		}
		for _, raw := range entries {
			r := AsObject(raw)
			expires, ok := r["expires"].(float64)
			if !ok || r.Map("plan") == nil || r.String("owner") == "" || r.String("request") == "" {
				return nil, Invalid("Invalid local preview record.")
			}
			if expires > now && expires <= now+previewLifetime {
				p.rows = append(p.rows, r)
			}
		}
	}
	return p, nil
}
func (p *preview) mine(row Object) bool {
	return row["owner"] == p.owner && row["request"] == p.request
}
func (p *preview) flush() error {
	if len(p.rows) == 0 {
		return RemoveFile(p.path)
	}
	return persist(p.path, Object{"pending": false, "plan": Object{"account_id": p.account, "entries": p.rows}})
}
func (p *preview) begin(replaceAll bool) error {
	rows := []Object{}
	for _, row := range p.rows {
		if row["owner"] == p.owner {
			if replaceAll || p.mine(row) {
				p.previous = row
				continue
			}
			if row.Map("plan")["confirmation_required"] == true {
				continue
			}
		}
		rows = append(rows, row)
	}
	p.rows = rows
	return p.flush()
}

type compatible func(Object, Object) bool

func (p *preview) save(plan Object, match compatible) error {
	if p.previous != nil {
		old := p.previous.Map("plan")
		changed := p.mine(p.previous) && !stable(old).Equal(stable(plan))
		if match != nil {
			changed = !match(old, plan)
		}
		if changed {
			return Issue("PREVIEW_CONFLICT", "preflight", "Content or remote state changed between previews. The previous preview is invalid. Review and preview again.")
		}
	}
	if len(p.rows) > 0 {
		if _, e := os.Lstat(p.path); errors.Is(e, os.ErrNotExist) {
			p.rows = nil
		} else if e != nil {
			return e
		}
	}
	p.rows = append(p.rows, Object{"owner": p.owner, "request": p.request, "plan": plan, "expires": unixTime() + previewLifetime})
	return p.flush()
}
func (p *preview) take(confirmation string) (Object, error) {
	pos := -1
	for i, row := range p.rows {
		if p.mine(row) {
			if pos != -1 {
				pos = -1
				break
			}
			pos = i
		}
	}
	if pos < 0 {
		return nil, Issue("PREVIEW_REQUIRED", "preflight", "Preview this operation first. Verify the target in the same terminal or task.")
	}
	row := p.rows[pos]
	plan := row.Map("plan")
	expires, _ := row["expires"].(float64)
	if unixTime() >= expires {
		return nil, Issue("PREVIEW_REQUIRED", "preflight", "The preview has expired. Preview again.")
	}
	if plan["confirmation"] != orNull(confirmation) {
		return nil, Issue("CONFIRMATION_REQUIRED", "preflight", "Check the confirmation code against the separately approved preview.")
	}
	p.rows = append(p.rows[:pos], p.rows[pos+1:]...)
	return plan, p.flush()
}
func (p *preview) check(plan Object, w WriteOptions, match compatible) error {
	if w.Apply == "" {
		return p.save(plan, nil)
	}
	old, e := p.take(w.Confirmation)
	if e != nil {
		return e
	}
	old = stable(old)
	if !old.Equal(plan) && (match == nil || !match(old, plan)) {
		return Issue("PREVIEW_MISMATCH", "preflight", "The file, directory or target has changed. Preview again.")
	}
	return invalidate(p.path)
}
func number(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case float64:
		return int(n), float64(int(n)) == n
	case json.Number:
		i, e := strconv.Atoi(string(n))
		return i, e == nil
	}
	return 0, false
}
