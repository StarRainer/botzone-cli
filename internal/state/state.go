// Package state stores previews and pending writes in the local account directory.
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

const PreviewLifetime = 600 // seconds

// WriteOptions selects a preview by default. Applying a plan requires the account
// ID to match the signed-in user. Reconciliation only verifies a previous write
// and cannot be combined with --apply or a confirmation code.
type WriteOptions struct {
	ApplyAccountID string
	Reconcile      bool
	Confirmation   string
}

// RandomKey returns a hexadecimal confirmation code or request ID using the
// requested number of random bytes.
func RandomKey(size int) string {
	data := make([]byte, size)
	rand.Read(data)
	return hex.EncodeToString(data)
}

// UnixTime returns fractional seconds since the Unix epoch for preview expiry checks.
func UnixTime() float64 { return float64(time.Now().UnixNano()) / 1e9 }

// Exclusive holds a directory lock until the caller closes the returned file.
func Exclusive(folder string) (*os.File, error) {
	path := filepath.Join(folder, ".lock")
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return nil, bz.Invalid("Invalid state lock.")
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(file); err != nil {
		file.Close()
		return nil, bz.Invalid("Another process is using this directory.")
	}
	return file, nil
}

// LegacyJSON preserves the byte representation shared with CrystaSkills.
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
			for _, unit := range utf16.Encode([]rune{r}) {
				fmt.Fprintf(&out, "\\u%04x", unit)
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

// fingerprint hashes the ordered values as a single legacy JSON array so existing
// request and caller keys remain usable.
func fingerprint(values ...any) string { return fileio.Digest([]byte(LegacyJSON(values))) }

// CreationKey derives a journal key from the trimmed, case-folded game and Bot names
// before a new Bot has a server ID.
func CreationKey(game, name string) string {
	fold := cases.Fold()
	key := fingerprint(fold.String(strings.TrimSpace(game)), fold.String(strings.TrimSpace(name)))
	return "c-" + key[:32]
}

// LocalPath returns an absolute path for preview comparisons, lowercasing it on
// Windows. It returns an empty string if resolution fails.
func LocalPath(path string) string {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	if runtime.GOOS == "windows" {
		absolute = strings.ToLower(absolute)
	}
	return absolute
}

// InvalidPending reports an unrecognized write record as unresolved so the caller
// keeps the record and avoids resubmission.
func InvalidPending() *bz.Problem {
	return bz.Uncertain(
		"Unrecognized pending record. Keep it and manually verify the original account, target and online result. Do not resubmit.",
		bz.Object{"error_code": "INVALID_PENDING", "phase": "preflight"},
	)
}

// JournalPaths rejects ambiguous filenames and non-regular entries so a
// pending write cannot disappear from conflict checks on a case-insensitive disk.
func JournalPaths(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	paths := []string{}
	for _, entry := range entries {
		ext := filepath.Ext(entry.Name())
		if !strings.EqualFold(ext, ".json") {
			continue
		}
		if ext != ".json" || !entry.Type().IsRegular() {
			return nil, InvalidPending()
		}
		paths = append(paths, filepath.Join(dir, entry.Name()))
	}
	return paths, nil
}

// Persist encodes a state object as JSON and atomically replaces its protected file.
func Persist(path string, record bz.Object) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return bz.SaveProtected(path, data)
}

// SavePending stores a plan and its recovery details before submission. The caller
// must check the save error before sending the write.
func SavePending(path string, plan, details bz.Object) (bz.Object, error) {
	record := bz.Object{"format": JournalFormat, "pending": true, "plan": plan}.With(details)
	return record, Persist(path, record)
}

// LoadState returns (nil, nil) only when the file is absent. A damaged
// submission record must keep blocking new writes until it is reconciled.
func LoadState(path, account string, pending bool) (bz.Object, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, bz.Invalid("Invalid path for the local submission record.")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	raw, err := bz.Protect(data, true)
	var record bz.Object
	if err == nil {
		record, err = bz.ParseObject(raw)
	}
	// Preview files share the account envelope but omit the journal format.
	if err != nil || record["pending"] != pending || record.Map("plan")["account_id"] != account ||
		(pending && record["format"] != JournalFormat) {
		if pending {
			return nil, InvalidPending()
		}
		return nil, bz.Invalid("Invalid local preview record. Verify the account and environment.")
	}
	return record, nil
}
