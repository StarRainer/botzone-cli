package storage

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// TestStorageProcessLock checks that only the preview's owner can apply it once.
// A competing process must stop before posting while the account lock is held.
func TestStorageProcessLock(t *testing.T) {
	site, c := storageSite(t)
	q := Request{Action: "mkdir", Remote: "new"}
	if home := os.Getenv("GO_TEST_STORAGE_HOME"); home != "" {
		// Each process sees the same empty remote directory. Only the shared
		// on-disk state can prevent an unauthorized or repeated POST.
		c.Home = home
		q.ApplyAccountID = testsite.Account
		result, err := Run(c, q)
		code := bz.ErrorCode(err)
		switch {
		case err == nil:
			if result["verified"] != true || !site.folders[q.Remote] {
				t.Fatalf("unverified mkdir: %v", result)
			}
			code = "OK"
		case code == "VALIDATION_FAILED" && err.Error() == "Another process is using this directory.":
			code = "LOCKED"
		case code != "PREVIEW_REQUIRED":
			t.Fatal(err)
		}
		fmt.Printf("mkdir result=%s posts=%d\n", code, site.posts)
		return
	}

	t.Setenv("BOTZONE_TASK_ID", "owner")
	if plan, err := Run(c, q); err != nil || plan["dry_run"] != true || site.posts != 0 {
		t.Fatalf("preview: %v, %v, posts=%d", plan, err, site.posts)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	apply := func(task, want string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestStorageProcessLock$")
		cmd.Env = append(os.Environ(), "GO_TEST_STORAGE_HOME="+c.Home, "BOTZONE_TASK_ID="+task)
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "mkdir result="+want+"\n") {
			t.Fatalf("task %s: want %s, got %s (%v)", task, want, out, err)
		}
	}

	// The directory read runs inside the account lock, before Run returns.
	site.render = func(dir, page string) string {
		site.render = nil
		apply("owner", "LOCKED posts=0")
		return page
	}
	if _, err := Run(c, Request{Action: "usage"}); err != nil || site.render != nil || site.posts != 0 {
		t.Fatalf("expected one locked storage read: %v, posts=%d", err, site.posts)
	}
	apply("other", "PREVIEW_REQUIRED posts=0")
	apply("owner", "OK posts=1")
	apply("owner", "PREVIEW_REQUIRED posts=0")
}
