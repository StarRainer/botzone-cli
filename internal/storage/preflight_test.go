package storage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// TestInvalidDestinationOffline rejects impossible operations before any account
// lookup or preview. The client fails the test on even one HTTP request.
func TestInvalidDestinationOffline(t *testing.T) {
	c := testsite.Offline(t, nil)
	for _, q := range []Request{
		{Action: "rename", Remote: "a", Target: "b/c"},
		{Action: "rename", Remote: "a/b", Target: "b"},
		{Action: "copy", Remote: "a", Target: "a/b"},
		{Action: "move", Remote: "a/b", Target: "a"},
		{Action: "move", Remote: "a", Target: "a"},
	} {
		if _, err := Run(c, q); bz.ErrorCode(err) != "VALIDATION_FAILED" {
			t.Fatalf("%s %q to %q: %v", q.Action, q.Remote, q.Target, err)
		}
	}
}

// TestStoragePathsAndStaleParent checks invalid paths and disappearing parents.
// Applying a preview must not recreate a directory that disappeared afterward.
func TestStoragePathsAndStaleParent(t *testing.T) {
	for _, s := range []string{
		"", "/r", "a/", "../file", "a/../b", "a\\\\b", "a/./b", "a?b", "%2f",
		" name", "a/ b", "a//b", "a:b", "a#b", "a\nb",
	} {
		if RemotePath(s) == nil {
			t.Fatal(s)
		}
	}
	site, c := storageSite(t)
	p := filepath.Join(t.TempDir(), "file")
	os.WriteFile(p, []byte("first"), 0600)
	q := Request{Action: "upload", Local: p, Remote: "dir/b"}
	site.folders["dir"] = true
	if _, e := Run(c, q); e != nil {
		t.Fatal(e)
	}
	delete(site.folders, "dir")
	q.ApplyAccountID = testsite.Account
	if _, e := Run(c, q); e == nil || site.posts > 0 {
		t.Fatal("recreated disappeared parent")
	}
}

// TestStorageRequiresVerifiedDestination checks that unsafe listings block writes.
// It covers incomplete pages, inconsistent controls and newly occupied targets.
func TestStorageRequiresVerifiedDestination(t *testing.T) {
	local := filepath.Join(t.TempDir(), "input")
	if e := os.WriteFile(local, []byte("payload"), 0600); e != nil {
		t.Fatal(e)
	}
	for _, q := range []Request{
		{Action: "upload", Remote: "dir/new", Local: local},
		{Action: "mkdir", Remote: "dir/new"},
		{Action: "copy", Remote: "source", Target: "dir/new"},
		{Action: "move", Remote: "source", Target: "dir/new"},
		{Action: "rename", Remote: "dir/existing", Target: "new"},
	} {
		for _, scenario := range []string{
			"truncated-root", "missing-action", "extra-action",
			"duplicate-action", "truncated-recheck", "target-appeared",
		} {
			t.Run(q.Action+"/"+scenario, func(t *testing.T) {
				site, c := storageSite(t)
				site.folders["dir"] = true
				site.files["dir/existing"] = []byte("existing")
				site.files["source"] = []byte("source")
				request := q
				if scenario != "truncated-root" {
					if _, e := Run(c, request); e != nil {
						t.Fatal(e)
					}
					request.ApplyAccountID = testsite.Account
				}
				reads := 0
				site.render = func(dir, page string) string {
					if dir == "" && scenario == "truncated-root" {
						return strings.TrimSuffix(page, "</html>")
					}
					if dir != "dir" {
						return page
					}
					reads++
					switch scenario {
					case "missing-action":
						return strings.Replace(page, "Delete(this)", "Other(this)", 1)
					case "extra-action":
						return strings.Replace(page, "</html>", `<button onclick="Delete(this)" data-filename="/dir/new"></button></html>`, 1)
					case "duplicate-action":
						return strings.Replace(page, "</html>", `<button onclick="Delete(this)" data-filename="/dir/existing"></button></html>`, 1)
					case "truncated-recheck":
						if reads > 1 {
							return strings.TrimSuffix(page, "</html>")
						}
					}
					return page
				}
				if scenario == "target-appeared" {
					site.files["dir/new"] = []byte("payload")
				}
				if _, e := Run(c, request); e == nil || site.posts != 0 {
					t.Fatalf("unsafe destination accepted: error=%v posts=%d", e, site.posts)
				}
			})
		}
	}
}
