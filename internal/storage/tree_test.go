package storage

import (
	"path/filepath"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// TestStorageTree exercises recursive operations and the delete confirmation.
// A stale source or corrupted destination must leave the source intact.
func TestStorageTree(t *testing.T) {
	for _, action := range []string{"copy", "move", "rename", "delete", "corrupt", "changed", "truncated", "malformed"} {
		t.Run(action, func(t *testing.T) {
			site, c := storageSite(t)
			site.folders["src"] = true
			site.folders["src/empty"] = true
			site.files["src/file"] = []byte("abc")
			q := Request{Action: action, Remote: "src", Target: "dest"}
			switch action {
			case "delete":
				q.Target = ""
			case "changed", "corrupt":
				q.Action = "move"
				site.corrupt = action == "corrupt"
			case "truncated", "malformed":
				q.Action = "move"
				site.truncated = action == "truncated"
				site.missingAction = !site.truncated
				if _, e := Run(c, q); e == nil || site.posts > 0 {
					t.Fatal("unsafe listing")
				}
				return
			}
			v, e := Run(c, q)
			if e != nil || site.posts > 0 || v["bytes"] != 3 {
				t.Fatal(v, e)
			}
			q.ApplyAccountID = testsite.Account
			if action == "delete" {
				if _, e = Run(c, q); bz.ErrorCode(e) != "CONFIRMATION_REQUIRED" || site.posts > 0 {
					t.Fatal(e)
				}
				q.Confirmation = v.String("confirmation")
			}
			if action == "changed" {
				site.files["src/file"] = []byte("xyz")
			}
			result, e := Run(c, q)
			if action == "changed" || action == "corrupt" {
				if e == nil || !site.folders["src"] || site.files["src/file"] == nil {
					t.Fatal("lost source", result, e)
				}
				return
			}
			if e != nil || result["verified"] != true {
				t.Fatal(result, e)
			}
			if site.folders["src"] != (action == "copy") {
				t.Fatal("wrong removal", site)
			}
			if action != "delete" && (!site.folders["dest/empty"] || string(site.files["dest/file"]) != "abc") {
				t.Fatal("missing destination", site)
			}
		})
	}
}

// TestDeletePreviewRetirement checks that another action on the same path
// cancels only the current task's code for recursive deletion.
func TestDeletePreviewRetirement(t *testing.T) {
	site, c := storageSite(t)
	site.folders["src"] = true
	site.files["src/file"] = []byte("keep")
	deletion := Request{Action: "delete", Remote: "src"}
	preview := func(task string) string {
		t.Helper()
		t.Setenv("BOTZONE_TASK_ID", task)
		plan, err := Run(c, deletion)
		if err != nil || plan.String("confirmation") == "" {
			t.Fatalf("missing deletion preview for %s: %v", task, err)
		}
		return plan.String("confirmation")
	}
	peer := preview("other")
	old := preview("owner")
	if _, err := Run(c, Request{Action: "copy", Remote: "src", Target: "dest"}); err != nil {
		t.Fatal(err)
	}
	deletion.ApplyAccountID = testsite.Account
	deletion.Confirmation = old
	if _, err := Run(c, deletion); bz.ErrorCode(err) != "PREVIEW_REQUIRED" || site.posts != 0 {
		t.Fatalf("retired deletion: err=%v posts=%d", err, site.posts)
	}
	t.Setenv("BOTZONE_TASK_ID", "other")
	deletion.Confirmation = peer
	if _, err := Run(c, deletion); err != nil || site.posts != 2 || site.folders["src"] {
		t.Fatalf("independent deletion: err=%v posts=%d", err, site.posts)
	}
}

// TestMissingDeleteCode simulates a legacy plan that lost its code entirely.
// The live directory still has a child and must require separate approval.
func TestMissingDeleteCode(t *testing.T) {
	site, c := storageSite(t)
	site.folders["src"] = true
	site.folders["src/empty"] = true
	dir, err := c.AccountDirectory("storage", testsite.Account)
	if err != nil {
		t.Fatal(err)
	}
	q := Request{Action: "delete", Remote: "src"}
	slot, err := q.preparePreview(filepath.Join(dir, uploadKey(q.Remote)), testsite.Account)
	if err != nil {
		t.Fatal(err)
	}
	contents := tree{"": {"kind": "folder"}, "empty": {"kind": "folder"}}
	if err := slot.Save(contents.describe(q.Remote), nil); err != nil {
		t.Fatal(err)
	}
	q.ApplyAccountID = testsite.Account
	if _, err := Run(c, q); bz.ErrorCode(err) != "CONFIRMATION_REQUIRED" || site.posts != 0 {
		t.Fatalf("incomplete approval: err=%v posts=%d", err, site.posts)
	}
}

// TestDeleteChangedDirectory preserves the order of the approval checks.
// A changed snapshot consumes the old approval, even if the folder later empties.
func TestDeleteChangedDirectory(t *testing.T) {
	site, client := storageSite(t)
	site.folders["src"] = true
	q := Request{Action: "delete", Remote: "src"}
	if _, err := Run(client, q); err != nil {
		t.Fatal(err)
	}
	site.files["src/new"] = []byte("new")
	q.ApplyAccountID = testsite.Account
	if _, err := Run(client, q); bz.ErrorCode(err) != "PREVIEW_MISMATCH" || site.posts != 0 {
		t.Fatalf("changed folder: err=%v posts=%d", err, site.posts)
	}
	delete(site.files, "src/new")
	if _, err := Run(client, q); bz.ErrorCode(err) != "PREVIEW_REQUIRED" || site.posts != 0 {
		t.Fatalf("reused old approval: err=%v posts=%d", err, site.posts)
	}
}
