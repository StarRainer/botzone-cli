package storage

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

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

// TestLostDirectoryResponse verifies that an interrupted upload reports the exact
// directory in question. File verification cannot help before any chunks were sent.
func TestLostDirectoryResponse(t *testing.T) {
	for _, tc := range []struct {
		dir     string
		posts   int
		command []string
	}{
		{"a", 1, []string{"botzone", "storage", "list"}},
		{"a/b", 2, []string{"botzone", "storage", "list", "a"}},
		{"-a/b", 2, []string{"botzone", "storage", "list", "--", "-a"}},
	} {
		t.Run(tc.dir, func(t *testing.T) {
			site, c := storageSite(t)
			site.lostDirectory = tc.dir
			local := filepath.Join(t.TempDir(), "source")
			if err := os.WriteFile(local, []byte("payload"), 0600); err != nil {
				t.Fatal(err)
			}
			q := Request{Action: "upload", Remote: tc.dir + "/more/file", Local: local}
			if _, err := Run(c, q); err != nil {
				t.Fatal(err)
			}
			q.ApplyAccountID = testsite.Account
			_, err := Run(c, q)
			report := bz.Report(err)
			if bz.ErrorCode(err) != "WRITE_UNKNOWN" || report["phase"] != "mkdir" ||
				report["uploaded"] != false || report["directory"] != tc.dir {
				t.Fatalf("unexpected creation failure: %v", report)
			}
			if got, _ := report["next_command"].([]string); !slices.Equal(got, tc.command) {
				t.Fatalf("next_command = %q, want %q", got, tc.command)
			}
			usage, err := Run(c, Request{Action: "usage"})
			if err != nil || len(usage["pending_uploads"].([]bz.Object)) != 0 ||
				site.posts != tc.posts || !site.folders[tc.dir] || len(site.files) != 0 {
				t.Fatalf("usage=%v err=%v posts=%d files=%d", usage, err, site.posts, len(site.files))
			}
		})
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
