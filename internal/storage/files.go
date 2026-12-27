package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"strings"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
)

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

// downloadOrVerify downloads to a new file or compares the remote and local digests.
// Verification clears a pending upload only if its original digest also matches.
func downloadOrVerify(c *bz.Client, q Request, record string, plans []bz.Object) (bz.Object, error) {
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
