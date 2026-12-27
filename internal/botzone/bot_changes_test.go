package botzone

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChangeSettings(t *testing.T) {
	for _, field := range []string{"description", "visibility", "protocol", "persistent", "delete"} {
		t.Run(field, func(t *testing.T) {
			s, c := fakeBots(t)
			s.versions = []string{testVersion}
			q := BotRequest{Action: "edit", BotID: testBot, Field: field, Value: map[string]string{"description": "old <new>", "persistent": "on", "protocol": "simple", "visibility": "public"}[field]}
			if field == "delete" {
				q.Action = "delete"
				q.Field = ""
			}
			plan, e := c.ChangeBot(q)
			if e != nil || len(s.posts) > 0 || plan["version_count"] != 1 {
				t.Fatal(plan, e)
			}
			q.Apply = testAccount
			if field == "delete" || field == "visibility" {
				if _, e = c.ChangeBot(q); ErrorCode(e) != "CONFIRMATION_REQUIRED" {
					t.Fatal(e)
				}
				q.Confirmation = plan.String("confirmation")
			}
			out, e := c.ChangeBot(q)
			if e != nil || len(s.posts) != 1 || out["changed"] != true {
				t.Fatal(out, e)
			}
			if field != "delete" {
				q.Apply = ""
				q.Confirmation = ""
				if plan, e = c.ChangeBot(q); e != nil || plan["change_required"] != false {
					t.Fatal(plan, e)
				}
				q.Apply = testAccount
				if out, e = c.ChangeBot(q); e != nil || out["changed"] != false || len(s.posts) != 1 {
					t.Fatal(out, e)
				}
			}
		})
	}
}
func TestBotChangeRecovery(t *testing.T) {
	for _, action := range []string{"edit", "delete"} {
		s, c := fakeBots(t)
		s.versions = []string{testVersion}
		q := BotRequest{Action: action, BotID: testBot}
		if action == "edit" {
			q.Field = "description"
			q.Value = "-test"
		}
		s.lost["/mybots/modify"] = true
		s.lost["/mybots/delete"] = true
		p, e := c.ChangeBot(q)
		if e != nil {
			t.Fatal(e)
		}
		q.Apply = testAccount
		q.Confirmation = p.String("confirmation")
		if _, e = c.ChangeBot(q); ErrorCode(e) != "WRITE_UNKNOWN" {
			t.Fatal(e)
		}
		if _, e = c.ChangeBot(q); ErrorCode(e) != "PENDING_OPERATION" {
			t.Fatal(e)
		}
		q.Apply = ""
		q.Confirmation = ""
		q.Reconcile = true
		out, e := c.ChangeBot(q)
		if e != nil || out["reconciled"] != true || len(s.posts) != 1 {
			t.Fatal(out, e)
		}
	}
}
func TestBotChangeGuards(t *testing.T) {
	for _, kind := range []string{"missing-control", "stale", "version", "public", "owner", "pending", "disabled", "ambiguous", "inactive"} {
		s, c := fakeBots(t)
		s.versions = []string{testVersion}
		s.public = true
		q := BotRequest{Action: "edit", BotID: testBot, Field: "description", Value: "changed"}
		if kind == "missing-control" {
			q.Action = "delete"
			q.Field = ""
		}
		p, e := c.ChangeBot(q)
		if e != nil || p["confirmation_required"] != true {
			t.Fatal(p, e)
		}
		q.Apply = testAccount
		q.Confirmation = p.String("confirmation")
		switch kind {
		case "missing-control":
			s.modifyHTML = func(src string) string { return strings.ReplaceAll(src, "btnRemoveBot", "bad") }
		case "stale":
			s.desc = "modified"
		case "version":
			s.versions = []string{testOther}
		case "public":
			q.Confirmation = ""
		case "owner":
			s.author = testOther
		case "pending":
			dir, _ := c.accountDirectory("ladder", testAccount)
			os.WriteFile(filepath.Join(dir, "switch.json"), []byte("bad"), 0600)
		case "disabled":
			s.modifyHTML = func(src string) string { return strings.ReplaceAll(src, `name="botid"`, `disabled name="botid"`) }
		case "ambiguous":
			s.modifyHTML = func(src string) string { return src + src }
		case "inactive":
			s.modifyHTML = func(src string) string { return strings.ReplaceAll(src, `id="frmModifyBot"`, `id="bad"`) }
		}
		if _, e = c.ChangeBot(q); e == nil || len(s.posts) > 0 {
			t.Fatal(kind, e, s.posts)
		}
	}
}
