package storage

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

const chunkSize = 1 << 20

type Request struct {
	Action, Remote, Target, Local, Out string
	opstate.WriteOptions
}

func RemotePath(s string) error {
	if !strings.ContainsAny(s, "\\?#%:\"") && utf8.ValidString(s) && strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) < 0 {
		for _, part := range strings.Split(s, "/") {
			if part == "" || part == "." || part == ".." || part != strings.TrimSpace(part) {
				return bz.Invalid("Use a path relative to the storage root with / separators. Avoid empty or dot segments.")
			}
		}
		return nil
	}
	return bz.Invalid("Invalid storage path. Avoid URL parameters.")
}

func remoteSuffix(s string) string {
	if s == "" {
		return ""
	}
	return "/" + s
}

func quotePath(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(url.QueryEscape(s), "+", "%20"), "%2F", "/")
}

func at(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + remoteSuffix(name)
}

func splitRemote(s string) (string, string) {
	i := strings.LastIndex(s, "/")
	if i < 0 {
		return "", s
	}
	return s[:i], s[i+1:]
}

type directory struct {
	path           string
	entries        map[string]string
	used, capacity int
}

func (d directory) available() int { return max(0, d.capacity-d.used) }

func (d directory) info() bz.Object {
	return bz.Object{"remote": d.path, "entries": d.entries, "used": d.used, "capacity": d.capacity, "available_bytes": d.available()}
}

func readDirectory(c *bz.Client, path string, strict bool) (directory, error) {
	d := directory{path: path, entries: map[string]string{}}
	if path != "" {
		if e := RemotePath(path); e != nil {
			return d, e
		}
	}
	suffix := remoteSuffix(path)
	page, e := c.Private("/userfiles" + quotePath(suffix))
	if e != nil {
		return d, e
	}
	sizes := map[string]int{}
	paths, deletable := map[string]bool{}, map[string]bool{}
	var link, label string
	complete := false
	if err := bz.Tokens(page, func(tag string, a bz.Attrs, s string) {
		if e != nil {
			return
		}
		if strict && strings.HasPrefix(a["onclick"], "Delete(") {
			name := a["data-filename"]
			if deletable[name] {
				e = bz.Invalid("Duplicate management action for a storage entry.")
				return
			}
			deletable[name] = true
		}
		switch tag {
		case "input":
			if a["name"] == "path" {
				if !a.Has("value") {
					e = bz.InvalidResponse()
				}
				paths[a["value"]] = true
			}
		case "a":
			link = a["href"]
		case "/a":
			link = ""
		case "span":
			label = a["id"]
			folder := a.Class("glyphicon-folder-open")
			if link != "" && link != "/userfiles" && (folder || a.Class("glyphicon-file")) {
				u, err := url.PathUnescape(link)
				name, ok := strings.CutPrefix(u, "/userfiles"+suffix+"/")
				if err != nil || !ok || name == "" || strings.Contains(name, "/") || name == "." || name == ".." || d.entries[name] != "" || !utf8.ValidString(name) {
					e = bz.Invalid("Could not identify a storage entry.")
					return
				}
				d.entries[name] = "file"
				if folder {
					d.entries[name] = "folder"
				}
			}
		case "/span":
			label = ""
		case "/html":
			complete = true
		case "":
			if (label == "lblFolderSize" || label == "lblMaxSize") && strings.TrimSpace(s) != "" {
				n, err := strconv.Atoi(strings.TrimSpace(s))
				if err != nil || n < 0 {
					e = bz.Invalid("Could not determine available space.")
					return
				}
				sizes[label] = n
			}
		}
	}); err != nil {
		return d, err
	}
	if e != nil {
		return d, e
	}
	if len(paths) != 1 || !paths[suffix] || len(sizes) != 2 {
		return d, bz.Invalid("Could not verify the storage directory or capacity. Check your login and the page structure.")
	}
	if strict {
		if !complete {
			return d, bz.Invalid("The storage page is incomplete. Could not verify directory contents.")
		}
		want := map[string]bool{}
		for name := range d.entries {
			want[suffix+"/"+name] = true
		}
		if !maps.Equal(want, deletable) {
			return d, bz.Invalid("The file list and available management actions disagree. Stopped.")
		}
	}
	d.used = sizes["lblFolderSize"]
	d.capacity = sizes["lblMaxSize"]
	return d, nil
}

