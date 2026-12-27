package matches

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
)

// existingMatch checks a local replay's identity, players and scores against its own
// log. A failed check leaves the file untouched for inspection.
func existingMatch(path, matchID string) (bz.Object, error) {
	stat, err := os.Lstat(path)
	if err != nil || !stat.Mode().IsRegular() {
		return nil, bz.Invalid("The existing path is not a regular file.")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var obj bz.Object
	if !utf8.Valid(b) ||
		invalidSurrogates(b) ||
		!bz.DecodeGameJSON(strings.TrimPrefix(string(b), "\ufeff"), &obj) ||
		obj == nil {
		return nil, bz.Invalid("The existing file is not valid UTF-8 JSON.")
	}
	if obj["match_id"] != matchID || obj["source"] != bz.Site+"/match/"+matchID {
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
	last, err := validateLog(obj.List("log"), people)
	if err != nil {
		return nil, err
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

// invalidSurrogates detects unpaired UTF-16 escapes before decoding an existing
// replay. Go's JSON decoder would otherwise silently replace the damaged text.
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

// saveMatch saves a replay to a new file and reports the processing stage.
// If another process creates the file first, the
// existing replay is validated locally.
func saveMatch(client *bz.Client, path, matchID string, cache map[string]bz.Object) (bz.Object, string, error) {
	if _, statErr := os.Lstat(path); errors.Is(statErr, os.ErrNotExist) {
		obj, err := Detail(client, matchID, cache)
		if err != nil {
			return nil, "download", err
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err = enc.Encode(obj); err != nil {
			return nil, "save", err
		}
		_, err = fileio.SaveNew(path, buf.Bytes())
		if !errors.Is(err, os.ErrExist) {
			return obj, "save", err
		}
	}
	v, err := existingMatch(path, matchID)
	return v, "existing", err
}

// Download saves one JSON file per unique ID. When a rate limit interrupts
// the batch, report the failed ID separately from the remaining untried IDs.
func Download(client *bz.Client, dir string, ids []string) bz.Object {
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
	absolute, dirErr := filepath.Abs(dir)
	if dirErr == nil {
		dirErr = os.MkdirAll(absolute, 0700)
	}
	if dirErr == nil {
		absolute, dirErr = filepath.EvalSymlinks(absolute)
	}
	if dirErr == nil {
		dir = absolute
	}
	for i, matchID := range items {
		if dirErr != nil {
			failures = append(failures, bz.Object{
				"match_id": matchID,
				"stage":    "directory",
				"reason":   "Could not open or create the download directory.",
			})
			continue
		}
		data, stage, err := saveMatch(client, filepath.Join(dir, matchID+".json"), matchID, cache)
		if err != nil {
			reason := bz.Report(err)["message"]
			if bz.ErrorCode(err) == "" {
				reason = "Could not read or save the replay."
			}
			failure := bz.Object{"match_id": matchID, "stage": stage, "reason": reason}
			failures = append(failures, failure)
			if bz.ErrorCode(err) == "RATE_LIMITED" {
				failure.With(bz.ErrorInfo(err))
				remaining = items[i+1:]
				break
			}
			continue
		}
		if stage == "existing" {
			skipped = append(skipped, matchID)
		} else {
			saved = append(saved, matchID)
		}
		if warning, ok := data["warning"]; ok {
			if stage == "existing" {
				warning = "The existing replay contains a warning. Check its warning field for details."
			}
			warnings = append(warnings, bz.Object{"match_id": matchID, "reason": warning})
		}
	}
	return bz.Object{
		"directory":      dir,
		"requested":      len(items),
		"duplicates":     len(ids) - len(items),
		"downloaded":     len(saved),
		"skipped":        len(skipped),
		"failed":         len(failures),
		"existing_check": "local_structure",
		"downloaded_ids": saved,
		"skipped_ids":    skipped,
		"failures":       failures,
		"pending_ids":    remaining,
		"warnings":       warnings,
	}
}
