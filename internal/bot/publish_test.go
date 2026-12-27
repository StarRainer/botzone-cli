package bot

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	ops "github.com/StarRainer/botzone-cli/internal/operations"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// TestPreflight checks compiler and name blockers and verifies that incomplete
// creation forms stop the request before any submission.
func TestPreflight(t *testing.T) {
	s, c := testsite.Bots(t)
	q := newBot(t)
	result, err := Check(c, q)
	if err != nil || result["ready_to_submit"] != false || result["ready_to_create"] != true {
		t.Fatal(result, err)
	}
	s.Versions = []string{testsite.Version}
	result, err = Check(c, q)
	if err != nil || result["only_name_conflict"] != true {
		t.Fatal(result, err)
	}
	q.Language = "unavailable"
	result, err = Check(c, q)
	if err != nil || result["only_name_conflict"] != false || len(result["blockers"].([]string)) != 2 {
		t.Fatal(result, err)
	}
	q.Language = "rs"
	s.Versions = nil
	for _, name := range []string{"opensource", "enable_keep_running", "code", "id", "name"} {
		s.ModifyHTML = func(html string) string {
			return strings.ReplaceAll(html, `name="`+name+`"`, `disabled name="`+name+`"`)
		}
		if _, err := Release(c, q); err == nil {
			t.Fatal(name)
		}
	}
	if len(s.Posts) > 0 {
		t.Fatal(s.Posts)
	}
}

