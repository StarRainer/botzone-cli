package botzone

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreflight(t *testing.T) {
	s, c := fakeBots(t)
	q := newBot(t)
	result, e := c.CheckBot(q)
	if e != nil || result["ready_to_submit"] != false || result["ready_to_create"] != true {
		t.Fatal(result, e)
	}
	s.versions = []string{testVersion}
	result, e = c.CheckBot(q)
	if e != nil || result["only_name_conflict"] != true {
		t.Fatal(result, e)
	}
	q.Language = "unavailable"
	result, e = c.CheckBot(q)
	if e != nil || result["only_name_conflict"] != false || len(result["blockers"].([]string)) != 2 {
		t.Fatal(result, e)
	}
	q.Language = "rs"
	s.versions = nil
	for _, name := range []string{"opensource", "enable_keep_running", "code", "id", "name"} {
		s.modifyHTML = func(html string) string {
			return strings.ReplaceAll(html, `name="`+name+`"`, `disabled name="`+name+`"`)
		}
		if _, e := c.Release(q); e == nil {
			t.Fatal(name)
		}
	}
	if len(s.posts) > 0 {
		t.Fatal(s.posts)
	}
}
func TestVerifiedRelease(t *testing.T) {
	s, c := fakeBots(t)
	q := newBot(t)
	for _, action := range []string{"create", "publish"} {
		if action == "publish" {
			q = BotRequest{Action: "publish", BotID: testBot, Source: q.Source}
		}
		if p, e := c.Release(q); e != nil || p["ready_to_submit"] != true {
			t.Fatal(p, e)
		}
		q.Apply = testAccount
		result, e := c.Release(q)
		if e != nil || result["status"] != "verified" || result["source_verified"] != true || result["settings_verified"] != true || result["runtime"] != "unknown" {
			t.Fatal(result, e)
		}
		if _, e = c.Release(q); e == nil {
			t.Fatal("replayed approval")
		}
	}
	if len(s.posts) != 2 || !s.simple || !s.persistent || s.public {
		t.Fatal(s.posts)
	}
}
func TestLostRelease(t *testing.T) {
	s, c := fakeBots(t)
	q := newBot(t)
	s.lost["/mybots/create"] = true
	if _, e := c.Release(q); e != nil {
		t.Fatal(e)
	}
	q.Apply = testAccount
	_, e := c.Release(q)
	if ErrorCode(e) != "WRITE_UNKNOWN" {
		t.Fatal(e)
	}
	if _, e = c.Release(q); ErrorCode(e) != "PENDING_OPERATION" {
		t.Fatal(e)
	}
	pending, e := c.Pending()
	if e != nil {
		t.Fatal(e)
	}
	entry := pending["operations"].([]Object)[0]
	if entry["action"] != "create" || !operationID.MatchString(entry.String("operation_id")) {
		t.Fatal(entry)
	}
	os.Remove(q.Source)
	q.Reconcile = true
	q.Apply = ""
	result, e := c.Release(q)
	if e != nil || result["reconciled"] != true || len(s.posts) != 1 {
		t.Fatal(result, e)
	}
	pending, e = c.Pending()
	if e != nil || len(pending["operations"].([]Object)) != 0 {
		t.Fatal(pending, e)
	}
}
func TestRepair(t *testing.T) {
	for _, public := range []bool{false, true} {
		s, c := fakeBots(t)
		q := newBot(t)
		q.Public = public
		s.ignoreCreate = true
		if public {
			s.public = true
		}
		if _, e := c.Release(q); e != nil {
			t.Fatal(e)
		}
		q.Apply = testAccount
		_, e := c.Release(q)
		if ErrorCode(e) != "SETTINGS_MISMATCH" || Report(e)["repairable"] != true {
			t.Fatal(Report(e))
		}
		repair := BotRequest{Action: "repair", OperationID: Report(e).String("operation_id")}
		v, e := c.Release(repair)
		if e != nil || v["confirmation_required"] != public || v["action"] != "repair" {
			t.Fatal(v, e)
		}
		repair.Apply = testAccount
		if public {
			if _, e = c.Release(repair); ErrorCode(e) != "CONFIRMATION_REQUIRED" {
				t.Fatal(e)
			}
			repair.Confirmation = v.String("confirmation")
		}
		result, e := c.Release(repair)
		if e != nil || result["repaired"] != true || !s.simple || !s.persistent || len(s.posts) != 2 {
			t.Fatal(result, e, s.posts)
		}
	}
}
func TestReleaseConflict(t *testing.T) {
	for _, kind := range []string{"owner", "source", "visibility", "version", "receipt", "rejected", "wrong-task", "changed-source", "unknown"} {
		t.Run(kind, func(t *testing.T) {
			s, c := fakeBots(t)
			q := newBot(t)
			if _, e := c.Release(q); e != nil {
				t.Fatal(e)
			}
			q.Apply = testAccount
			switch kind {
			case "rejected":
				s.replies["/mybots/create"] = `{"success":false,"reason":"private-fixture-data"}`
			case "receipt":
				s.replies["/mybots/create"] = `{"success":true,"bot_id":"bad"}`
			case "wrong-task":
				t.Setenv("BOTZONE_TASK_ID", "other")
			case "changed-source":
				os.WriteFile(q.Source, []byte("changed"), 0600)
			case "unknown":
				dir, _ := c.accountDirectory("bot", testAccount)
				os.WriteFile(filepath.Join(dir, "unknown.json"), []byte("unknown"), 0600)
			default:
				s.lost["/mybots/create"] = true
				if _, e := c.Release(q); ErrorCode(e) != "WRITE_UNKNOWN" {
					t.Fatal(e)
				}
				q.Apply = ""
				q.Reconcile = true
				switch kind {
				case "source":
					s.source = []byte("wrong")
				case "visibility":
					s.public = true
				case "owner":
					s.author = testOther
				case "version":
					s.versions = append(s.versions, testOther)
				}
			}
			_, e := c.Release(q)
			if e == nil || strings.Contains(e.Error(), "private-fixture-data") {
				t.Fatal(kind, e)
			}
			if kind == "visibility" && ErrorCode(e) != "VISIBILITY_CONFLICT" {
				t.Fatal(e)
			}
			if kind == "source" && ErrorCode(e) != "SOURCE_MISMATCH" {
				t.Fatal(e)
			}
			if kind == "rejected" && ErrorCode(e) != "REJECTED" {
				t.Fatal(e)
			}
			if len(s.posts) > 1 || (kind == "wrong-task" || kind == "unknown" || kind == "changed-source") && len(s.posts) > 0 {
				t.Fatal(s.posts)
			}
		})
	}
}
func TestPublicGuard(t *testing.T) {
	s, c := fakeBots(t)
	s.public = true
	s.versions = []string{testVersion}
	q := BotRequest{Action: "publish", BotID: testBot, Source: newBot(t).Source}
	plan, e := c.Release(q)
	if e != nil || plan["ready_to_submit"] != false {
		t.Fatal(plan, e)
	}
	q.Apply = testAccount
	if _, e = c.Release(q); e == nil || len(s.posts) != 0 {
		t.Fatal(e)
	}
}
