package storage

import (
	"maps"
	"net/url"
	"slices"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

// Relative paths let us compare two snapshots even when their roots differ.
type tree map[string]bz.Object

// keys returns sorted relative paths so parents precede their descendants.
func (t tree) keys() []string { return slices.Sorted(maps.Keys(t)) }

// equal compares the relative paths and metadata of two directory snapshots.
func (t tree) equal(other tree) bool {
	return maps.EqualFunc(t, other, func(a, data bz.Object) bool { return a.Equal(data) })
}

// describe expands relative paths under the supplied root and totals the file sizes.
func (t tree) describe(root string) bz.Object {
	entries := []bz.Object{}
	size := 0
	for _, relative := range t.keys() {
		item := t[relative]
		entries = append(entries, item.Clone().With(bz.Object{"path": at(root, relative)}))
		size += item.Int("bytes")
	}
	return bz.Object{"remote": root, "entries": entries, "bytes": size}
}

// inspect looks up an entry's type and the capacity shown in its parent directory.
func inspect(c *bz.Client, remote string) (string, int, error) {
	parent, name := splitRemote(remote)
	d, err := readDirectory(c, parent, true)
	if err != nil {
		return "", 0, err
	}
	kind := d.entries[name]
	if kind == "" {
		return "", 0, bz.Invalid("Remote file or directory not found.")
	}
	return kind, d.capacity, nil
}

// snapshot records a remote tree by relative path, including empty directories.
// It reads each file to capture its size and digest.
func snapshot(c *bz.Client, root string) (tree, error) {
	kind, capacity, err := inspect(c, root)
	if err != nil {
		return nil, err
	}
	result := tree{}
	type entry struct{ relative, kind string }
	stack := []entry{{kind: kind}}
	for len(stack) > 0 {
		next := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		path := at(root, next.relative)
		item := bz.Object{"kind": next.kind}
		if next.kind == "file" {
			data, err := fileBytes(c, path, capacity, true)
			if err != nil {
				return nil, err
			}
			item.With(fileio.Metadata(data))
		} else {
			d, err := readDirectory(c, path, true)
			if err != nil {
				return nil, err
			}
			for name, child := range d.entries {
				if err = RemotePath(name); err != nil {
					return nil, err
				}
				stack = append(stack, entry{relative: at(next.relative, name), kind: child})
			}
		}
		result[next.relative] = item
	}
	return result, nil
}

// checkedFile reads a file and rejects any size or digest change since the snapshot.
func checkedFile(c *bz.Client, remote string, item bz.Object) ([]byte, error) {
	data, err := fileBytes(c, remote, item.Int("bytes"), true)
	if err != nil {
		return nil, err
	}
	if fileio.Digest(data) != item["sha256"] || len(data) != item.Int("bytes") {
		return nil, bz.Invalid("File contents changed. Stopped. Recheck the source and destination.")
	}
	return data, nil
}

// removeTree deletes children before their parents and checks each removal.
// During a move it rechecks the destination file before deleting its source.
func removeTree(c *bz.Client, root string, t tree, dest string) error {
	keys := t.keys()
	slices.Reverse(keys)
	for _, relative := range keys {
		path := at(root, relative)
		item := t[relative]
		kind, _, err := inspect(c, path)
		if err != nil {
			return err
		}
		if kind != item["kind"] {
			return bz.Invalid("The type of the item to delete has changed. Preview again.")
		}
		if kind == "file" {
			if _, err = checkedFile(c, path, item); err != nil {
				return err
			}
			if dest != "" {
				if _, err = checkedFile(c, at(dest, relative), item); err != nil {
					return err
				}
			}
		} else {
			d, err := readDirectory(c, path, true)
			if err != nil {
				return err
			}
			if len(d.entries) > 0 {
				return bz.Invalid("The directory still contains items. Deletion stopped. Preview again.")
			}
		}

		if _, err = c.Submit("/userfile/delete/"+quotePath(path), url.Values{}); err != nil {
			return err
		}
		parent, name := splitRemote(path)
		d, err := readDirectory(c, parent, true)
		if err != nil {
			return err
		}
		if d.entries[name] != "" {
			return bz.Invalid("Could not confirm deletion. Check the directory before retrying.")
		}
	}
	return nil
}

// deleteTarget requires a code for a nonempty directory. Recompute this from the
// live snapshot so even a damaged legacy preview cannot authorize a silent delete.
func deleteTarget(c *bz.Client, q Request, preview *opstate.Preview) (bz.Object, error) {
	apply := q.ApplyAccountID != ""
	t, err := snapshot(c, q.Remote)
	if err != nil {
		return nil, err
	}
	plan := t.describe(q.Remote)
	if !apply && len(t) > 1 {
		plan["confirmation"] = opstate.RandomKey(12)
	}
	if err = q.saveOrConsumePreview(preview, plan, nil); err != nil {
		return nil, err
	}
	if apply {
		// Consume and compare first. If an empty directory gained a child,
		// the original approval must expire even if the directory empties again.
		if len(t) > 1 && q.Confirmation == "" {
			return nil, opstate.ConfirmationRequired()
		}
		if err = removeTree(c, q.Remote, t, ""); err != nil {
			return nil, err
		}
	}
	return plan.With(bz.Object{"deleted": apply}), nil
}

// transferTree previews or applies a copy, move or rename. Moving requires
// verification of both trees before removing the source.
func transferTree(c *bz.Client, q Request, preview *opstate.Preview) (bz.Object, error) {
	apply := q.ApplyAccountID != ""
	dest := q.destination()
	dir, name := splitRemote(dest)
	root, entries, dirs, err := directoryPlan(c, dir)
	if err != nil {
		return nil, err
	}
	if entries[name] != "" {
		return nil, bz.Invalid("The remote destination already exists. Cannot overwrite or merge.")
	}
	t, err := snapshot(c, q.Remote)
	if err != nil {
		return nil, err
	}
	plan := t.describe(q.Remote)
	if plan.Int("bytes") > root.available() {
		return nil, bz.Invalid("Insufficient space. The source must remain until the copy is complete and verified.")
	}
	for _, relative := range t.keys() {
		if t[relative]["kind"] == "folder" {
			dirs = append(dirs, at(dest, relative))
		}
	}

	remove := q.Action == "move" || q.Action == "rename"
	plan.With(bz.Object{"target": dest, "new_directories": dirs, "remove_source": remove})
	if err = q.saveOrConsumePreview(preview, plan, nil); err != nil {
		return nil, err
	}
	if !apply {
		return plan, nil
	}

	if err = copyTree(c, q.Remote, dest, t, dirs); err != nil {
		return nil, err
	}
	current, err := snapshot(c, dest)
	if err != nil {
		return nil, err
	}
	if !current.equal(t) {
		return nil, bz.Invalid("The destination differs from the preview. The source was kept. Check both paths.")
	}

	// A move or rename can remove the source only if both trees still match
	// the approved snapshot after the copy.
	if remove {
		current, err = snapshot(c, q.Remote)
		if err != nil {
			return nil, err
		}
		if !current.equal(t) {
			return nil, bz.Invalid("The source changed during copying. Both copies were kept. Check both paths.")
		}
		if err = removeTree(c, q.Remote, t, dest); err != nil {
			return nil, err
		}
	}
	return plan.With(bz.Object{"verified": true, "source_removed": remove}), nil
}

// copyTree creates destination directories and copies the approved files in order.
// It rechecks each source digest and destination before uploading.
func copyTree(c *bz.Client, src, dest string, t tree, dirs []string) error {
	if _, err := makeDirs(c, dirs); err != nil {
		return err
	}
	for _, relative := range t.keys() {
		item := t[relative]
		if item["kind"] != "file" {
			continue
		}
		data, err := checkedFile(c, at(src, relative), item)
		if err != nil {
			return err
		}
		parent, name := splitRemote(at(dest, relative))
		if err = checkDestination(c, parent, name, len(data)); err != nil {
			return err
		}
		if err = sendFile(c, parent, name, data); err != nil {
			return err
		}
	}
	return nil
}
