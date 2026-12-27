package storage

import (
	"bytes"
	"net/url"
	"os"
	"strconv"
	"strings"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

const chunkSize = 1 << 20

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
		if err = q.saveOrConsumePreview(preview, plan, nil); err != nil {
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
	if err = q.saveOrConsumePreview(preview, plan, sharedParents); err != nil {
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
	if directory, err := makeDirs(c, missing); err != nil {
		details := journal.Clone().With(bz.Object{"directory": directory})
		return uploadError(q, record, details, "mkdir", err)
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
	if stage == "mkdir" {
		parent, _ := splitRemote(details.String("directory"))
		if parent == "" {
			details["next_command"] = recoveryCommand("list")
		} else {
			details["next_command"] = recoveryCommand("list", parent)
		}
		return bz.Uncertain("Directory creation is unconfirmed. No file was sent. Check the parent directory before continuing.",
			details, bz.ErrorInfo(err))
	}

	details["uploaded"] = nil
	details["next_command"] = recoveryCommand("verify", q.Local, q.Remote)
	return bz.Uncertain("Upload or verification is unconfirmed. Check the directory and file digest. Do not resubmit.",
		details, bz.ErrorInfo(err))
}

// recoveryCommand keeps each path in a separate argument and protects paths
// beginning with a dash from being parsed as options.
func recoveryCommand(action string, paths ...string) []string {
	args := []string{"botzone", "storage", action}
	for _, path := range paths {
		if strings.HasPrefix(path, "-") {
			args = append(args, "--")
			break
		}
	}
	return append(args, paths...)
}