func fileBytes(c *bz.Client, remote string, limit int, download bool) ([]byte, error) {
	if e := RemotePath(remote); e != nil {
		return nil, e
	}
	r, e := c.Exchange(bz.Request{Path: "/userfiles/" + quotePath(remote), Private: true, Limit: int64(max(1, limit))})
	if e != nil {
		return nil, e
	}
	if len(r.Body) > limit {
		return nil, bz.Invalid("File exceeds the expected size.")
	}
	if download && strings.Contains(strings.ToLower(r.Header.Get("Content-Type")), "text/html") && !strings.Contains(strings.ToLower(r.Header.Get("Content-Disposition")), "attachment") {
		return nil, bz.Invalid("Received a web page instead of a file. Check the path and your login.")
	}
	return r.Body, nil
}

func directoryPlan(c *bz.Client, dir string) (directory, map[string]string, []string, error) {
	root, e := readDirectory(c, "", true)
	if e != nil {
		return root, nil, nil, e
	}
	entries := root.entries
	missing := []string{}
	parent := ""
	if dir != "" {
		for _, name := range strings.Split(dir, "/") {
			child := at(parent, name)
			switch entries[name] {
			case "":
				missing = append(missing, child)
				entries = nil
			case "folder":
				d, e := readDirectory(c, child, true)
				if e != nil {
					return root, nil, nil, e
				}
				entries = d.entries
			default:
				return root, nil, nil, bz.Invalid("A file already exists at the requested directory path.")
			}
			parent = child
		}
	}
	return root, entries, missing, nil
}

func makeDirs(c *bz.Client, paths []string) error {
	for _, path := range paths {
		parent, name := splitRemote(path)
		d, e := readDirectory(c, parent, true)
		if e != nil {
			return e
		}
		if d.entries[name] != "" {
			return bz.Invalid("The directory state has changed. Preview again.")
		}
		if _, e = c.Submit("/userfile/newfolder", url.Values{"path": {remoteSuffix(parent)}, "name": {name}}); e != nil {
			return e
		}
	}
	return nil
}

func checkDestination(c *bz.Client, dir, name string, size int) error {
	d, e := readDirectory(c, dir, true)
	if e != nil {
		return e
	}
	if d.entries[name] != "" {
		return bz.Invalid("The file state has changed. Preview again.")
	}
	if size > d.available() {
		return bz.Invalid("Insufficient storage space. No files will be deleted automatically.")
	}
	return nil
}

func sendFile(c *bz.Client, dir, name string, data []byte) error {
	n := max(1, len(data)/chunkSize)
	uid := strconv.Itoa(len(data)) + "-" + opstate.RandomKey(16)
	for i := 0; i < n; i++ {
		end := (i + 1) * chunkSize
		if i == n-1 {
			end = len(data)
		}
		block := data[i*chunkSize : end]
		fields := url.Values{"path": {remoteSuffix(dir)}, "filename": {name}, "resumableChunkNumber": {strconv.Itoa(i + 1)}, "resumableChunkSize": {strconv.Itoa(chunkSize)}, "resumableCurrentChunkSize": {strconv.Itoa(len(block))}, "resumableTotalSize": {strconv.Itoa(len(data))}, "resumableType": {"application/octet-stream"}, "resumableIdentifier": {uid}, "resumableFilename": {name}, "resumableRelativePath": {name}, "resumableTotalChunks": {strconv.Itoa(n)}}
		body, kind, e := bz.FileForm(fields, "file", name, block, "")
		if e != nil {
			return e
		}
		r, e := c.Exchange(bz.Request{Path: "/userfile/uploadfile", Private: true, Data: body, ContentType: kind})
		if e != nil {
			return e
		}
		if i == n-1 || len(bytes.TrimSpace(r.Body)) != 0 {
			if _, e = bz.FormResult(r.Body); e != nil {
				return e
			}
		}
	}
	return nil
}

