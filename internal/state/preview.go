package state

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
)

// callerID binds a preview to its task and terminal. A task can span multiple
// processes, so use the parent PID only when no task identifier is available.
func callerID() string {
	// Preserve the position of missing values as JSON null for older clients.
	envValues := func(keys ...string) []any {
		values := make([]any, len(keys))
		for i, key := range keys {
			if value, present := os.LookupEnv(key); present {
				values[i] = value
			}
		}
		return values
	}
	task := envValues("BOTZONE_TASK_ID", "CODEX_THREAD_ID", "CODEX_SESSION_ID")
	terminal := envValues("WT_SESSION", "TERM_SESSION_ID", "TMUX_PANE", "SSH_TTY", "STY")
	var parent any = os.Getppid()
	for _, id := range task {
		if id != nil && id != "" {
			parent = nil
			break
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

// previewPath places a target's previews beside its journal using the .pv extension.
func previewPath(path string) string { return strings.TrimSuffix(path, filepath.Ext(path)) + ".pv" }

// Invalidate removes all previews for the target, including those of other callers.
func Invalidate(path string) error { return bz.RemoveFile(previewPath(path)) }

// Stable copies a plan without the confirmation code, expiry or request ID so
// repeated previews can compare the underlying change.
func Stable(plan bz.Object) bz.Object {
	return plan.Without("confirmation", "expires_at", "request_id")
}

// Preview manages the approvals for one target. Several tasks can preview the
// same target, but only the original caller can consume a matching entry.
type Preview struct {
	path     string
	account  string
	owner    string
	request  string
	previous bz.Object
	rows     []bz.Object
}

// NewPreview loads the target's unexpired entries and binds the current request to
// its caller, action and arguments. Malformed entries block reuse.
func NewPreview(path, account, action string, args ...any) (*Preview, error) {
	request := append([]any{JournalFormat, action}, args...)
	preview := &Preview{
		path:    previewPath(path),
		account: account,
		owner:   callerID(),
		request: fingerprint(request...),
	}
	record, err := LoadState(preview.path, account, false)
	if err != nil {
		return nil, err
	}
	if record == nil {
		return preview, nil
	}

	entries := record.Map("plan").List("entries")
	if entries == nil {
		return nil, bz.Invalid("Invalid local preview record.")
	}
	now := UnixTime()
	for _, raw := range entries {
		entry := bz.AsObject(raw)
		expires, ok := entry["expires"].(float64)
		if !ok || entry.Map("plan") == nil || entry.String("owner") == "" || entry.String("request") == "" {
			return nil, bz.Invalid("Invalid local preview record.")
		}
		// Ignore expired entries and timestamps beyond the allowed lifetime.
		if expires > now && expires <= now+PreviewLifetime {
			preview.rows = append(preview.rows, entry)
		}
	}
	return preview, nil
}

// matchesRequest requires both the original caller and the same request fingerprint
// before an entry can authorize a write.
func (p *Preview) matchesRequest(entry bz.Object) bool {
	return entry["owner"] == p.owner && entry["request"] == p.request
}

// flush saves all remaining entries for the account or removes the preview file after
// the last entry is consumed.
func (p *Preview) flush() error {
	if len(p.rows) == 0 {
		return bz.RemoveFile(p.path)
	}
	return Persist(p.path, bz.Object{
		"pending": false,
		"plan":    bz.Object{"account_id": p.account, "entries": p.rows},
	})
}

// requiresConfirmation also recognizes legacy recursive deletion plans, which
// stored the code without a separate confirmation_required flag.
func requiresConfirmation(plan bz.Object) bool {
	return plan["confirmation_required"] == true || plan["confirmation"] != nil
}

// Begin retires the caller's previous approval before rebuilding a plan, even if the
// new preview fails. It also clears this caller's other approvals that require a
// code, or all of them when replaceAll is set.
func (p *Preview) Begin(replaceAll bool) error {
	kept := []bz.Object{}
	for _, entry := range p.rows {
		switch {
		case entry["owner"] != p.owner:
			kept = append(kept, entry)
		case replaceAll || entry["request"] == p.request:
			p.previous = entry
		case !requiresConfirmation(entry.Map("plan")):
			// Unrelated previews survive only if they need no confirmation code.
			kept = append(kept, entry)
		}
	}
	p.rows = kept
	return p.flush()
}

// Compatible allows narrowly defined differences between two plans, such as
// previously missing parent directories created by a concurrent upload.
type Compatible func(previous, current bz.Object) bool

// conflictsWithPrevious uses the supplied compatibility rule when present. Otherwise
// it compares stable plans only for matching requests.
func (p *Preview) conflictsWithPrevious(plan bz.Object, match Compatible) bool {
	if p.previous == nil {
		return false
	}
	previous := p.previous.Map("plan")
	if match != nil {
		return !match(previous, plan)
	}
	return p.matchesRequest(p.previous) && !Stable(previous).Equal(Stable(plan))
}

// Save records a time-limited preview unless it conflicts with the retired plan. If
// the preview file was removed, it discards the other cached entries.
func (p *Preview) Save(plan bz.Object, match Compatible) error {
	if p.conflictsWithPrevious(plan, match) {
		return bz.Issue(
			"PREVIEW_CONFLICT", "preflight",
			"Content or remote state changed between previews. The previous preview is invalid. Review and preview again.",
		)
	}
	if len(p.rows) > 0 {
		// Do not restore other approvals if this target was invalidated after Begin.
		if _, err := os.Lstat(p.path); errors.Is(err, os.ErrNotExist) {
			p.rows = nil
		} else if err != nil {
			return err
		}
	}
	p.rows = append(p.rows, bz.Object{
		"owner":   p.owner,
		"request": p.request,
		"plan":    plan,
		"expires": UnixTime() + PreviewLifetime,
	})
	return p.flush()
}

// ConfirmationRequired asks for the code tied to an independently approved
// preview. Never include the expected code or the caller's input in this error.
func ConfirmationRequired() *bz.Problem {
	return bz.Issue(
		"CONFIRMATION_REQUIRED", "preflight",
		"Check the confirmation code against the separately approved preview.",
	)
}

// Take consumes exactly one matching approval before the caller can submit.
// Missing or duplicate entries cannot establish what the user reviewed.
func (p *Preview) Take(confirmation string) (bz.Object, error) {
	index := -1
	for i, entry := range p.rows {
		if !p.matchesRequest(entry) {
			continue
		}
		if index != -1 {
			index = -1
			break
		}
		index = i
	}
	if index < 0 {
		return nil, bz.Issue(
			"PREVIEW_REQUIRED", "preflight",
			"Preview this operation first. Verify the target in the same terminal or task.",
		)
	}
	entry := p.rows[index]
	plan := entry.Map("plan")
	expires, _ := entry["expires"].(float64)
	if UnixTime() >= expires {
		return nil, bz.Issue("PREVIEW_REQUIRED", "preflight", "The preview has expired. Preview again.")
	}
	if (requiresConfirmation(plan) && confirmation == "") || plan["confirmation"] != bz.OrNull(confirmation) {
		return nil, ConfirmationRequired()
	}
	p.rows = append(p.rows[:index], p.rows[index+1:]...)
	return plan, p.flush()
}

// ConsumeAndCompare takes the matching approval before checking the current plan.
// A mismatch consumes that approval too. Only a successful comparison invalidates
// all remaining approvals for the target, including those held by other tasks.
func (p *Preview) ConsumeAndCompare(plan bz.Object, confirmation string, match Compatible) error {
	approved, err := p.Take(confirmation)
	if err != nil {
		return err
	}
	approved = Stable(approved)
	if !approved.Equal(plan) && (match == nil || !match(approved, plan)) {
		return bz.Issue("PREVIEW_MISMATCH", "preflight", "The file, directory or target has changed. Preview again.")
	}
	return Invalidate(p.path)
}
