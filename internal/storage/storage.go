// Package storage manages account files and verifies transfers against local digests.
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

// RemotePath validates a slash-separated path relative to the storage root.
func RemotePath(s string) error {
	if strings.ContainsAny(s, "\\?#%:\"") || !utf8.ValidString(s) ||
		strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return bz.Invalid("Invalid storage path. Avoid URL parameters.")
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || part == "." || part == ".." || part != strings.TrimSpace(part) {
			return bz.Invalid("Use a path relative to the storage root with / separators. Avoid empty or dot segments.")
		}
	}
	return nil
}

// remoteSuffix adds a leading slash for non-root paths and leaves the root empty.
func remoteSuffix(s string) string {
	if s == "" {
		return ""
	}
	return "/" + s
}

// quotePath escapes a remote URL path while preserving its directory separators.
// Spaces use percent encoding so a literal plus sign remains distinct.
func quotePath(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(url.QueryEscape(s), "+", "%20"), "%2F", "/")
}

// at joins relative storage paths without normalizing their components.
func at(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + remoteSuffix(name)
}

// splitRemote separates the final path component from its parent.
// An empty parent denotes the storage root.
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

// available returns unused capacity in bytes, clamped to zero when over quota.
func (d directory) available() int { return max(0, d.capacity-d.used) }

// info collects the directory entries and byte counts for a storage query.
func (d directory) info() bz.Object {
	return bz.Object{
		"remote":          d.path,
		"entries":         d.entries,
		"used":            d.used,
		"capacity":        d.capacity,
		"available_bytes": d.available(),
	}
}

// addEntry accepts a unique immediate child of the requested directory.
// It decodes the link before checking the path and records the entry type.
func (d directory) addEntry(link, suffix string, folder bool) error {
	path, err := url.PathUnescape(link)
	name, ok := strings.CutPrefix(path, "/userfiles"+suffix+"/")
	if err != nil || !ok || name == "" || strings.Contains(name, "/") ||
		name == "." || name == ".." || d.entries[name] != "" || !utf8.ValidString(name) {
		return bz.Invalid("Could not identify a storage entry.")
	}
	d.entries[name] = "file"
	if folder {
		d.entries[name] = "folder"
	}
	return nil
}