func fileMatches(path string, meta bz.Object) bool {
	file, e := os.Open(path)
	if e != nil {
		return false
	}
	defer file.Close()
	h := sha256.New()
	n, e := io.Copy(h, file)
	return e == nil && n == int64(meta.Int("bytes")) && hex.EncodeToString(h.Sum(nil)) == meta.String("sha256")
}

func overlaps(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

func uploadKey(remote string) string { return fileio.Digest([]byte(remote))[:32] + ".json" }

func storageJournals(dir, uid string, q Request) (string, []bz.Object, error) {
	paths, e := opstate.JournalPaths(dir)
	if e != nil {
		return "", nil, e
	}
	plans := []bz.Object{}
	record := ""
	for _, p := range paths {
		state, e := opstate.LoadState(p, uid, true)
		if e != nil {
			return "", nil, e
		}
		plan := state.Map("plan")
		remote := plan.String("remote")
		if len(plan) != 5 || plan["action"] != "upload" || !fileio.HasDigest(plan) || RemotePath(remote) != nil || filepath.Base(p) != uploadKey(remote) {
			return "", nil, opstate.InvalidPending()
		}
		plans = append(plans, plan)
		if remote == q.Remote {
			if record != "" {
				return "", nil, opstate.InvalidPending()
			}
			record = p
		}
		if q.Action != "usage" && q.Action != "verify" && (overlaps(q.Remote, remote) || q.Target != "" && overlaps(q.destination(), remote)) {
			return "", nil, bz.Uncertain("This path overlaps a pending upload. Use botzone storage verify. Do not resubmit.", plan, bz.Object{"phase": "preflight", "error_code": "PENDING_OPERATION", "uploaded": nil, "verified": false, "verification": "unverified"})
		}
	}
	if record == "" && q.Action != "usage" && q.Action != "verify" {
		record = filepath.Join(dir, uploadKey(q.Remote))
		if _, e := os.Lstat(record); !errors.Is(e, os.ErrNotExist) {
			return "", nil, bz.Invalid("Conflicting local storage records. Verify manually.")
		}
	}
	return record, plans, nil
}

func (q Request) destination() string {
	if q.Action == "rename" {
		dir, _ := splitRemote(q.Remote)
		return at(dir, q.Target)
	}
	return q.Target
}

func Run(c *bz.Client, q Request) (bz.Object, error) {
	if q.Action != "usage" && (q.Action != "list" || q.Remote != "") {
		if e := RemotePath(q.Remote); e != nil {
			return nil, e
		}
	}
	if q.Target != "" {
		if e := RemotePath(q.Target); e != nil {
			return nil, e
		}
	}
	if q.Action == "upload" || q.Action == "verify" {
		f, e := os.Lstat(q.Local)
		if e != nil || !f.Mode().IsRegular() {
			return nil, bz.Invalid("Specify a regular local file. Links are not allowed.")
		}
	}
	if q.Action == "download" {
		if _, e := os.Lstat(q.Out); !errors.Is(e, os.ErrNotExist) {
			return nil, bz.Invalid("The download destination already exists. Specify a new file.")
		}
	}
	uid := q.Apply
	apply := uid != ""
	if !apply {
		_, id, e := c.Listing("")
		if e != nil {
			return nil, e
		}
		uid = id
	}
	var record string
	var plans []bz.Object
	var slot *opstate.Preview
	var e error
	if q.Action != "list" && q.Action != "download" {
		folder, e := c.AccountDirectory("storage", uid)
		if e != nil {
			return nil, e
		}
		lock, e := opstate.Exclusive(folder)
		if e != nil {
			return nil, e
		}
		defer lock.Close()
		if apply {
			if _, _, e = c.Listing(uid); e != nil {
				return nil, e
			}
		}
		record, plans, e = storageJournals(folder, uid, q)
		if e != nil {
			return nil, e
		}
		if q.Action != "verify" && q.Action != "usage" {
			var source any
			if q.Action == "upload" {
				source = opstate.LocalPath(q.Local)
			}
			slot, e = opstate.NewPreview(record, uid, q.Action, q.Remote, bz.OrNull(q.Target), source)
			if e != nil {
				return nil, e
			}
			if !apply {
				if e = slot.Begin(false); e != nil {
					return nil, e
				}
			}
		}
	}
	var result bz.Object
	switch q.Action {
	case "usage", "list":
		d, e := readDirectory(c, q.Remote, false)
		if e != nil {
			return nil, e
		}
		result = d.info()
		if q.Action == "usage" {
			delete(result, "entries")
			result["pending_uploads"] = plans
		}
	case "mkdir":
		_, _, paths, err := directoryPlan(c, q.Remote)
		if err != nil {
			return nil, err
		}
		result = bz.Object{"remote": q.Remote, "new_directories": paths}
		if e = slot.Check(result, q.WriteOptions, nil); e != nil {
			return nil, e
		}
		if apply && len(paths) > 0 {
			if e = makeDirs(c, paths); e != nil {
				return nil, e
			}
			if _, e = readDirectory(c, q.Remote, true); e != nil {
				return nil, e
			}
		}
	case "upload":
		result, e = upload(c, q, uid, record, slot)
	case "download", "verify":
		result, e = readStorage(c, q, record, plans)
	case "delete", "move", "rename", "copy":
		result, e = treeOperation(c, q, slot)
	default:
		return nil, bz.Invalid("Unknown storage operation.")
	}
	if e != nil {
		return nil, e
	}
	if slot != nil && q.Action != "upload" {
		result["verified"] = apply
		result["verification"] = "plan"
		if apply {
			result["verification"] = "tree"
		}
	}
	return result.With(bz.Object{"action": q.Action, "account_id": uid, "dry_run": slot != nil && !apply}), nil
}

func readStorage(c *bz.Client, q Request, record string, plans []bz.Object) (bz.Object, error) {
	dir, name := splitRemote(q.Remote)
	d, e := readDirectory(c, dir, false)
	if e != nil {
		return nil, e
	}
	if d.entries[name] != "file" {
		return nil, bz.Invalid("Remote file not found or the target is a directory.")
	}
	data, e := fileBytes(c, q.Remote, d.capacity, q.Action == "download")
	if e != nil {
		return nil, e
	}
	m := fileio.Metadata(data)
	m["remote"] = q.Remote
	if q.Action == "download" {
		if _, e = fileio.SaveNew(q.Out, data); e != nil {
			return nil, e
		}
		return m.With(bz.Object{"out": q.Out, "verified": false, "verification": "download_digest"}), nil
	}
	if !fileMatches(q.Local, m) {
		return nil, bz.Invalid("Local and remote file size or SHA-256 mismatch.")
	}
	for _, plan := range plans {
		if plan["remote"] != q.Remote {
			continue
		}
		if plan.Int("bytes") != m.Int("bytes") || plan["sha256"] != m["sha256"] {
			return nil, bz.Uncertain("The current file does not match the original upload digest. The pending record was kept.", plan, bz.Object{"error_code": "UPLOAD_MISMATCH", "phase": "verify", "verified": false, "uploaded": nil})
		}
		if e = bz.RemoveFile(record); e != nil {
			return nil, e
		}
		m.With(bz.Object{"reconciled": true, "uploaded": nil, "reused": nil})
	}
	return m.With(bz.Object{"verified": true, "verification": "remote_sha256"}), nil
}

func sharedParents(old, now bz.Object) bool {
	approved := old.List("new_directories")
	paths, ok := now["new_directories"].([]string)
	if !ok || approved == nil || len(paths) > len(approved) || !old.Clone().With(bz.Object{"new_directories": paths}).Equal(now) {
		return false
	}
	for i, s := range paths {
		if approved[len(approved)-len(paths)+i] != s {
			return false
		}
	}
	return true
}

func upload(c *bz.Client, q Request, uid, record string, p *opstate.Preview) (bz.Object, error) {
	dir, name := splitRemote(q.Remote)
	root, entries, missing, e := directoryPlan(c, dir)
	if e != nil {
		return nil, e
	}
	switch entries[name] {
	case "folder":
		return nil, bz.Invalid("The upload destination is a directory. Specify the full file path.")
	case "file":
		b, e := fileBytes(c, q.Remote, root.capacity, false)
		if e != nil {
			return nil, e
		}
		m := fileio.Metadata(b)
		if !fileMatches(q.Local, m) {
			return nil, bz.Invalid("A remote file with the same name has different contents. Overwriting is not allowed.")
		}
		plan := m.With(bz.Object{"remote": q.Remote, "reused": true, "new_directories": []string{}})
		if e = p.Check(plan, q.WriteOptions, nil); e != nil {
			return nil, e
		}
		return plan.With(bz.Object{"bytes_required": 0, "uploaded": false, "verified": true, "verification": "remote_sha256"}), nil
	}
	stat, e := os.Lstat(q.Local)
	if e != nil {
		return nil, e
	}
	if stat.Size() > int64(root.available()) {
		return nil, bz.Invalid("Insufficient storage space. No files will be deleted automatically.")
	}
	b, e := fileio.ReadLocal(q.Local, stat.Size())
	if e != nil {
		return nil, e
	}
	if int64(len(b)) != stat.Size() {
		return nil, bz.Invalid("The local file size changed during reading. Preview again.")
	}
	meta := fileio.Metadata(b)
	plan := meta.Clone().With(bz.Object{"remote": q.Remote, "reused": false, "new_directories": missing})
	if e = p.Check(plan, q.WriteOptions, sharedParents); e != nil {
		return nil, e
	}
	apply := q.Apply != ""
	verification := "local_only"
	if apply {
		journal := meta.Clone().With(bz.Object{"action": "upload", "account_id": uid, "remote": q.Remote})
		stage := "mkdir"
		e = makeDirs(c, missing)
		if e == nil {
			stage = "preflight"
			e = checkDestination(c, dir, name, len(b))
		}
		if e == nil {
			stage = "record"
			_, e = opstate.SavePending(record, journal, nil)
		}
		if e == nil {
			stage = "upload"
			e = sendFile(c, dir, name, b)
		}
		if e == nil {
			stage = "verify"
			var remote []byte
			remote, e = fileBytes(c, q.Remote, len(b), false)
			if e == nil && !fileio.Metadata(remote).Equal(meta) {
				e = bz.Issue("UPLOAD_MISMATCH", "verify", "The digest of the downloaded file does not match.")
			}
			if e == nil {
				e = bz.RemoveFile(record)
			}
		}
		if e != nil {
			details := journal.With(bz.Object{"phase": stage, "dry_run": false, "uploaded": false, "reused": false, "verified": false, "verification": "unverified"})
			if bz.ErrorCode(e) == "REJECTED" {
				if stage == "upload" {
					if err := bz.RemoveFile(record); err != nil {
						return nil, err
					}
				}
				return nil, bz.Issue("REJECTED", stage, e.Error(), details, bz.Object{"status": "rejected"})
			}
			if stage == "record" {
				return nil, bz.Issue("LOCAL_IO", stage, "Could not safely save the pending record. No file was sent.", details)
			}
			if stage == "preflight" {
				if code := bz.ErrorCode(e); code != "" && code != "VALIDATION_FAILED" {
					details.With(bz.ErrorInfo(e))
				}
				return nil, bz.Issue("DESTINATION_CHANGED", stage, "No file was sent. Check the directory and destination file.", details)
			}
			details["reused"] = nil
			if stage != "mkdir" {
				details["uploaded"] = nil
			}
			cmd := []string{"botzone", "storage", "verify"}
			if strings.HasPrefix(q.Local, "-") || strings.HasPrefix(q.Remote, "-") {
				cmd = append(cmd, "--")
			}
			details["next_command"] = append(cmd, q.Local, q.Remote)
			return nil, bz.Uncertain("Upload or verification is unconfirmed. Check the directory and file digest. Do not resubmit.", details, bz.ErrorInfo(e))
		}
		verification = "remote_sha256"
	}
	return plan.With(bz.Object{"bytes_required": len(b), "uploaded": apply, "verified": apply, "verification": verification}), nil
}
