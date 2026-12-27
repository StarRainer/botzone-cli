package botzone

import (
	"maps"
	"net/url"
	"slices"
	"strings"
)

type tree map[string]Object

func (t tree) keys() []string { return slices.Sorted(maps.Keys(t)) }
func (t tree) equal(other tree) bool {
	return maps.EqualFunc(t, other, func(a, b Object) bool { return a.Equal(b) })
}
func (t tree) describe(root string) Object {
	entries := []Object{}
	size := 0
	for _, k := range t.keys() {
		item := t[k]
		entries = append(entries, item.Clone().With(Object{"path": at(root, k)}))
		size += item.Int("bytes")
	}
	return Object{"remote": root, "entries": entries, "bytes": size}
}
func (c *Client) inspect(remote string) (string, int, error) {
	parent, name := splitRemote(remote)
	d, e := c.directory(parent, true)
	if e != nil {
		return "", 0, e
	}
	kind := d.entries[name]
	if kind == "" {
		return "", 0, Invalid("Remote file or directory not found.")
	}
	return kind, d.capacity, nil
}
func (c *Client) snapshot(root string) (tree, error) {
	kind, capacity, e := c.inspect(root)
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
		item := Object{"kind": k}
		if k == "file" {
			b, e := c.fileBytes(path, capacity, true)
			if e != nil {
				return nil, e
			}
			item.With(metadata(b))
		} else {
			d, e := c.directory(path, true)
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
func (c *Client) checkedFile(remote string, item Object) ([]byte, error) {
	b, e := c.fileBytes(remote, item.Int("bytes"), true)
	if e != nil {
		return nil, e
	}
	if digest(b) != item["sha256"] || len(b) != item.Int("bytes") {
		return nil, Invalid("File contents changed. Stopped. Recheck the source and destination.")
	}
	return b, nil
}
func (c *Client) removeTree(root string, t tree, dest string) error {
	keys := t.keys()
	slices.Reverse(keys)
	for _, rel := range keys {
		path := at(root, rel)
		item := t[rel]
		kind, _, e := c.inspect(path)
		if e != nil {
			return e
		}
		if kind != item["kind"] {
			return Invalid("The type of the item to delete has changed. Preview again.")
		}
		if kind == "file" {
			if _, e = c.checkedFile(path, item); e != nil {
				return e
			}
			if dest != "" {
				if _, e = c.checkedFile(at(dest, rel), item); e != nil {
					return e
				}
			}
		} else {
			d, e := c.directory(path, true)
			if e != nil {
				return e
			}
			if len(d.entries) > 0 {
				return Invalid("The directory still contains items. Deletion stopped. Preview again.")
			}
		}
		if _, e = c.submit("/userfile/delete/"+quotePath(path), url.Values{}); e != nil {
			return e
		}
		parent, name := splitRemote(path)
		d, e := c.directory(parent, true)
		if e != nil {
			return e
		}
		if d.entries[name] != "" {
			return Invalid("Could not confirm deletion. Check the directory before retrying.")
		}
	}
	return nil
}
func (c *Client) treeOperation(q StorageRequest, p *preview) (Object, error) {
	apply := q.Apply != ""
	if q.Action == "delete" {
		t, e := c.snapshot(q.Remote)
		if e != nil {
			return nil, e
		}
		plan := t.describe(q.Remote)
		if len(t) > 1 && !apply {
			plan["confirmation"] = randomKey(12)
		}
		if e = p.check(plan, q.WriteOptions, nil); e != nil {
			return nil, e
		}
		if apply {
			if e = c.removeTree(q.Remote, t, ""); e != nil {
				return nil, e
			}
		}
		return plan.With(Object{"deleted": apply}), nil
	}
	if q.Action == "rename" && strings.Contains(q.Target, "/") {
		return nil, Invalid("For rename, specify a new name in the same directory. Use move to change directories.")
	}
	dest := q.destination()
	if RemotePath(dest) != nil || overlaps(q.Remote, dest) {
		return nil, Invalid("The source and destination must be different and neither may contain the other.")
	}
	dir, name := splitRemote(dest)
	root, entries, dirs, e := c.directoryPlan(dir)
	if e != nil {
		return nil, e
	}
	if entries[name] != "" {
		return nil, Invalid("The remote destination already exists. Cannot overwrite or merge.")
	}
	t, e := c.snapshot(q.Remote)
	if e != nil {
		return nil, e
	}
	plan := t.describe(q.Remote)
	if plan.Int("bytes") > root.available() {
		return nil, Invalid("Insufficient space. The source must remain until the copy is complete and verified.")
	}
	for _, k := range t.keys() {
		if t[k]["kind"] == "folder" {
			dirs = append(dirs, at(dest, k))
		}
	}
	remove := q.Action == "move" || q.Action == "rename"
	plan.With(Object{"target": dest, "new_directories": dirs, "remove_source": remove})
	if e = p.check(plan, q.WriteOptions, nil); e != nil {
		return nil, e
	}
	if !apply {
		return plan, nil
	}
	if e = c.makeDirs(dirs); e != nil {
		return nil, e
	}
	for _, k := range t.keys() {
		if t[k]["kind"] == "file" {
			b, e := c.checkedFile(at(q.Remote, k), t[k])
			if e != nil {
				return nil, e
			}
			parent, filename := splitRemote(at(dest, k))
			if e = c.checkDestination(parent, filename, len(b)); e != nil {
				return nil, e
			}
			if e = c.sendFile(parent, filename, b); e != nil {
				return nil, e
			}
		}
	}
	current, e := c.snapshot(dest)
	if e != nil {
		return nil, e
	}
	if !current.equal(t) {
		return nil, Invalid("The destination differs from the preview. The source was kept. Check both paths.")
	}
	if remove {
		current, e = c.snapshot(q.Remote)
		if e != nil {
			return nil, e
		}
		if !current.equal(t) {
			return nil, Invalid("The source changed during copying. Both copies were kept. Check both paths.")
		}
		if e = c.removeTree(q.Remote, t, dest); e != nil {
			return nil, e
		}
	}
	return plan.With(Object{"verified": true, "source_removed": remove}), nil
}