// readDirectory checks the directory path and capacity against the returned page.
// Strict mode also requires a complete page whose delete controls agree with its links.
func readDirectory(c *bz.Client, path string, strict bool) (directory, error) {
	d := directory{path: path, entries: map[string]string{}}
	if path != "" {
		if err := RemotePath(path); err != nil {
			return d, err
		}
	}
	suffix := remoteSuffix(path)
	page, err := c.Private("/userfiles" + quotePath(suffix))
	if err != nil {
		return d, err
	}
	sizes := map[string]int{}
	paths, deletable := map[string]bool{}, map[string]bool{}
	var link, label string
	complete := false
	var pageErr error
	if err := bz.Tokens(page, func(tag string, a bz.Attrs, s string) {
		if pageErr != nil {
			return
		}
		if strict && strings.HasPrefix(a["onclick"], "Delete(") {
			name := a["data-filename"]
			if deletable[name] {
				pageErr = bz.Invalid("Duplicate management action for a storage entry.")
				return
			}
			deletable[name] = true
		}
		switch tag {
		case "input":
			if a["name"] == "path" {
				if !a.Has("value") {
					pageErr = bz.InvalidResponse()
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
				pageErr = d.addEntry(link, suffix, folder)
			}
		case "/span":
			label = ""
		case "/html":
			complete = true
		case "":
			if (label == "lblFolderSize" || label == "lblMaxSize") && strings.TrimSpace(s) != "" {
				n, err := strconv.Atoi(strings.TrimSpace(s))
				if err != nil || n < 0 {
					pageErr = bz.Invalid("Could not determine available space.")
					return
				}
				sizes[label] = n
			}
		}
	}); err != nil {
		return d, err
	}
	if pageErr != nil {
		return d, pageErr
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

// fileBytes reads a remote file within the supplied byte limit.
// Download mode rejects HTML unless the server marks it as an attachment.
func fileBytes(c *bz.Client, remote string, limit int, download bool) ([]byte, error) {
	if err := RemotePath(remote); err != nil {
		return nil, err
	}
	response, err := c.Exchange(bz.Request{
		Path:    "/userfiles/" + quotePath(remote),
		Private: true,
		Limit:   int64(max(1, limit)),
	})
	if err != nil {
		return nil, err
	}
	if len(response.Body) > limit {
		return nil, bz.Invalid("File exceeds the expected size.")
	}
	if download &&
		strings.Contains(strings.ToLower(response.Header.Get("Content-Type")), "text/html") &&
		!strings.Contains(strings.ToLower(response.Header.Get("Content-Disposition")), "attachment") {
		return nil, bz.Invalid("Received a web page instead of a file. Check the path and your login.")
	}
	return response.Body, nil
}

// directoryPlan returns the root, target entries and missing paths in creation order.
// Once a parent is missing, all remaining components must also be created.
func directoryPlan(c *bz.Client, dir string) (directory, map[string]string, []string, error) {
	root, err := readDirectory(c, "", true)
	if err != nil {
		return root, nil, nil, err
	}
	entries := root.entries
	missing := []string{}
	parent := ""
	if dir == "" {
		return root, entries, missing, nil
	}
	for _, name := range strings.Split(dir, "/") {
		child := at(parent, name)
		switch entries[name] {
		case "":
			missing = append(missing, child)
			entries = nil
		case "folder":
			d, err := readDirectory(c, child, true)
			if err != nil {
				return root, nil, nil, err
			}
			entries = d.entries
		default:
			return root, nil, nil, bz.Invalid("A file already exists at the requested directory path.")
		}
		parent = child
	}
	return root, entries, missing, nil
}

// makeDirs creates directories in order, rechecking each parent before writing.
// It stops if any planned name has become occupied.
func makeDirs(c *bz.Client, paths []string) error {
	for _, path := range paths {
		parent, name := splitRemote(path)
		d, err := readDirectory(c, parent, true)
		if err != nil {
			return err
		}
		if d.entries[name] != "" {
			return bz.Invalid("The directory state has changed. Preview again.")
		}
		if _, err = c.Submit("/userfile/newfolder", url.Values{"path": {remoteSuffix(parent)}, "name": {name}}); err != nil {
			return err
		}
	}
	return nil
}

// checkDestination rechecks the parent, free space and filename before upload.
func checkDestination(c *bz.Client, dir, name string, size int) error {
	d, err := readDirectory(c, dir, true)
	if err != nil {
		return err
	}
	if d.entries[name] != "" {
		return bz.Invalid("The file state has changed. Preview again.")
	}
	if size > d.available() {
		return bz.Invalid("Insufficient storage space. No files will be deleted automatically.")
	}
	return nil
}

// sendFile uploads ordered chunks under one identifier and checks the final reply.
// Intermediate responses may be empty.
func sendFile(c *bz.Client, dir, name string, data []byte) error {
	// The upload protocol folds a short remainder into the final chunk.
	chunks := max(1, len(data)/chunkSize)
	uploadID := strconv.Itoa(len(data)) + "-" + opstate.RandomKey(16)
	for i := 0; i < chunks; i++ {
		end := (i + 1) * chunkSize
		if i == chunks-1 {
			end = len(data)
		}
		block := data[i*chunkSize : end]
		fields := url.Values{
			"path":                      {remoteSuffix(dir)},
			"filename":                  {name},
			"resumableChunkNumber":      {strconv.Itoa(i + 1)},
			"resumableChunkSize":        {strconv.Itoa(chunkSize)},
			"resumableCurrentChunkSize": {strconv.Itoa(len(block))},
			"resumableTotalSize":        {strconv.Itoa(len(data))},
			"resumableType":             {"application/octet-stream"},
			"resumableIdentifier":       {uploadID},
			"resumableFilename":         {name},
			"resumableRelativePath":     {name},
			"resumableTotalChunks":      {strconv.Itoa(chunks)},
		}
		body, contentType, err := bz.FileForm(fields, "file", name, block, "")
		if err != nil {
			return err
		}
		response, err := c.Exchange(bz.Request{
			Path:        "/userfile/uploadfile",
			Private:     true,
			Data:        body,
			ContentType: contentType,
		})
		if err != nil {
			return err
		}
		if i == chunks-1 || len(bytes.TrimSpace(response.Body)) != 0 {
			if _, err = bz.FormResult(response.Body); err != nil {
				return err
			}
		}
	}
	return nil
}

// fileMatches compares a local file's byte count and SHA-256 with recorded metadata.
// Read failures count as mismatches.
func fileMatches(path string, meta bz.Object) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	h := sha256.New()
	n, err := io.Copy(h, file)
	return err == nil && n == int64(meta.Int("bytes")) && hex.EncodeToString(h.Sum(nil)) == meta.String("sha256")
}

// overlaps reports whether the paths are equal or one contains the other.
// A shared filename prefix alone does not count.
func overlaps(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

// uploadKey derives a stable record filename from the remote path.
func uploadKey(remote string) string { return fileio.Digest([]byte(remote))[:32] + ".json" }

// storageJournals checks pending uploads and finds the account's target record.
// An overlap blocks changes but still permits usage and verification requests.
func storageJournals(dir, accountID string, q Request) (string, []bz.Object, error) {
	paths, err := opstate.JournalPaths(dir)
	if err != nil {
		return "", nil, err
	}
	plans := []bz.Object{}
	record := ""
	// Usage lists pending uploads and verify can resolve one. Other operations
	// must leave both the pending file and its parent directories untouched.
	checkConflicts := q.Action != "usage" && q.Action != "verify"
	for _, path := range paths {
		state, err := opstate.LoadState(path, accountID, true)
		if err != nil {
			return "", nil, err
		}
		plan := state.Map("plan")
		remote := plan.String("remote")
		if len(plan) != 5 || plan["action"] != "upload" || !fileio.HasDigest(plan) ||
			RemotePath(remote) != nil || filepath.Base(path) != uploadKey(remote) {
			return "", nil, opstate.InvalidPending()
		}
		plans = append(plans, plan)
		if remote == q.Remote {
			if record != "" {
				return "", nil, opstate.InvalidPending()
			}
			record = path
		}
		if checkConflicts && (overlaps(q.Remote, remote) ||
			(q.Target != "" && overlaps(q.destination(), remote))) {
			return "", nil, bz.Uncertain("This path overlaps a pending upload. Use botzone storage verify. Do not resubmit.",
				plan, bz.Object{
					"phase":        "preflight",
					"error_code":   "PENDING_OPERATION",
					"uploaded":     nil,
					"verified":     false,
					"verification": "unverified",
				})
		}
	}
	if record == "" && checkConflicts {
		record = filepath.Join(dir, uploadKey(q.Remote))
		if _, err := os.Lstat(record); !errors.Is(err, os.ErrNotExist) {
			return "", nil, bz.Invalid("Conflicting local storage records. Verify manually.")
		}
	}
	return record, plans, nil
}

// destination resolves a rename within the original directory.
// Other operations already supply the full target path.
func (q Request) destination() string {
	if q.Action == "rename" {
		dir, _ := splitRemote(q.Remote)
		return at(dir, q.Target)
	}
	return q.Target
}

// validatePaths checks remote paths and local file constraints before account lookup.
func (q Request) validatePaths() error {
	if q.Action != "usage" && (q.Action != "list" || q.Remote != "") {
		if err := RemotePath(q.Remote); err != nil {
			return err
		}
	}
	if q.Target != "" {
		if err := RemotePath(q.Target); err != nil {
			return err
		}
	}
	if q.Action == "upload" || q.Action == "verify" {
		f, err := os.Lstat(q.Local)
		if err != nil || !f.Mode().IsRegular() {
			return bz.Invalid("Specify a regular local file. Links are not allowed.")
		}
	}
	if q.Action == "download" {
		if _, err := os.Lstat(q.Out); !errors.Is(err, os.ErrNotExist) {
			return bz.Invalid("The download destination already exists. Specify a new file.")
		}
	}

	return nil
}

// Run validates paths and dispatches a storage request for one account.
// It holds the account lock while handling previews and pending upload records.
func Run(c *bz.Client, q Request) (bz.Object, error) {
	if err := q.validatePaths(); err != nil {
		return nil, err
	}

	accountID := q.ApplyAccountID
	apply := accountID != ""
	if !apply {
		_, id, err := c.Listing("")
		if err != nil {
			return nil, err
		}
		accountID = id
	}

	var record string
	var plans []bz.Object
	var slot *opstate.Preview
	var err error
	if q.Action != "list" && q.Action != "download" {
		folder, err := c.AccountDirectory("storage", accountID)
		if err != nil {
			return nil, err
		}
		lock, err := opstate.Exclusive(folder)
		if err != nil {
			return nil, err
		}
		defer lock.Close()
		if apply {
			if _, _, err = c.Listing(accountID); err != nil {
				return nil, err
			}
		}
		record, plans, err = storageJournals(folder, accountID, q)
		if err != nil {
			return nil, err
		}
		if q.Action != "verify" && q.Action != "usage" {
			var source any
			if q.Action == "upload" {
				source = opstate.LocalPath(q.Local)
			}
			slot, err = opstate.NewPreview(record, accountID, q.Action, q.Remote, bz.OrNull(q.Target), source)
			if err != nil {
				return nil, err
			}
			if !apply {
				if err = slot.Begin(false); err != nil {
					return nil, err
				}
			}
		}
	}

	var result bz.Object
	switch q.Action {
	case "usage", "list":
		d, err := readDirectory(c, q.Remote, false)
		if err != nil {
			return nil, err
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
		if err = slot.Check(result, q.WriteOptions, nil); err != nil {
			return nil, err
		}
		if apply && len(paths) > 0 {
			if err = makeDirs(c, paths); err != nil {
				return nil, err
			}
			if _, err = readDirectory(c, q.Remote, true); err != nil {
				return nil, err
			}
		}
	case "upload":
		result, err = upload(c, q, accountID, record, slot)
	case "download", "verify":
		result, err = readStorage(c, q, record, plans)
	case "delete", "move", "rename", "copy":
		result, err = treeOperation(c, q, slot)
	default:
		return nil, bz.Invalid("Unknown storage operation.")
	}
	if err != nil {
		return nil, err
	}

	if slot != nil && q.Action != "upload" {
		result["verified"] = apply
		result["verification"] = "plan"
		if apply {
			result["verification"] = "tree"
		}
	}
	return result.With(bz.Object{
		"action":     q.Action,
		"account_id": accountID,
		"dry_run":    slot != nil && !apply,
	}), nil
}

// readStorage downloads to a new file or compares the remote and local digests.
// Verification clears a pending upload only if its original digest also matches.
func readStorage(c *bz.Client, q Request, record string, plans []bz.Object) (bz.Object, error) {
	dir, name := splitRemote(q.Remote)
	d, err := readDirectory(c, dir, false)
	if err != nil {
		return nil, err
	}
	if d.entries[name] != "file" {
		return nil, bz.Invalid("Remote file not found or the target is a directory.")
	}
	data, err := fileBytes(c, q.Remote, d.capacity, q.Action == "download")
	if err != nil {
		return nil, err
	}
	meta := fileio.Metadata(data)
	meta["remote"] = q.Remote
	if q.Action == "download" {
		if _, err = fileio.SaveNew(q.Out, data); err != nil {
			return nil, err
		}
		return meta.With(bz.Object{"out": q.Out, "verified": false, "verification": "download_digest"}), nil
	}
	if !fileMatches(q.Local, meta) {
		return nil, bz.Invalid("Local and remote file size or SHA-256 mismatch.")
	}

	// Matching the current local file alone cannot clear an older upload record.
	for _, plan := range plans {
		if plan["remote"] != q.Remote {
			continue
		}
		if plan.Int("bytes") != meta.Int("bytes") || plan["sha256"] != meta["sha256"] {
			return nil, bz.Uncertain("The current file does not match the original upload digest. The pending record was kept.",
				plan, bz.Object{
					"error_code": "UPLOAD_MISMATCH",
					"phase":      "verify",
					"verified":   false,
					"uploaded":   nil,
				})
		}
		if err = bz.RemoveFile(record); err != nil {
			return nil, err
		}
		meta.With(bz.Object{"reconciled": true, "uploaded": nil, "reused": nil})
	}
	return meta.With(bz.Object{"verified": true, "verification": "remote_sha256"}), nil
}

// sharedParents allows another upload to create a prefix of the planned directories.
// The remaining suffix and all other plan fields must still match.
func sharedParents(old, now bz.Object) bool {
	approved := old.List("new_directories")
	paths, ok := now["new_directories"].([]string)
	if !ok || approved == nil || len(paths) > len(approved) ||
		!old.Clone().With(bz.Object{"new_directories": paths}).Equal(now) {
		return false
	}
	remaining := approved[len(approved)-len(paths):]
	for i, path := range paths {
		if remaining[i] != path {
			return false
		}
	}
	return true
}

// upload previews or applies a file upload without replacing an existing file.
// An identical destination is reused only after checking its contents.
func upload(c *bz.Client, q Request, accountID, record string, preview *opstate.Preview) (bz.Object, error) {
	dir, name := splitRemote(q.Remote)
	root, entries, missing, err := directoryPlan(c, dir)
	if err != nil {
		return nil, err
	}
	switch entries[name] {
	case "folder":
		return nil, bz.Invalid("The upload destination is a directory. Specify the full file path.")
	case "file":
		data, err := fileBytes(c, q.Remote, root.capacity, false)
		if err != nil {
			return nil, err
		}
		meta := fileio.Metadata(data)
		if !fileMatches(q.Local, meta) {
			return nil, bz.Invalid("A remote file with the same name has different contents. Overwriting is not allowed.")
		}
		plan := meta.With(bz.Object{"remote": q.Remote, "reused": true, "new_directories": []string{}})
		if err = preview.Check(plan, q.WriteOptions, nil); err != nil {
			return nil, err
		}
		return plan.With(bz.Object{
			"bytes_required": 0,
			"uploaded":       false,
			"verified":       true,
			"verification":   "remote_sha256",
		}), nil
	}

	stat, err := os.Lstat(q.Local)
	if err != nil {
		return nil, err
	}
	if stat.Size() > int64(root.available()) {
		return nil, bz.Invalid("Insufficient storage space. No files will be deleted automatically.")
	}
	data, err := fileio.ReadLocal(q.Local, stat.Size())
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != stat.Size() {
		return nil, bz.Invalid("The local file size changed during reading. Preview again.")
	}
	meta := fileio.Metadata(data)
	plan := meta.Clone().With(bz.Object{"remote": q.Remote, "reused": false, "new_directories": missing})
	if err = preview.Check(plan, q.WriteOptions, sharedParents); err != nil {
		return nil, err
	}

	apply := q.ApplyAccountID != ""
	verification := "local_only"
	if apply {
		journal := meta.Clone().With(bz.Object{
			"action":     "upload",
			"account_id": accountID,
			"remote":     q.Remote,
		})
		if err := applyUpload(c, q, record, journal, meta, missing, data); err != nil {
			return nil, err
		}
		verification = "remote_sha256"
	}
	return plan.With(bz.Object{
		"bytes_required": len(data),
		"uploaded":       apply,
		"verified":       apply,
		"verification":   verification,
	}), nil
}

// applyUpload records the digest before sending the first chunk.
// It downloads the file to check the digest and keeps uncertain uploads on record.
func applyUpload(c *bz.Client, q Request, record string, journal, meta bz.Object, missing []string, data []byte) error {
	fail := func(stage string, err error) error {
		return uploadError(q, record, journal, stage, err)
	}
	dir, name := splitRemote(q.Remote)
	if err := makeDirs(c, missing); err != nil {
		return fail("mkdir", err)
	}
	if err := checkDestination(c, dir, name, len(data)); err != nil {
		return fail("preflight", err)
	}
	if _, err := opstate.SavePending(record, journal, nil); err != nil {
		return fail("record", err)
	}
	if err := sendFile(c, dir, name, data); err != nil {
		return fail("upload", err)
	}

	remote, err := fileBytes(c, q.Remote, len(data), false)
	if err != nil {
		return fail("verify", err)
	}
	if !fileio.Metadata(remote).Equal(meta) {
		return fail("verify", bz.Issue("UPLOAD_MISMATCH", "verify", "The digest of the downloaded file does not match."))
	}
	if err := bz.RemoveFile(record); err != nil {
		return fail("verify", err)
	}
	return nil
}

// uploadError reports the failed stage and whether the file may have been sent.
// Explicit upload rejection clears the record. Uncertain delivery requires
// verification.
func uploadError(q Request, record string, journal bz.Object, stage string, err error) error {
	details := journal.With(bz.Object{
		"phase":        stage,
		"dry_run":      false,
		"uploaded":     false,
		"reused":       false,
		"verified":     false,
		"verification": "unverified",
	})
	if bz.ErrorCode(err) == "REJECTED" {
		// A rejection during verification does not prove the upload failed.
		if stage == "upload" {
			if removeErr := bz.RemoveFile(record); removeErr != nil {
				return removeErr
			}
		}
		return bz.Issue("REJECTED", stage, err.Error(), details, bz.Object{"status": "rejected"})
	}
	if stage == "record" {
		return bz.Issue("LOCAL_IO", stage, "Could not safely save the pending record. No file was sent.", details)
	}
	if stage == "preflight" {
		if code := bz.ErrorCode(err); code != "" && code != "VALIDATION_FAILED" {
			details.With(bz.ErrorInfo(err))
		}
		return bz.Issue("DESTINATION_CHANGED", stage, "No file was sent. Check the directory and destination file.", details)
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
	return bz.Uncertain("Upload or verification is unconfirmed. Check the directory and file digest. Do not resubmit.",
		details, bz.ErrorInfo(err))
}
