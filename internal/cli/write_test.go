package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// commandResult checks exit status and decodes JSON using a fresh client copy.
// Only the simulated site and temporary records persist between commands.
func commandResult(t *testing.T, base *bz.Client, want int, args ...string) bz.Object {
	t.Helper()
	client := *base
	code, out, diag := executeClient(&client, args...)
	if code != want || want == 0 && diag != "" || want != 0 && out != "" {
		t.Fatalf("%s %s: exit %d, stdout %q, stderr %q", args[0], args[1], code, out, diag)
	}
	if want != 0 {
		out = diag
	}
	var value bz.Object
	if err := json.Unmarshal([]byte(out), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

// recoverWrite runs the returned argument list to check an uncertain write.
func recoverWrite(t *testing.T, c *bz.Client, failure bz.Object) bz.Object {
	t.Helper()
	next := failure.List("next_command")
	if failure["error_code"] != "WRITE_UNKNOWN" || len(next) < 3 || next[0] != "botzone" {
		t.Fatal(failure)
	}
	var args []string
	for _, raw := range next[1:] {
		s, ok := raw.(string)
		if !ok {
			t.Fatal("invalid recovery command", next)
		}
		args = append(args, s)
	}
	return commandResult(t, c, 0, args...)
}

// TestBotWriteContract checks recovery after a lost reply and local source removal.
func TestBotWriteContract(t *testing.T) {
	site, c := testsite.Bots(t)
	site.Lost["/mybots/create"] = true
	source := filepath.Join(t.TempDir(), "demo.rs")
	if err := os.WriteFile(source, site.Source, 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"bot", "create", "Amazons", "Demo", "rs", "simple", source, "--persistent"}
	plan := commandResult(t, c, 0, args...)
	if plan["dry_run"] != true || plan["ready_to_submit"] != true || len(site.Posts) != 0 {
		t.Fatal(plan, site.Posts)
	}
	failed := commandResult(t, c, 1, append(args, "--apply", testsite.Account)...)
	if len(site.Posts) != 1 || site.Posts[0] != "/mybots/create" ||
		site.Public || !site.Persistent || !site.Simple {
		t.Fatal("incorrect submission", site.Posts)
	}
	pending := commandResult(t, c, 0, "bot", "pending")
	if len(pending.List("operations")) != 1 {
		t.Fatal(pending)
	}
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	result := recoverWrite(t, c, failed)
	if result["reconciled"] != true || result["source_verified"] != true || result["settings_verified"] != true {
		t.Fatal(result)
	}
	pending = commandResult(t, c, 0, "bot", "pending")
	if len(site.Posts) != 1 || len(pending.List("operations")) != 0 {
		t.Fatal(pending, site.Posts)
	}
}

// TestStorageWriteContract checks upload recovery for a file named like a flag.
func TestStorageWriteContract(t *testing.T) {
	const remote = "--help"
	const payload = "offline upload"
	local := filepath.Join(t.TempDir(), "local file")
	if err := os.WriteFile(local, []byte(payload), 0600); err != nil {
		t.Fatal(err)
	}
	posts := 0
	c := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
		switch r.Method + " " + r.URL.Path {
		case "GET /mybots":
			return testsite.Response(200, testsite.ListingHTML()), nil
		case "GET /userfiles":
			page := "<html><input name='path' value=''>" +
				"<span id='lblFolderSize'>0</span><span id='lblMaxSize'>999999</span>"
			if posts != 0 {
				page += "<a href='/userfiles/--help'><span class='glyphicon-file'></span></a>" +
					"<button onclick='Delete(this)' data-filename='/--help'></button>"
			}
			return testsite.Response(200, page+"</html>"), nil
		case "GET /userfiles/--help":
			return testsite.Response(200, payload), nil
		case "POST /userfile/uploadfile":
			posts++
			if r.FormValue("filename") != remote {
				t.Fatal("unexpected file name")
			}
			return nil, io.EOF
		default:
			t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
			return nil, nil
		}
	})
	plan := commandResult(t, c, 0, "storage", "upload", "--", local, remote)
	if posts != 0 || plan["dry_run"] != true {
		t.Fatal(plan, posts)
	}
	failure := commandResult(t, c, 1, "storage", "upload", "--apply", testsite.Account, "--", local, remote)
	if posts != 1 {
		t.Fatal(posts)
	}
	result := recoverWrite(t, c, failure)
	if result["verified"] != true || result["reconciled"] != true || result["remote"] != remote {
		t.Fatal(result)
	}
	usage := commandResult(t, c, 0, "storage", "usage")
	if len(usage.List("pending_uploads")) != 0 || posts != 1 {
		t.Fatal(usage, posts)
	}
}
