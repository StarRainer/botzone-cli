package storage

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

type storeSite struct {
	render                                  func(dir, page string) string
	files                                   map[string][]byte
	folders                                 map[string]bool
	posts                                   int
	lost, corrupt, truncated, missingAction bool
}

// storageSite serves an in-memory file tree through the offline Botzone client.
// Tests can alter listings, drop upload replies or corrupt file contents.
func storageSite(t *testing.T) (*storeSite, *bz.Client) {
	site := &storeSite{files: map[string][]byte{}, folders: map[string]bool{"": true}}
	client := testsite.Offline(t, func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Cookie") == "" {
			t.Fatal("unauthenticated")
		}
		path := req.URL.Path
		if path == "/mybots" {
			return testsite.Response(200, testsite.ListingHTML()), nil
		}
		if req.Method == "GET" {
			dir := strings.TrimPrefix(strings.TrimPrefix(path, "/userfiles"), "/")
			if b, ok := site.files[dir]; ok {
				return testsite.Response(200, string(b)), nil
			}
			if !site.folders[dir] {
				return testsite.Response(404, ""), nil
			}
			page := fmt.Sprintf(`<html><input name="path" value="%s">`+
				`<span id="lblFolderSize">0</span><span id="lblMaxSize">9999999</span>`, remoteSuffix(dir))
			entry := func(s, kind string) {
				parent, _ := splitRemote(s)
				if parent != dir || s == "" {
					return
				}
				page += fmt.Sprintf(`<a href="/userfiles/%s"><span class="glyphicon-%s"></span></a>`, quotePath(s), kind)
				if !site.missingAction {
					page += fmt.Sprintf(`<button onclick="Delete(this)" data-filename="/%s"></button>`, s)
				}
			}
			for s := range site.folders {
				entry(s, "folder-open")
			}
			for s := range site.files {
				entry(s, "file")
			}
			if !site.truncated {
				page += "</html>"
			}
			if site.render != nil {
				page = site.render(dir, page)
			}
			return testsite.Response(200, page), nil
		}
		site.posts++
		switch {
		case path == "/userfile/newfolder":
			site.folders[at(strings.TrimPrefix(req.FormValue("path"), "/"), req.FormValue("name"))] = true
		case path == "/userfile/uploadfile":
			f, header, e := req.FormFile("file")
			if e != nil {
				t.Fatal(e)
			}
			defer f.Close()
			b, _ := io.ReadAll(f)
			remote := at(strings.TrimPrefix(req.FormValue("path"), "/"), req.FormValue("filename"))
			if len(b) != mustInt(t, req.FormValue("resumableCurrentChunkSize")) || header.Filename != req.FormValue("filename") {
				t.Fatal("bad chunk")
			}
			if site.corrupt {
				b = []byte("corrupt")
			}
			site.files[remote] = append(site.files[remote], b...)
			if site.lost {
				return nil, io.ErrUnexpectedEOF
			}
		case strings.HasPrefix(path, "/userfile/delete/"):
			s := strings.TrimPrefix(path, "/userfile/delete/")
			delete(site.files, s)
			delete(site.folders, s)
		default:
			t.Fatal(path)
		}
		return testsite.Response(200, `{"success":true}`), nil
	})
	return site, client
}

// mustInt parses a decimal form field and fails the test if it is malformed.
func mustInt(t *testing.T, s string) int {
	n, e := strconv.Atoi(s)
	if e != nil {
		t.Fatal(e)
	}
	return n
}

