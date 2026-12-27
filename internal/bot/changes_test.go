package bot

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/StarRainer/botzone-cli/internal/bot/query"
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// TestChangeSettings checks that previews send no writes, sensitive changes need a
// confirmation code and applying an unchanged setting sends no second request.
func TestChangeSettings(t *testing.T) {
	values := map[string]string{
		"description": "old <new>",
		"persistent":  "on",
		"protocol":    "simple",
		"visibility":  "public",
	}
	for _, field := range []string{"description", "visibility", "protocol", "persistent", "delete"} {
		t.Run(field, func(t *testing.T) {
			s, c := testsite.Bots(t)
			s.Versions = []string{testsite.Version}
			q := Request{Action: "edit", BotID: testsite.Bot, Field: field, Value: values[field]}
			if field == "delete" {
				q.Action = "delete"
				q.Field = ""
			}
			plan, e := Change(c, q)
			if e != nil || len(s.Posts) > 0 || plan["version_count"] != 1 {
				t.Fatal(plan, e)
			}
			q.ApplyAccountID = testsite.Account
			if field == "delete" || field == "visibility" {
				if _, e = Change(c, q); bz.ErrorCode(e) != "CONFIRMATION_REQUIRED" {
					t.Fatal(e)
				}
				q.Confirmation = plan.String("confirmation")
			}
			out, e := Change(c, q)
			if e != nil || len(s.Posts) != 1 || out["changed"] != true {
				t.Fatal(out, e)
			}
			if field != "delete" {
				q.ApplyAccountID = ""
				q.Confirmation = ""
				if plan, e = Change(c, q); e != nil || plan["change_required"] != false {
					t.Fatal(plan, e)
				}
				q.ApplyAccountID = testsite.Account
				if out, e = Change(c, q); e != nil || out["changed"] != false || len(s.Posts) != 1 {
					t.Fatal(out, e)
				}
			}
		})
	}
}

// TestBotChangeRecovery simulates a lost edit or deletion response and verifies that
// reconciliation finishes with just one submission.
func TestBotChangeRecovery(t *testing.T) {
	for _, action := range []string{"edit", "delete"} {
		s, c := testsite.Bots(t)
		s.Versions = []string{testsite.Version}
		q := Request{Action: action, BotID: testsite.Bot}
		if action == "edit" {
			q.Field = "description"
			q.Value = "-test"
		}
		s.Lost["/mybots/modify"] = true
		s.Lost["/mybots/delete"] = true
		p, e := Change(c, q)
		if e != nil {
			t.Fatal(e)
		}
		q.ApplyAccountID = testsite.Account
		q.Confirmation = p.String("confirmation")
		if _, e = Change(c, q); bz.ErrorCode(e) != "WRITE_UNKNOWN" {
			t.Fatal(e)
		}
		if _, e = Change(c, q); bz.ErrorCode(e) != "PENDING_OPERATION" {
			t.Fatal(e)
		}
		q.ApplyAccountID = ""
		q.Confirmation = ""
		q.Reconcile = true
		out, e := Change(c, q)
		if e != nil || out["reconciled"] != true || len(s.Posts) != 1 {
			t.Fatal(out, e)
		}
	}
}

