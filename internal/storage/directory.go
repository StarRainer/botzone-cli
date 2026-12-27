package storage

import (
	"maps"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
)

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
// On failure it returns the path being created, even for a nested directory.
func makeDirs(c *bz.Client, paths []string) (string, error) {
	for _, path := range paths {
		parent, name := splitRemote(path)
		d, err := readDirectory(c, parent, true)
		if err != nil {
			return path, err
		}
		if d.entries[name] != "" {
			return path, bz.Invalid("The directory state has changed. Preview again.")
		}
		if _, err = c.Submit("/userfile/newfolder", url.Values{"path": {remoteSuffix(parent)}, "name": {name}}); err != nil {
			return path, err
		}
	}
	return "", nil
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
