package ladder

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	botapi "github.com/StarRainer/botzone-cli/internal/bot"
	"github.com/StarRainer/botzone-cli/internal/bot/query"
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// TestOriginalSwitchCases checks all eight combinations of protocol, process mode and
// visibility against the original form field fixtures.
func TestOriginalSwitchCases(t *testing.T) {
	data, e := os.ReadFile("testdata/bot_switches.json")
	var cases struct{ Cases map[string]map[string]string }
	if e != nil || json.Unmarshal(data, &cases) != nil || len(cases.Cases) != 8 {
		t.Fatal(e)
	}
	for bits, want := range cases.Cases {
		fields, e := bz.SwitchFields(bz.Object{
			"simple_io":   bits[0] == '1',
			"persistent":  bits[1] == '1',
			"open_source": bits[2] == '1',
		})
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

// TestPrivateReplacement replaces an old ranked Bot with a private Bot whose runtime
// settings were ignored. Each step reloads the saved records to recover from lost
// repair and ranking responses.
func TestPrivateReplacement(t *testing.T) {
	s, c := testsite.RankSite(t)
	s.ID = testsite.Other
	s.Ranked = true
	s.Versions = nil
	for i := range 11 {
		s.Versions = append(s.Versions, fmt.Sprintf("%024x", i))
	}
	q := newBot(t)
	check, e := botapi.Check(c, q)
	if e != nil || check["only_name_conflict"] != true {
		t.Fatal(check, e)
	}
	backup, e := query.Export(c, s.ID, t.TempDir(), []string{"all"}, true)
	if e != nil {
		t.Fatal(e)
	}
	files := backup["files"].([]bz.Object)
	if len(files) != 11 {
		t.Fatal(len(files))
	}
	for i, f := range files {
		data, e := os.ReadFile(f.String("path"))
		if e != nil || fileio.Digest(data) != f["sha256"] || f["version_id"] != s.Versions[i] {
			t.Fatal(i, e)
		}
	}
	del := botapi.Request{Action: "delete", BotID: s.ID}
	plan, e := botapi.Change(c, del)
	if e != nil || !bz.Same(plan["version_ids"], s.Versions) {
		t.Fatal(plan, e)
	}
	del.ApplyAccountID = testsite.Account
	del.Confirmation = plan.String("confirmation")
	if v, e := botapi.Change(c, del); e != nil || v["deleted"] != true {
		t.Fatal(e, v)
	}
	check, e = botapi.Check(c, q)
	if e != nil || check["ready_to_create"] != true {
		t.Fatal(check, e)
	}
	s.IgnoreCreate = true
	if _, e = botapi.Release(c, q); e != nil {
		t.Fatal(e)
	}
	q.ApplyAccountID = testsite.Account
	if _, e = botapi.Release(c, q); bz.ErrorCode(e) != "SETTINGS_MISMATCH" {
		t.Fatal(e)
	}
	join := Request{Action: "join", BotID: testsite.Bot}
	if _, e = Membership(c, join); bz.ErrorCode(e) != "PENDING_OPERATION" {
		t.Fatal(e)
	}
	out, e := botapi.Pending(c)
	if e != nil {
		t.Fatal(e)
	}
	op := out["operations"].([]bz.Object)[0].String("operation_id")
	repair := botapi.Request{Action: "repair", OperationID: op}
	if _, e = botapi.Release(c, repair); e != nil {
		t.Fatal(e)
	}
	repair.ApplyAccountID = testsite.Account
	s.Lost["/mybots/modify"] = true
	if _, e = botapi.Release(c, repair); bz.ErrorCode(e) != "WRITE_UNKNOWN" {
		t.Fatal(e)
	}
	repair.WriteOptions = opstate.WriteOptions{Reconcile: true}
	receipt, e := botapi.Release(c, repair)
	if e != nil || receipt["repair_status"] != "verified" ||
		receipt["source_verified"] != true || receipt["settings_verified"] != true {
		t.Fatal(receipt, e)
	}
	p, e := Membership(c, join)
	if e != nil {
		t.Fatal(e)
	}
	for _, k := range []string{"account_id", "bot_id", "game_id", "version_id"} {
		if p[k] != receipt[k] {
			t.Fatal(k, p, receipt)
		}
	}
	join.ApplyAccountID = testsite.Account
	join.AcceptScoreReset = true
	s.Lost["/mybots/rankbot"] = true
	if _, e = Membership(c, join); bz.ErrorCode(e) != "WRITE_UNKNOWN" {
		t.Fatal(e)
	}
	join.ApplyAccountID = ""
	join.AcceptScoreReset = false
	join.Reconcile = true
	if final, e := Membership(c, join); e != nil || final["latest_on_ladder"] != true {
		t.Fatal(final, e)
	}
	out, e = botapi.Pending(c)
	expectedPosts := []string{"/mybots/delete", "/mybots/create", "/mybots/modify", "/mybots/rankbot"}
	if e != nil || len(out["operations"].([]bz.Object)) != 0 || !slices.Equal(s.Posts, expectedPosts) {
		t.Fatal(out, e, s.Posts)
	}
}

// newBot prepares a private replacement with simple I/O and persistent mode enabled
// so the test can detect ignored switches.
func newBot(t *testing.T) botapi.Request {
	path := filepath.Join(t.TempDir(), "submission.rs")
	if e := os.WriteFile(path, []byte("fn main() {}\n"), 0600); e != nil {
		t.Fatal(e)
	}
	return botapi.Request{
		Action: "create", Game: "Amazons", Name: "Demo",
		Language: "rs", Protocol: "simple", Persistent: true, Source: path,
	}
}
