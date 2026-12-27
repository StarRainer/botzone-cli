package botzone

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"
)

func TestOriginalSwitchCases(t *testing.T) {
	data, e := os.ReadFile("testdata/bot_switches.json")
	var cases struct{ Cases map[string]map[string]string }
	if e != nil || json.Unmarshal(data, &cases) != nil || len(cases.Cases) != 8 {
		t.Fatal(e)
	}
	for bits, want := range cases.Cases {
		fields, e := switchFields(Object{"simple_io": bits[0] == '1', "persistent": bits[1] == '1', "open_source": bits[2] == '1'})
		if e != nil || len(fields) != len(want) {
			t.Fatal(bits, fields, e)
		}
		for k, v := range want {
			if fields.Get(k) != v {
				t.Fatal(bits, fields)
			}
		}
	}
}

// Simulate an old ranked Bot, a replacement with ignored runtime settings,
// and lost responses to both repair and ranking. Every step reads disk state.
func TestPrivateReplacement(t *testing.T) {
	s, c := rankSite(t)
	s.id = testOther
	s.ranked = true
	s.versions = nil
	for i := range 11 {
		s.versions = append(s.versions, fmt.Sprintf("%024x", i))
	}
	q := newBot(t)
	check, e := c.CheckBot(q)
	if e != nil || check["only_name_conflict"] != true {
		t.Fatal(check, e)
	}
	backup, e := c.Export(s.id, t.TempDir(), []string{"all"}, true)
	if e != nil {
		t.Fatal(e)
	}
	files := backup["files"].([]Object)
	if len(files) != 11 {
		t.Fatal(len(files))
	}
	for i, f := range files {
		data, e := os.ReadFile(f.String("path"))
		if e != nil || digest(data) != f["sha256"] || f["version_id"] != s.versions[i] {
			t.Fatal(i, e)
		}
	}
	del := BotRequest{Action: "delete", BotID: s.id}
	plan, e := c.ChangeBot(del)
	if e != nil || !same(plan["version_ids"], s.versions) {
		t.Fatal(plan, e)
	}
	del.Apply = testAccount
	del.Confirmation = plan.String("confirmation")
	if v, e := c.ChangeBot(del); e != nil || v["deleted"] != true {
		t.Fatal(e, v)
	}
	check, e = c.CheckBot(q)
	if e != nil || check["ready_to_create"] != true {
		t.Fatal(check, e)
	}
	s.ignoreCreate = true
	if _, e = c.Release(q); e != nil {
		t.Fatal(e)
	}
	q.Apply = testAccount
	if _, e = c.Release(q); ErrorCode(e) != "SETTINGS_MISMATCH" {
		t.Fatal(e)
	}
	join := LadderRequest{Action: "join", BotID: testBot}
	if _, e = c.Membership(join); ErrorCode(e) != "PENDING_OPERATION" {
		t.Fatal(e)
	}
	out, e := c.Pending()
	if e != nil {
		t.Fatal(e)
	}
	op := out["operations"].([]Object)[0].String("operation_id")
	repair := BotRequest{Action: "repair", OperationID: op}
	if _, e = c.Release(repair); e != nil {
		t.Fatal(e)
	}
	repair.Apply = testAccount
	s.lost["/mybots/modify"] = true
	if _, e = c.Release(repair); ErrorCode(e) != "WRITE_UNKNOWN" {
		t.Fatal(e)
	}
	repair.WriteOptions = WriteOptions{Reconcile: true}
	receipt, e := c.Release(repair)
	if e != nil || receipt["repair_status"] != "verified" || receipt["source_verified"] != true || receipt["settings_verified"] != true {
		t.Fatal(receipt, e)
	}
	p, e := c.Membership(join)
	if e != nil {
		t.Fatal(e)
	}
	for _, k := range []string{"account_id", "bot_id", "game_id", "version_id"} {
		if p[k] != receipt[k] {
			t.Fatal(k, p, receipt)
		}
	}
	join.Apply = testAccount
	join.AcceptScoreReset = true
	s.lost["/mybots/rankbot"] = true
	if _, e = c.Membership(join); ErrorCode(e) != "WRITE_UNKNOWN" {
		t.Fatal(e)
	}
	join.Apply = ""
	join.AcceptScoreReset = false
	join.Reconcile = true
	if final, e := c.Membership(join); e != nil || final["latest_on_ladder"] != true {
		t.Fatal(final, e)
	}
	out, e = c.Pending()
	if e != nil || len(out["operations"].([]Object)) != 0 || !slices.Equal(s.posts, []string{"/mybots/delete", "/mybots/create", "/mybots/modify", "/mybots/rankbot"}) {
		t.Fatal(out, e, s.posts)
	}
}
