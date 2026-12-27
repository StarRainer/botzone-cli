package query

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/pmezard/go-difflib/difflib"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
)

var sourceFile = regexp.MustCompile(`^([a-f0-9]{24})\.([A-Za-z0-9_+-]{1,16})$`)

// DownloadOwnedSource fetches the latest attachment after the recovery flow
// verifies that the signed-in account owns the selected Bot.
func DownloadOwnedSource(client *bz.Client, live bz.Object) ([]byte, bz.Object, error) {
	return downloadSource(client, live, live, true)
}

// downloadSource checks the attachment's version ID before returning its
// bytes. A login page or JSON error must never be saved as source code.
func downloadSource(client *bz.Client, info, item bz.Object, private bool) ([]byte, bz.Object, error) {
	if info["open_source"] != true && !private {
		return nil, nil, bz.Invalid("This Bot's source is private. Use --private for a Bot you own.")
	}
	path := fmt.Sprintf("/mybots/viewsrc/%s/%d?download=true", info.String("bot_id"), item.Int("version"))
	r, err := client.Exchange(bz.Request{Path: path, Private: private})
	if err != nil {
		return nil, nil, err
	}
	_, params, _ := mime.ParseMediaType(r.Header.Get("Content-Disposition"))
	suffix := sourceFile.FindStringSubmatch(params["filename"])
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if len(suffix) == 0 ||
		suffix[1] != item["version_id"] ||
		len(r.Body) == 0 ||
		kind == "text/html" ||
		kind == "application/json" {
		return nil, nil, bz.Invalid("The download does not match the expected version. Check visibility and login status.")
	}
	return r.Body, item.Clone().With(bz.Object{
		"bytes":     len(r.Body),
		"extension": suffix[2],
		"sha256":    fileio.Digest(r.Body),
		"source":    bz.Site + path,
	}), nil
}

// sourceText strips a leading UTF-8 byte order mark and rejects binary content that
// should be saved to a file instead of printed or diffed.
func sourceText(raw []byte) (string, error) {
	if bytes.IndexByte(raw, 0) >= 0 || !utf8.Valid(raw) {
		return "", bz.Invalid("Specify an output path for binary or compressed source. Files are not unpacked automatically.")
	}
	return strings.TrimPrefix(string(raw), "\ufeff"), nil
}

// sourceLines normalizes line endings and supplies the newline-terminated lines
// expected by the unified diff formatter.
func sourceLines(text string) []string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	if text == "" {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for i := range lines {
		lines[i] += "\n"
	}
	return lines
}

// selectVersions resolves every selector before downloading and preserves
// first occurrence order when aliases identify the same attachment.
func selectVersions(info bz.Object, selectors []string) ([]bz.Object, error) {
	rows := VersionRows(info)
	selected := make([]bz.Object, 0, len(selectors))
	seen := make(map[string]bool, len(selectors))
	for _, selector := range selectors {
		version, err := findVersion(rows, selector)
		if err != nil {
			return nil, err
		}
		id := version.String("version_id")
		if !seen[id] {
			selected = append(selected, version)
			seen[id] = true
		}
	}
	return selected, nil
}

// sourceSelection rejects unsafe output and resolves all requested versions
// from a single set of Bot details.
func sourceSelection(client *bz.Client, id, out string, private bool, selectors ...string) (bz.Object, []bz.Object, error) {
	if private && out == "" {
		return nil, nil, bz.Invalid("With --private, specify a new local output file to keep private content out of logs.")
	}
	info, err := DetailsForBot(client, id, private)
	if err != nil {
		return nil, nil, err
	}
	versions, err := selectVersions(info, selectors)
	return info, versions, err
}

// Source prints public text or saves one attachment in a new local file.
func Source(client *bz.Client, id, selector, out string, private bool) (bz.Object, error) {
	info, versions, err := sourceSelection(client, id, out, private, selector)
	if err != nil {
		return nil, err
	}
	data, metadata, err := downloadSource(client, info, versions[0], private)
	if err != nil {
		return nil, err
	}
	metadata["bot_id"] = id
	if out == "" {
		metadata["code"], err = sourceText(data)
	} else {
		metadata["path"], err = fileio.SaveNew(out, data)
	}
	return metadata, err
}

// Diff compares two versions. Even aliases of the same version must pass the
// source visibility, attachment and text checks before returning an empty diff.
func Diff(client *bz.Client, id, old, newer, out string, private bool) (bz.Object, error) {
	info, versions, err := sourceSelection(client, id, out, private, old, newer)
	if err != nil {
		return nil, err
	}
	baseData, baseMetadata, err := downloadSource(client, info, versions[0], private)
	if err != nil {
		return nil, err
	}
	nextData, nextMetadata := baseData, baseMetadata
	if len(versions) == 2 {
		nextData, nextMetadata, err = downloadSource(client, info, versions[1], private)
		if err != nil {
			return nil, err
		}
	}
	baseText, err := sourceText(baseData)
	if err != nil {
		return nil, err
	}
	nextText, err := sourceText(nextData)
	if err != nil {
		return nil, err
	}
	delta, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A:        sourceLines(baseText),
		B:        sourceLines(nextText),
		FromFile: fmt.Sprintf("v%d", baseMetadata["version"]),
		ToFile:   fmt.Sprintf("v%d", nextMetadata["version"]),
		Context:  3,
	})
	if err != nil {
		return nil, err
	}
	delta = strings.TrimSuffix(delta, "\n")
	result := bz.Object{
		"bot_id":          id,
		"old":             baseMetadata,
		"new":             nextMetadata,
		"identical_bytes": bytes.Equal(baseData, nextData),
	}
	if out != "" {
		result["path"], err = fileio.SaveNew(out, []byte(delta))
	} else {
		runes := []rune(delta)
		result["diff"] = string(runes[:min(len(runes), 30000)])
		result["truncated"] = len(runes) > 30000
	}
	return result, err
}

// Export writes source and metadata for selected versions into a new directory.
func Export(client *bz.Client, id, dir string, queries []string, private bool) (bz.Object, error) {
	info, err := DetailsForBot(client, id, private)
	if err != nil {
		return nil, err
	}
	if info["open_source"] != true && !private {
		return nil, bz.Invalid("This Bot's source is private. Use --private for a Bot you own.")
	}
	items := VersionRows(info)
	if len(queries) != 1 || queries[0] != "all" {
		items, err = selectVersions(info, queries)
		if err != nil {
			return nil, err
		}
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	base := filepath.Join(dir, id)
	if err = os.Mkdir(base, 0700); err != nil {
		return nil, err
	}
	files := []bz.Object{}
	for _, version := range items {
		raw, meta, err := downloadSource(client, info, version, private)
		if err != nil {
			return nil, err
		}
		prefix := filepath.Join(base, fmt.Sprintf("v%d.", version["version"]))
		meta["path"], err = fileio.SaveNew(prefix+meta.String("extension"), raw)
		if err != nil {
			return nil, err
		}
		encoded, err := json.MarshalIndent(meta, "", "  ")
		if err != nil {
			return nil, err
		}
		if _, err = fileio.SaveNew(prefix+"json", encoded); err != nil {
			return nil, err
		}
		files = append(files, meta)
	}
	return bz.Object{"bot_id": id, "files": files}, nil
}
