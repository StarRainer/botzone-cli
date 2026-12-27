package botzone

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type storeSite struct {
	files                                   map[string][]byte
	folders                                 map[string]bool
	posts                                   int
	lost, corrupt, truncated, missingAction bool
}

func storageSite(t *testing.T) (*storeSite, *Client) {
	site := &storeSite{files: map[string][]byte{}, folders: map[string]bool{"": true}}
	client := offline(t, func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Cookie") == "" {
			t.Fatal("unauthenticated")
		}
		path := req.URL.Path
		if path == "/mybots" {
			return responseFor(200, listingHTML()), nil
		}
		if req.Method == "GET" {
			dir := strings.TrimPrefix(strings.TrimPrefix(path, "/userfiles"), "/")
			if b, ok := site.files[dir]; ok {
				return responseFor(200, string(b)), nil
			}
			if !site.folders[dir] {
				return responseFor(404, ""), nil
			}
			page := fmt.Sprintf(`<html><input name="path" value="%s"><span id="lblFolderSize">0</span><span id="lblMaxSize">9999999</span>`, remoteSuffix(dir))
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
			return responseFor(200, page), nil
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
		return responseFor(200, `{"success":true}`), nil
	})
	return site, client
}
func mustInt(t *testing.T, s string) int {
	n, e := strconv.Atoi(s)
	if e != nil {
		t.Fatal(e)
	}
	return n
}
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
	q := StorageRequest{Action: "upload", Local: p, Remote: "新 目录/二进制.bin"}
	plan, e := c.Storage(q)
	if e != nil || site.posts != 0 || plan["dry_run"] != true || plan["verified"] != false {
		t.Fatal(plan, e)
	}
	q.Apply = testAccount
	result, e := c.Storage(q)
	if e != nil || site.posts != 3 || result["verified"] != true || !bytes.Equal(site.files[q.Remote], data) {
		t.Fatal(result, e)
	}
	q.Apply = ""
	v, e := c.Storage(q)
	if e != nil || v["reused"] != true || v["bytes_required"] != 0 {
		t.Fatal(v, e)
	}
	q.Action = "verify"
	if v, e = c.Storage(q); e != nil || v["verified"] != true {
		t.Fatal(e)
	}
	q.Action = "download"
	q.Out = out
	if _, e = c.Storage(q); e != nil {
		t.Fatal(e)
	}
	if _, e = c.Storage(q); e == nil {
		t.Fatal("overwrote local output")
	}
	if b, _ := os.ReadFile(out); !bytes.Equal(b, data) {
		t.Fatal("download mismatch")
	}
}
func TestStorageRecovery(t *testing.T) {
	site, c := storageSite(t)
	site.lost = true
	p := filepath.Join(t.TempDir(), "file")
	os.WriteFile(p, []byte("first"), 0600)
	q := StorageRequest{Action: "upload", Local: p, Remote: "a"}
	if _, e := c.Storage(q); e != nil {
		t.Fatal(e)
	}
	q.Apply = testAccount
	if _, e := c.Storage(q); ErrorCode(e) != "WRITE_UNKNOWN" || site.posts != 1 {
		t.Fatal(e)
	}
	if _, e := c.Storage(StorageRequest{Action: "delete", Remote: "a"}); ErrorCode(e) != "PENDING_OPERATION" {
		t.Fatal("did not block overlapping operation", e)
	}
	v, e := c.Storage(StorageRequest{Action: "usage"})
	if e != nil || len(v["pending_uploads"].([]Object)) != 1 {
		t.Fatal(v, e)
	}
	q.Action = "verify"
	q.Apply = ""
	site.files["a"] = []byte("other")
	os.WriteFile(p, site.files["a"], 0600)
	if _, e = c.Storage(q); ErrorCode(e) != "UPLOAD_MISMATCH" {
		t.Fatal(e)
	}
	site.files["a"] = []byte("first")
	os.WriteFile(p, site.files["a"], 0600)
	if v, e = c.Storage(q); e != nil || v["reconciled"] != true || site.posts != 1 {
		t.Fatal(v, e)
	}
}
func TestStorageTree(t *testing.T) {
	for _, action := range []string{"copy", "move", "rename", "delete", "corrupt", "changed", "truncated", "malformed"} {
		t.Run(action, func(t *testing.T) {
			site, c := storageSite(t)
			site.folders["src"] = true
			site.folders["src/empty"] = true
			site.files["src/file"] = []byte("abc")
			q := StorageRequest{Action: action, Remote: "src", Target: "dest"}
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
				if _, e := c.Storage(q); e == nil || site.posts > 0 {
					t.Fatal("unsafe listing")
				}
				return
			}
			v, e := c.Storage(q)
			if e != nil || site.posts > 0 || v["bytes"] != 3 {
				t.Fatal(v, e)
			}
			q.Apply = testAccount
			if action == "delete" {
				if _, e = c.Storage(q); ErrorCode(e) != "CONFIRMATION_REQUIRED" || site.posts > 0 {
					t.Fatal(e)
				}
				q.Confirmation = v.String("confirmation")
			}
			if action == "changed" {
				site.files["src/file"] = []byte("xyz")
			}
			result, e := c.Storage(q)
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
func TestStoragePathsAndStaleParent(t *testing.T) {
	for _, s := range []string{"", "/r", "a/", "../file", "a/../b", "a\\\\b", "a/./b", "a?b", "%2f", " name", "a/ b", "a//b", "a:b", "a#b", "a\nb"} {
		if RemotePath(s) == nil {
			t.Fatal(s)
		}
	}
	site, c := storageSite(t)
	p := filepath.Join(t.TempDir(), "file")
	os.WriteFile(p, []byte("first"), 0600)
	q := StorageRequest{Action: "upload", Local: p, Remote: "dir/b"}
	site.folders["dir"] = true
	if _, e := c.Storage(q); e != nil {
		t.Fatal(e)
	}
	delete(site.folders, "dir")
	q.Apply = testAccount
	if _, e := c.Storage(q); e == nil || site.posts > 0 {
		t.Fatal("recreated disappeared parent")
	}
}
