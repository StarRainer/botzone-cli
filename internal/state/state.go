package state

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf16"

	"golang.org/x/text/cases"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
)

const JournalFormat = "botzone-v1"

const PreviewLifetime = 600

type WriteOptions struct {
	Apply        string
	Reconcile    bool
	Confirmation string
}

func RandomKey(n int) string { b := make([]byte, n); rand.Read(b); return hex.EncodeToString(b) }

func UnixTime() float64 { return float64(time.Now().UnixNano()) / 1e9 }

func Exclusive(folder string) (*os.File, error) {
	path := filepath.Join(folder, ".lock")
	if s, e := os.Lstat(path); e == nil && !s.Mode().IsRegular() {
		return nil, bz.Invalid("Invalid state lock.")
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	if e = lockFile(f); e != nil {
		f.Close()
		return nil, bz.Invalid("Another process is using this directory.")
	}
	return f, nil
}

// legacyJSON is used only for on-disk keys and hashes shared with CrystaSkills.
// Match Python's json.dumps(sort_keys=True, ensure_ascii=True), including spaces.
func LegacyJSON(value any) string {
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

func fingerprint(values ...any) string { return fileio.Digest([]byte(LegacyJSON(values))) }

func CreationKey(game, name string) string {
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

func LocalPath(path string) string {
	absolute, e := filepath.Abs(path)
	if e != nil {
		return ""
	}
	if runtime.GOOS == "windows" {
		absolute = strings.ToLower(absolute)
	}
	return absolute
}

func InvalidPending() *bz.Problem {
	return bz.Uncertain("Unrecognized pending record. Keep it and manually verify the original account, target and online result. Do not resubmit.", bz.Object{"error_code": "INVALID_PENDING", "phase": "preflight"})
}

func JournalPaths(dir string) ([]string, error) {
	entries, e := os.ReadDir(dir)
	if e != nil {
		return nil, e
	}
	paths := []string{}
	for _, item := range entries {
		ext := filepath.Ext(item.Name())
		if strings.EqualFold(ext, ".json") {
			if ext != ".json" || !item.Type().IsRegular() {
				return nil, InvalidPending()
			}
			paths = append(paths, filepath.Join(dir, item.Name()))
		}
	}
	return paths, nil
}

func Persist(path string, state bz.Object) error {
	b, e := json.Marshal(state)
	if e != nil {
		return e
	}
	return bz.SaveProtected(path, b)
}

func SavePending(path string, plan, details bz.Object) (bz.Object, error) {
	st := bz.Object{"format": JournalFormat, "pending": true, "plan": plan}.With(details)
	return st, Persist(path, st)
}

func LoadState(path, account string, pending bool) (bz.Object, error) {
	fi, e := os.Lstat(path)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	if !fi.Mode().IsRegular() {
		return nil, bz.Invalid("Invalid path for the local submission record.")
	}
	b, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	if raw, e := bz.Protect(b, true); e == nil {
		st, e := bz.ParseObject(raw)
		if e == nil && st["pending"] == pending && st.Map("plan")["account_id"] == account && (!pending || st["format"] == JournalFormat) {
			return st, nil
		}
	}
	if pending {
		return nil, InvalidPending()
	}
	return nil, bz.Invalid("Invalid local preview record. Verify the account and environment.")
}

func previewPath(path string) string { return strings.TrimSuffix(path, filepath.Ext(path)) + ".pv" }

func Invalidate(path string) error { return bz.RemoveFile(previewPath(path)) }

func Stable(plan bz.Object) bz.Object {
	return plan.Without("confirmation", "expires_at", "request_id")
}

type Preview struct {
	path, account, owner, request string
	previous                      bz.Object
	rows                          []bz.Object
}

func NewPreview(path, account, action string, args ...any) (*Preview, error) {
	p := &Preview{path: previewPath(path), account: account, owner: callerID(), request: fingerprint(append([]any{JournalFormat, action}, args...)...)}
	state, e := LoadState(p.path, account, false)
	if e != nil {
		return nil, e
	}
	now := UnixTime()
	if state != nil {
		entries := state.Map("plan").List("entries")
		if entries == nil {
			return nil, bz.Invalid("Invalid local preview record.")
		}
		for _, raw := range entries {
			r := bz.AsObject(raw)
			expires, ok := r["expires"].(float64)
			if !ok || r.Map("plan") == nil || r.String("owner") == "" || r.String("request") == "" {
				return nil, bz.Invalid("Invalid local preview record.")
			}
			if expires > now && expires <= now+PreviewLifetime {
				p.rows = append(p.rows, r)
			}
		}
	}
	return p, nil
}

func (p *Preview) mine(row bz.Object) bool {
	return row["owner"] == p.owner && row["request"] == p.request
}

func (p *Preview) flush() error {
	if len(p.rows) == 0 {
		return bz.RemoveFile(p.path)
	}
	return Persist(p.path, bz.Object{"pending": false, "plan": bz.Object{"account_id": p.account, "entries": p.rows}})
}

func (p *Preview) Begin(replaceAll bool) error {
	rows := []bz.Object{}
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

type Compatible func(bz.Object, bz.Object) bool

func (p *Preview) Save(plan bz.Object, match Compatible) error {
	if p.previous != nil {
		old := p.previous.Map("plan")
		changed := p.mine(p.previous) && !Stable(old).Equal(Stable(plan))
		if match != nil {
			changed = !match(old, plan)
		}
		if changed {
			return bz.Issue("PREVIEW_CONFLICT", "preflight", "Content or remote state changed between previews. The previous preview is invalid. Review and preview again.")
		}
	}
	if len(p.rows) > 0 {
		if _, e := os.Lstat(p.path); errors.Is(e, os.ErrNotExist) {
			p.rows = nil
		} else if e != nil {
			return e
		}
	}
	p.rows = append(p.rows, bz.Object{"owner": p.owner, "request": p.request, "plan": plan, "expires": UnixTime() + PreviewLifetime})
	return p.flush()
}

func (p *Preview) Take(confirmation string) (bz.Object, error) {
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
		return nil, bz.Issue("PREVIEW_REQUIRED", "preflight", "Preview this operation first. Verify the target in the same terminal or task.")
	}
	row := p.rows[pos]
	plan := row.Map("plan")
	expires, _ := row["expires"].(float64)
	if UnixTime() >= expires {
		return nil, bz.Issue("PREVIEW_REQUIRED", "preflight", "The preview has expired. Preview again.")
	}
	if plan["confirmation"] != bz.OrNull(confirmation) {
		return nil, bz.Issue("CONFIRMATION_REQUIRED", "preflight", "Check the confirmation code against the separately approved preview.")
	}
	p.rows = append(p.rows[:pos], p.rows[pos+1:]...)
	return plan, p.flush()
}

func (p *Preview) Check(plan bz.Object, w WriteOptions, match Compatible) error {
	if w.Apply == "" {
		return p.Save(plan, nil)
	}
	old, e := p.Take(w.Confirmation)
	if e != nil {
		return e
	}
	old = Stable(old)
	if !old.Equal(plan) && (match == nil || !match(old, plan)) {
		return bz.Issue("PREVIEW_MISMATCH", "preflight", "The file, directory or target has changed. Preview again.")
	}
	return Invalidate(p.path)
}