// TestCheckBusyAccount ensures that lock contention surfaces as a lock error.
// Reporting a pending operation would send the user
// looking for an unrelated submission.
func TestCheckBusyAccount(t *testing.T) {
	_, client := testsite.Bots(t)
	folder, err := client.AccountDirectory("bot", testsite.Account)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := opstate.Exclusive(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()

	// A busy account cannot be checked. Reporting it as a pending submission
	// would send the user to a recovery command for a record that may not exist.
	result, err := Check(client, newBot(t))
	if result != nil || err == nil || err.Error() != "Another process is using this directory." {
		t.Fatalf("expected a lock error, got result %v, error %v", result, err)
	}
}

// TestVerifiedRelease covers creation followed by publishing and verifies that each
// approved preview can be used only once.
func TestVerifiedRelease(t *testing.T) {
	s, c := testsite.Bots(t)
	q := newBot(t)
	for _, action := range []string{"create", "publish"} {
		if action == "publish" {
			q = Request{Action: "publish", BotID: testsite.Bot, Source: q.Source}
		}
		if p, err := Release(c, q); err != nil || p["ready_to_submit"] != true {
			t.Fatal(p, err)
		}
		q.ApplyAccountID = testsite.Account
		result, err := Release(c, q)
		if err != nil ||
			result["status"] != "verified" ||
			result["source_verified"] != true ||
			result["settings_verified"] != true ||
			result["runtime"] != "unknown" {
			t.Fatal(result, err)
		}
		if _, err = Release(c, q); err == nil {
			t.Fatal("replayed approval")
		}
	}
	if len(s.Posts) != 2 || !s.Simple || !s.Persistent || s.Public {
		t.Fatal(s.Posts)
	}
}

// TestLostRelease checks that a lost response can be reconciled from the saved record
// even after the local source has been removed.
func TestLostRelease(t *testing.T) {
	s, c := testsite.Bots(t)
	q := newBot(t)
	s.Lost["/mybots/create"] = true
	if _, err := Release(c, q); err != nil {
		t.Fatal(err)
	}
	q.ApplyAccountID = testsite.Account
	_, err := Release(c, q)
	if bz.ErrorCode(err) != "WRITE_UNKNOWN" {
		t.Fatal(err)
	}
	if _, err = Release(c, q); bz.ErrorCode(err) != "PENDING_OPERATION" {
		t.Fatal(err)
	}
	pending, err := Pending(c)
	if err != nil {
		t.Fatal(err)
	}
	entry := pending["operations"].([]bz.Object)[0]
	if entry["action"] != "create" || !ops.OperationID.MatchString(entry.String("operation_id")) {
		t.Fatal(entry)
	}
	os.Remove(q.Source)
	q.Reconcile = true
	q.ApplyAccountID = ""
	result, err := Release(c, q)
	if err != nil || result["reconciled"] != true || len(s.Posts) != 1 {
		t.Fatal(result, err)
	}
	pending, err = Pending(c)
	if err != nil || len(pending["operations"].([]bz.Object)) != 0 {
		t.Fatal(pending, err)
	}
}

// TestRepair verifies that a settings mismatch can be corrected without publishing
// another version and that public source requires confirmation during repair.
func TestRepair(t *testing.T) {
	for _, public := range []bool{false, true} {
		s, c := testsite.Bots(t)
		q := newBot(t)
		q.Public = public
		s.IgnoreCreate = true
		if public {
			s.Public = true
		}
		if _, err := Release(c, q); err != nil {
			t.Fatal(err)
		}
		q.ApplyAccountID = testsite.Account
		_, err := Release(c, q)
		if bz.ErrorCode(err) != "SETTINGS_MISMATCH" || bz.Report(err)["repairable"] != true {
			t.Fatal(bz.Report(err))
		}
		repair := Request{Action: "repair", OperationID: bz.Report(err).String("operation_id")}
		v, err := Release(c, repair)
		if err != nil || v["confirmation_required"] != public || v["action"] != "repair" {
			t.Fatal(v, err)
		}
		repair.ApplyAccountID = testsite.Account
		if public {
			if _, err = Release(c, repair); bz.ErrorCode(err) != "CONFIRMATION_REQUIRED" {
				t.Fatal(err)
			}
			repair.Confirmation = v.String("confirmation")
		}
		result, err := Release(c, repair)
		if err != nil || result["repaired"] != true || !s.Simple || !s.Persistent || len(s.Posts) != 2 {
			t.Fatal(result, err, s.Posts)
		}
	}
}

// TestReleaseConflict checks that stale inputs, conflicting receipts and remote
// changes cannot trigger a second upload or disclose a private server response.
func TestReleaseConflict(t *testing.T) {
	for _, kind := range []string{"owner", "source", "visibility", "version", "receipt", "rejected", "wrong-task", "changed-source", "unknown"} {
		t.Run(kind, func(t *testing.T) {
			s, c := testsite.Bots(t)
			q := newBot(t)
			if _, err := Release(c, q); err != nil {
				t.Fatal(err)
			}
			q.ApplyAccountID = testsite.Account
			switch kind {
			case "rejected":
				s.Replies["/mybots/create"] = `{"success":false,"reason":"private-fixture-data"}`
			case "receipt":
				s.Replies["/mybots/create"] = `{"success":true,"bot_id":"bad"}`
			case "wrong-task":
				t.Setenv("BOTZONE_TASK_ID", "other")
			case "changed-source":
				os.WriteFile(q.Source, []byte("changed"), 0600)
			case "unknown":
				dir, _ := c.AccountDirectory("bot", testsite.Account)
				os.WriteFile(filepath.Join(dir, "unknown.json"), []byte("unknown"), 0600)
			default:
				s.Lost["/mybots/create"] = true
				if _, err := Release(c, q); bz.ErrorCode(err) != "WRITE_UNKNOWN" {
					t.Fatal(err)
				}
				q.ApplyAccountID = ""
				q.Reconcile = true
				switch kind {
				case "source":
					s.Source = []byte("wrong")
				case "visibility":
					s.Public = true
				case "owner":
					s.Author = testsite.Other
				case "version":
					s.Versions = append(s.Versions, testsite.Other)
				}
			}
			_, err := Release(c, q)
			if err == nil || strings.Contains(err.Error(), "private-fixture-data") {
				t.Fatal(kind, err)
			}
			if kind == "visibility" && bz.ErrorCode(err) != "VISIBILITY_CONFLICT" {
				t.Fatal(err)
			}
			if kind == "source" {
				if bz.ErrorCode(err) != "SOURCE_MISMATCH" {
					t.Fatal(err)
				}
				pending, err := Pending(c)
				if err != nil {
					t.Fatal(err)
				}
				rows := pending.Objects("operations")
				if len(rows) != 1 || rows[0]["error_code"] != "SOURCE_MISMATCH" ||
					rows[0]["status"] != "conflict" || rows[0]["source_verified"] != false {
					t.Fatal("missing source conflict in saved evidence", rows)
				}
			}
			if kind == "rejected" && bz.ErrorCode(err) != "REJECTED" {
				t.Fatal(err)
			}
			if len(s.Posts) > 1 || (kind == "wrong-task" || kind == "unknown" || kind == "changed-source") && len(s.Posts) > 0 {
				t.Fatal(s.Posts)
			}
		})
	}
}

// TestPublicGuard ensures that publishing another version of a public Bot requires
// explicit approval to keep its source public.
func TestPublicGuard(t *testing.T) {
	s, c := testsite.Bots(t)
	s.Public = true
	s.Versions = []string{testsite.Version}
	q := Request{Action: "publish", BotID: testsite.Bot, Source: newBot(t).Source}
	plan, err := Release(c, q)
	if err != nil || plan["ready_to_submit"] != false {
		t.Fatal(plan, err)
	}
	q.ApplyAccountID = testsite.Account
	if _, err = Release(c, q); err == nil || len(s.Posts) != 0 {
		t.Fatal(err)
	}
}

// TestPublishRequiresVerifiableHistory checks a change after preview. The
// history must still be suitable for recovery before sending the new source.
func TestPublishRequiresVerifiableHistory(t *testing.T) {
	site, client := testsite.Bots(t)
	site.Versions = []string{testsite.Other, testsite.Version}
	request := Request{Action: "publish", BotID: site.ID, Source: newBot(t).Source}
	if _, err := Release(client, request); err != nil {
		t.Fatal(err)
	}
	site.Extra = func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/mybots/detail/"+site.ID {
			return nil, nil
		}
		doc := testsite.BotDoc()
		doc["bot"] = site.Detail()
		doc.Map("bot").Objects("versions")[0]["disabled"] = 0
		return testsite.Response(200, testsite.Encode(doc)), nil
	}
	request.ApplyAccountID = testsite.Account
	if _, err := Release(client, request); err == nil || len(site.Posts) != 0 {
		t.Fatal("published despite an unverifiable history", err, site.Posts)
	}
}
