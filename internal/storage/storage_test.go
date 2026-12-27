package storage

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

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

type storeSite struct {
	render                                  func(dir, page string) string
	files                                   map[string][]byte
	folders                                 map[string]bool
	lostDirectory                           string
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
			parent := strings.TrimPrefix(req.FormValue("path"), "/")
			dir := at(parent, req.FormValue("name"))
			site.folders[dir] = true
			if dir == site.lostDirectory {
				return nil, io.ErrUnexpectedEOF
			}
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
