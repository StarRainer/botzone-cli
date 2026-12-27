package storage

import (
	"maps"
	"net/url"
	"slices"
	"strings"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

type tree map[string]bz.Object

func (t tree) keys() []string { return slices.Sorted(maps.Keys(t)) }

func (t tree) equal(other tree) bool {
	return maps.EqualFunc(t, other, func(a, b bz.Object) bool { return a.Equal(b) })
}

func (t tree) describe(root string) bz.Object {
	entries := []bz.Object{}
	size := 0
	for _, k := range t.keys() {
		item := t[k]
		entries = append(entries, item.Clone().With(bz.Object{"path": at(root, k)}))
		size += item.Int("bytes")
	}
	return bz.Object{"remote": root, "entries": entries, "bytes": size}
}

func inspect(c *bz.Client, remote string) (string, int, error) {
	parent, name := splitRemote(remote)
	d, e := readDirectory(c, parent, true)
	if e != nil {
		return "", 0, e
	}
	kind := d.entries[name]
	if kind == "" {
		return "", 0, bz.Invalid("Remote file or directory not found.")
	}
	return kind, d.capacity, nil
}

func snapshot(c *bz.Client, root string) (tree, error) {
	kind, capacity, e := inspect(c, root)
	if e != nil {
		return nil, e
	}
	result := tree{}
	queue := [][2]string{{"", kind}}
	for len(queue) > 0 {
		next := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		rel, k := next[0], next[1]
		path := at(root, rel)
		item := bz.Object{"kind": k}
		if k == "file" {
			b, e := fileBytes(c, path, capacity, true)
			if e != nil {
				return nil, e
			}
			item.With(fileio.Metadata(b))
		} else {
			d, e := readDirectory(c, path, true)
			if e != nil {
				return nil, e
			}
			for name, child := range d.entries {
				if e = RemotePath(name); e != nil {
					return nil, e
				}
				queue = append(queue, [2]string{at(rel, name), child})
			}
		}
		result[rel] = item
	}
	return result, nil
}

func checkedFile(c *bz.Client, remote string, item bz.Object) ([]byte, error) {
	b, e := fileBytes(c, remote, item.Int("bytes"), true)
	if e != nil {
		return nil, e
	}
	if fileio.Digest(b) != item["sha256"] || len(b) != item.Int("bytes") {
		return nil, bz.Invalid("File contents changed. Stopped. Recheck the source and destination.")
	}
	return b, nil
}

func removeTree(c *bz.Client, root string, t tree, dest string) error {
	keys := t.keys()
	slices.Reverse(keys)
	for _, rel := range keys {
		path := at(root, rel)
		item := t[rel]
		kind, _, e := inspect(c, path)
		if e != nil {
			return e
		}
		if kind != item["kind"] {
			return bz.Invalid("The type of the item to delete has changed. Preview again.")
		}
		if kind == "file" {
			if _, e = checkedFile(c, path, item); e != nil {
				return e
			}
			if dest != "" {
				if _, e = checkedFile(c, at(dest, rel), item); e != nil {
					return e
				}
			}
		} else {
			d, e := readDirectory(c, path, true)
			if e != nil {
				return e
			}
			if len(d.entries) > 0 {
				return bz.Invalid("The directory still contains items. Deletion stopped. Preview again.")
			}
		}
		if _, e = c.Submit("/userfile/delete/"+quotePath(path), url.Values{}); e != nil {
			return e
		}
		parent, name := splitRemote(path)
		d, e := readDirectory(c, parent, true)
		if e != nil {
			return e
		}
		if d.entries[name] != "" {
			return bz.Invalid("Could not confirm deletion. Check the directory before retrying.")
		}
	}
	return nil
}

func treeOperation(c *bz.Client, q Request, p *opstate.Preview) (bz.Object, error) {
	apply := q.Apply != ""
	if q.Action == "delete" {
		t, e := snapshot(c, q.Remote)
		if e != nil {
			return nil, e
		}
		plan := t.describe(q.Remote)
		if len(t) > 1 && !apply {
			plan["confirmation"] = opstate.RandomKey(12)
		}
		if e = p.Check(plan, q.WriteOptions, nil); e != nil {
			return nil, e
		}
		if apply {
			if e = removeTree(c, q.Remote, t, ""); e != nil {
				return nil, e
			}
		}
		return plan.With(bz.Object{"deleted": apply}), nil
	}
	if q.Action == "rename" && strings.Contains(q.Target, "/") {
		return nil, bz.Invalid("For rename, specify a new name in the same directory. Use move to change directories.")
	}
	dest := q.destination()
	if RemotePath(dest) != nil || overlaps(q.Remote, dest) {
		return nil, bz.Invalid("The source and destination must be different and neither may contain the other.")
	}
	dir, name := splitRemote(dest)
	root, entries, dirs, e := directoryPlan(c, dir)
	if e != nil {
		return nil, e
	}
	if entries[name] != "" {
		return nil, bz.Invalid("The remote destination already exists. Cannot overwrite or merge.")
	}
	t, e := snapshot(c, q.Remote)
	if e != nil {
		return nil, e
	}
	plan := t.describe(q.Remote)
	if plan.Int("bytes") > root.available() {
		return nil, bz.Invalid("Insufficient space. The source must remain until the copy is complete and verified.")
	}
	for _, k := range t.keys() {
		if t[k]["kind"] == "folder" {
			dirs = append(dirs, at(dest, k))
		}
	}
	remove := q.Action == "move" || q.Action == "rename"
	plan.With(bz.Object{"target": dest, "new_directories": dirs, "remove_source": remove})
	if e = p.Check(plan, q.WriteOptions, nil); e != nil {
		return nil, e
	}
	if !apply {
		return plan, nil
	}
	if e = makeDirs(c, dirs); e != nil {
		return nil, e
	}
	for _, k := range t.keys() {
		if t[k]["kind"] == "file" {
			b, e := checkedFile(c, at(q.Remote, k), t[k])
			if e != nil {
				return nil, e
			}
			parent, filename := splitRemote(at(dest, k))
			if e = checkDestination(c, parent, filename, len(b)); e != nil {
				return nil, e
			}
			if e = sendFile(c, parent, filename, b); e != nil {
				return nil, e
			}
		}
	}
	current, e := snapshot(c, dest)
	if e != nil {
		return nil, e
	}
	if !current.equal(t) {
		return nil, bz.Invalid("The destination differs from the preview. The source was kept. Check both paths.")
	}
	if remove {
		current, e = snapshot(c, q.Remote)
		if e != nil {
			return nil, e
		}
		if !current.equal(t) {
			return nil, bz.Invalid("The source changed during copying. Both copies were kept. Check both paths.")
		}
		if e = removeTree(c, q.Remote, t, dest); e != nil {
			return nil, e
		}
	}
	return plan.With(bz.Object{"verified": true, "source_removed": remove}), nil
}