// TestBotChangeGuards checks that a stale preview, ambiguous ownership or incomplete
// form controls prevent a write.
func TestBotChangeGuards(t *testing.T) {
	for _, kind := range []string{
		"missing-control", "stale", "version", "public", "owner", "pending", "disabled",
		"ambiguous", "inactive", "split-edit", "split-create", "nested", "unclosed",
	} {
		s, c := testsite.Bots(t)
		s.Versions = []string{testsite.Version}
		s.Public = true
		q := Request{Action: "edit", BotID: testsite.Bot, Field: "description", Value: "changed"}
		if kind == "missing-control" {
			q.Action = "delete"
			q.Field = ""
		}
		p, e := Change(c, q)
		if e != nil || p["confirmation_required"] != true {
			t.Fatal(p, e)
		}
		q.ApplyAccountID = testsite.Account
		q.Confirmation = p.String("confirmation")
		switch kind {
		case "missing-control":
			s.ModifyHTML = func(src string) string { return strings.ReplaceAll(src, "btnRemoveBot", "bad") }
		case "stale":
			s.Desc = "modified"
		case "version":
			s.Versions = []string{testsite.Other}
		case "public":
			q.Confirmation = ""
		case "owner":
			s.Author = testsite.Other
		case "pending":
			dir, _ := c.AccountDirectory("ladder", testsite.Account)
			os.WriteFile(filepath.Join(dir, "switch.json"), []byte("bad"), 0600)
		case "disabled":
			s.ModifyHTML = func(src string) string { return strings.ReplaceAll(src, `name="botid"`, `disabled name="botid"`) }
		case "ambiguous":
			s.ModifyHTML = func(src string) string { return src + src }
		case "split-edit":
			s.ModifyHTML = func(src string) string {
				const id = `<input name="botid">`
				return strings.Replace(src, id, id+`</form><form id="frmModifyBot">`, 1)
			}
		case "split-create":
			s.ModifyHTML = func(src string) string {
				return strings.Replace(src, "</select>", `</select></form><form id="frmCreateBot">`, 1)
			}
		case "nested":
			s.ModifyHTML = func(src string) string { return "<form>" + src + "</form>" }
		case "unclosed":
			s.ModifyHTML = func(src string) string { return strings.TrimSuffix(src, "</form>") }
		case "inactive":
			s.ModifyHTML = func(src string) string { return strings.ReplaceAll(src, `id="frmModifyBot"`, `id="bad"`) }
		}
		if _, e = Change(c, q); e == nil || len(s.Posts) > 0 {
			t.Fatal(kind, e, s.Posts)
		}
	}
}

// TestSnapshotHistory pins the serialized version pairs used by older previews.
func TestSnapshotHistory(t *testing.T) {
	disabled := false
	history := query.VersionHistory{{ID: testsite.Other}, {ID: testsite.Version, Disabled: &disabled}}
	ids, digest := snapshotHistory(history)
	const legacy = `[["` + testsite.Other + `", null], ["` + testsite.Version + `", false]]`
	if !slices.Equal(ids, []string{testsite.Other, testsite.Version}) || digest != fileio.Digest([]byte(legacy)) {
		t.Fatal("snapshot must preserve the version order, unknown flags and legacy encoding", ids, digest)
	}
}

// TestReconcileConflictingReceipt keeps a conflicting target pending even after
// repeated reconciliation, without issuing another write.
func TestReconcileConflictingReceipt(t *testing.T) {
	site, client := testsite.Bots(t)
	site.Versions = []string{testsite.Version}
	site.Replies["/mybots/modify"] = testsite.Encode(bz.Object{"success": true, "botid": testsite.Other})
	req := Request{Action: "edit", BotID: testsite.Bot, Field: "description", Value: "another description"}
	if _, err := Change(client, req); err != nil {
		t.Fatal(err)
	}
	req.ApplyAccountID = testsite.Account
	for _, phase := range []string{"submit", "verify", "verify"} {
		_, err := Change(client, req)
		if bz.ErrorCode(err) != "TARGET_CONFLICT" || len(site.Posts) != 1 {
			t.Fatalf("%s: expected one submission and a target conflict, got %v %v", phase, site.Posts, err)
		}
		pending, err := Pending(client)
		if err != nil {
			t.Fatal(err)
		}
		rows := pending.Objects("operations")
		if len(rows) != 1 || rows[0]["status"] != "conflict" || rows[0]["phase"] != phase {
			t.Fatalf("%s: missing receipt conflict: %v", phase, rows)
		}
		req.ApplyAccountID = ""
		req.Reconcile = true
	}
}
