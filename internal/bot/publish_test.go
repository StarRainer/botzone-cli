package bot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	ops "github.com/StarRainer/botzone-cli/internal/operations"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

func TestPreflight(t *testing.T) {
	s, c := testsite.Bots(t)
	q := newBot(t)
	result, e := Check(c, q)
	if e != nil || result["ready_to_submit"] != false || result["ready_to_create"] != true {
		t.Fatal(result, e)
	}
	s.Versions = []string{testsite.Version}
	result, e = Check(c, q)
	if e != nil || result["only_name_conflict"] != true {
		t.Fatal(result, e)
	}
	q.Language = "unavailable"
	result, e = Check(c, q)
	if e != nil || result["only_name_conflict"] != false || len(result["blockers"].([]string)) != 2 {
		t.Fatal(result, e)
	}
	q.Language = "rs"
	s.Versions = nil
	for _, name := range []string{"opensource", "enable_keep_running", "code", "id", "name"} {
		s.ModifyHTML = func(html string) string {
			return strings.ReplaceAll(html, `name="`+name+`"`, `disabled name="`+name+`"`)
		}
		if _, e := Release(c, q); e == nil {
			t.Fatal(name)
		}
	}
	if len(s.Posts) > 0 {
		t.Fatal(s.Posts)
	}
}

func TestVerifiedRelease(t *testing.T) {
	s, c := testsite.Bots(t)
	q := newBot(t)
	for _, action := range []string{"create", "publish"} {
		if action == "publish" {
			q = Request{Action: "publish", BotID: testsite.Bot, Source: q.Source}
		}
		if p, e := Release(c, q); e != nil || p["ready_to_submit"] != true {
			t.Fatal(p, e)
		}
		q.Apply = testsite.Account
		result, e := Release(c, q)
		if e != nil || result["status"] != "verified" || result["source_verified"] != true || result["settings_verified"] != true || result["runtime"] != "unknown" {
			t.Fatal(result, e)
		}
		if _, e = Release(c, q); e == nil {
			t.Fatal("replayed approval")
		}
	}
	if len(s.Posts) != 2 || !s.Simple || !s.Persistent || s.Public {
		t.Fatal(s.Posts)
	}
}

func TestLostRelease(t *testing.T) {
	s, c := testsite.Bots(t)
	q := newBot(t)
	s.Lost["/mybots/create"] = true
	if _, e := Release(c, q); e != nil {
		t.Fatal(e)
	}
	q.Apply = testsite.Account
	_, e := Release(c, q)
	if bz.ErrorCode(e) != "WRITE_UNKNOWN" {
		t.Fatal(e)
	}
	if _, e = Release(c, q); bz.ErrorCode(e) != "PENDING_OPERATION" {
		t.Fatal(e)
	}
	pending, e := Pending(c)
	if e != nil {
		t.Fatal(e)
	}
	entry := pending["operations"].([]bz.Object)[0]
	if entry["action"] != "create" || !ops.OperationID.MatchString(entry.String("operation_id")) {
		t.Fatal(entry)
	}
	os.Remove(q.Source)
	q.Reconcile = true
	q.Apply = ""
	result, e := Release(c, q)
	if e != nil || result["reconciled"] != true || len(s.Posts) != 1 {
		t.Fatal(result, e)
	}
	pending, e = Pending(c)
	if e != nil || len(pending["operations"].([]bz.Object)) != 0 {
		t.Fatal(pending, e)
	}
}

func TestRepair(t *testing.T) {
	for _, public := range []bool{false, true} {
		s, c := testsite.Bots(t)
		q := newBot(t)
		q.Public = public
		s.IgnoreCreate = true
		if public {
			s.Public = true
		}
		if _, e := Release(c, q); e != nil {
			t.Fatal(e)
		}
		q.Apply = testsite.Account
		_, e := Release(c, q)
		if bz.ErrorCode(e) != "SETTINGS_MISMATCH" || bz.Report(e)["repairable"] != true {
			t.Fatal(bz.Report(e))
		}
		repair := Request{Action: "repair", OperationID: bz.Report(e).String("operation_id")}
		v, e := Release(c, repair)
		if e != nil || v["confirmation_required"] != public || v["action"] != "repair" {
			t.Fatal(v, e)
		}
		repair.Apply = testsite.Account
		if public {
			if _, e = Release(c, repair); bz.ErrorCode(e) != "CONFIRMATION_REQUIRED" {
				t.Fatal(e)
			}
			repair.Confirmation = v.String("confirmation")
		}
		result, e := Release(c, repair)
		if e != nil || result["repaired"] != true || !s.Simple || !s.Persistent || len(s.Posts) != 2 {
			t.Fatal(result, e, s.Posts)
		}
	}
}

func TestReleaseConflict(t *testing.T) {
	for _, kind := range []string{"owner", "source", "visibility", "version", "receipt", "rejected", "wrong-task", "changed-source", "unknown"} {
		t.Run(kind, func(t *testing.T) {
			s, c := testsite.Bots(t)
			q := newBot(t)
			if _, e := Release(c, q); e != nil {
				t.Fatal(e)
			}
			q.Apply = testsite.Account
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
				if _, e := Release(c, q); bz.ErrorCode(e) != "WRITE_UNKNOWN" {
					t.Fatal(e)
				}
				q.Apply = ""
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
			_, e := Release(c, q)
			if e == nil || strings.Contains(e.Error(), "private-fixture-data") {
				t.Fatal(kind, e)
			}
			if kind == "visibility" && bz.ErrorCode(e) != "VISIBILITY_CONFLICT" {
				t.Fatal(e)
			}
			if kind == "source" && bz.ErrorCode(e) != "SOURCE_MISMATCH" {
				t.Fatal(e)
			}
			if kind == "rejected" && bz.ErrorCode(e) != "REJECTED" {
				t.Fatal(e)
			}
			if len(s.Posts) > 1 || (kind == "wrong-task" || kind == "unknown" || kind == "changed-source") && len(s.Posts) > 0 {
				t.Fatal(s.Posts)
			}
		})
	}
}

func TestPublicGuard(t *testing.T) {
	s, c := testsite.Bots(t)
	s.Public = true
	s.Versions = []string{testsite.Version}
	q := Request{Action: "publish", BotID: testsite.Bot, Source: newBot(t).Source}
	plan, e := Release(c, q)
	if e != nil || plan["ready_to_submit"] != false {
		t.Fatal(plan, e)
	}
	q.Apply = testsite.Account
	if _, e = Release(c, q); e == nil || len(s.Posts) != 0 {
		t.Fatal(e)
	}
}