// TestStorageLifecycle checks preview, chunked upload, reuse and digest verification.
// It also verifies the downloaded bytes and prevents overwriting a local file.
func TestStorageLifecycle(t *testing.T) {
	site, c := storageSite(t)
	dir := t.TempDir()
	p := filepath.Join(dir, "input.bin")
	out := filepath.Join(dir, "x")
	data := bytes.Repeat([]byte{42}, 2*chunkSize+3)
	data[0] = 0
	if e := os.WriteFile(p, data, 0600); e != nil {
		t.Fatal(e)
	}
	q := Request{Action: "upload", Local: p, Remote: "新 目录/二进制.bin"}
	plan, e := Run(c, q)
	if e != nil || site.posts != 0 || plan["dry_run"] != true || plan["verified"] != false {
		t.Fatal(plan, e)
	}
	q.ApplyAccountID = testsite.Account
	result, e := Run(c, q)
	if e != nil || site.posts != 3 || result["verified"] != true || !bytes.Equal(site.files[q.Remote], data) {
		t.Fatal(result, e)
	}
	q.ApplyAccountID = ""
	v, e := Run(c, q)
	if e != nil || v["reused"] != true || v["bytes_required"] != 0 {
		t.Fatal(v, e)
	}
	q.Action = "verify"
	if v, e = Run(c, q); e != nil || v["verified"] != true {
		t.Fatal(e)
	}
	q.Action = "download"
	q.Out = out
	if _, e = Run(c, q); e != nil {
		t.Fatal(e)
	}
	if _, e = Run(c, q); e == nil {
		t.Fatal("overwrote local output")
	}
	if b, _ := os.ReadFile(out); !bytes.Equal(b, data) {
		t.Fatal("download mismatch")
	}
}

// TestStorageRecovery checks that a lost upload reply blocks overlapping changes.
// Only the original digest can clear the record, without another upload.
func TestStorageRecovery(t *testing.T) {
	site, c := storageSite(t)
	site.lost = true
	p := filepath.Join(t.TempDir(), "file")
	os.WriteFile(p, []byte("first"), 0600)
	q := Request{Action: "upload", Local: p, Remote: "a"}
	if _, e := Run(c, q); e != nil {
		t.Fatal(e)
	}
	q.ApplyAccountID = testsite.Account
	if _, e := Run(c, q); bz.ErrorCode(e) != "WRITE_UNKNOWN" || site.posts != 1 {
		t.Fatal(e)
	}
	if _, e := Run(c, Request{Action: "delete", Remote: "a"}); bz.ErrorCode(e) != "PENDING_OPERATION" {
		t.Fatal("did not block overlapping operation", e)
	}
	v, e := Run(c, Request{Action: "usage"})
	if e != nil || len(v["pending_uploads"].([]bz.Object)) != 1 {
		t.Fatal(v, e)
	}
	q.Action = "verify"
	q.ApplyAccountID = ""
	site.files["a"] = []byte("other")
	os.WriteFile(p, site.files["a"], 0600)
	if _, e = Run(c, q); bz.ErrorCode(e) != "UPLOAD_MISMATCH" {
		t.Fatal(e)
	}
	site.files["a"] = []byte("first")
	os.WriteFile(p, site.files["a"], 0600)
	if v, e = Run(c, q); e != nil || v["reconciled"] != true || site.posts != 1 {
		t.Fatal(v, e)
	}
}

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

// TestStorageVerifyCommand checks argument boundaries in the recovery command.
// Paths beginning with a dash must follow the option terminator.
func TestStorageVerifyCommand(t *testing.T) {
	for _, tc := range []struct {
		local, remote string
		want          []string
	}{
		{"input", "dest", []string{"botzone", "storage", "verify", "input", "dest"}},
		{"-h", "dest", []string{"botzone", "storage", "verify", "--", "-h", "dest"}},
		{"input", "--help", []string{"botzone", "storage", "verify", "--", "input", "--help"}},
	} {
		t.Run(tc.local+"/"+tc.remote, func(t *testing.T) {
			t.Chdir(t.TempDir())
			site, c := storageSite(t)
			site.lost = true
			if e := os.WriteFile(tc.local, []byte("payload"), 0600); e != nil {
				t.Fatal(e)
			}
			q := Request{Action: "upload", Local: tc.local, Remote: tc.remote}
			if _, e := Run(c, q); e != nil {
				t.Fatal(e)
			}
			q.ApplyAccountID = testsite.Account
			_, e := Run(c, q)
			if bz.ErrorCode(e) != "WRITE_UNKNOWN" || site.posts != 1 {
				t.Fatal(e)
			}
			if got, _ := bz.Report(e)["next_command"].([]string); !slices.Equal(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
