package state

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

func TestPythonKeys(t *testing.T) {
	if got := fingerprint(JournalFormat, "profile", bz.Object{"test": "张工 <tag>", "v": false}); got != "f3f0d01cf6191502d8d696f8fc7295518eeac6cd037b164d473ed4705cf2139f" {
		t.Fatal(got)
	}
	if got := CreationKey(" 中文", "Test "); got != "c-8d882bcb15422e145c8fc37cb95f6a9b" {
		t.Fatal(got)
	}
	if LegacyJSON([]string{"a\nb", "🙂"}) != `["a\nb", "\ud83d\ude42"]` {
		t.Fatal("incompatible escaping")
	}
}

func TestStateProtection(t *testing.T) {
	c := testsite.Offline(t, nil)
	dir, e := c.AccountDirectory("bot", testsite.Account)
	if e != nil {
		t.Fatal(e)
	}
	lock, e := Exclusive(dir)
	if e != nil {
		t.Fatal(e)
	}
	if peer, e := Exclusive(dir); e == nil {
		peer.Close()
		t.Fatal("concurrent lock")
	}
	lock.Close()
	p := filepath.Join(dir, testsite.Bot+".json")
	if _, e = SavePending(p, bz.Object{"account_id": testsite.Account}, nil); e != nil {
		t.Fatal(e)
	}
	if st, e := LoadState(p, testsite.Account, true); e != nil || !bz.Truth(st["pending"]) {
		t.Fatal(st, e)
	}
	if _, e := LoadState(p, testsite.Other, true); bz.ErrorCode(e) != "INVALID_PENDING" {
		t.Fatal(e)
	}
	if e := os.WriteFile(p, []byte("unknown"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := LoadState(p, testsite.Account, true); bz.ErrorCode(e) != "INVALID_PENDING" {
		t.Fatal(e)
	}
	if original, _ := os.ReadFile(p); string(original) != "unknown" {
		t.Fatal("lost pending record")
	}
}

func TestPreview(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.json")
	plan := bz.Object{"confirmation": "code", "confirmation_required": true, "target": 1}
	open := func(task string) *Preview {
		t.Helper()
		t.Setenv("BOTZONE_TASK_ID", task)
		slot, e := NewPreview(path, testsite.Account, "edit", testsite.Bot)
		if e != nil {
			t.Fatal(e)
		}
		return slot
	}
	save := func(task string) {
		s := open(task)
		if e := s.Begin(false); e != nil {
			t.Fatal(e)
		}
		if e := s.Save(plan, nil); e != nil {
			t.Fatal(e)
		}
	}
	save("one")
	if _, e := open("two").Take("code"); bz.ErrorCode(e) != "PREVIEW_REQUIRED" {
		t.Fatal(e)
	}
	save("two")
	if _, e := open("one").Take("wrong"); bz.ErrorCode(e) != "CONFIRMATION_REQUIRED" {
		t.Fatal(e)
	}
	if v, e := open("one").Take("code"); e != nil || !v.Equal(plan) {
		t.Fatal(v, e)
	}
	if _, e := open("one").Take("code"); e == nil {
		t.Fatal("reused approval")
	}
	s := open("two")
	if e := s.Begin(false); e != nil {
		t.Fatal(e)
	}
	if e := s.Save(bz.Object{"target": 2}, nil); bz.ErrorCode(e) != "PREVIEW_CONFLICT" {
		t.Fatal(e)
	}
	save("one")
	slot := open("one")
	slot.rows[0]["expires"] = UnixTime() - 1
	if _, e := slot.Take("code"); bz.ErrorCode(e) != "PREVIEW_REQUIRED" {
		t.Fatal(e)
	}
	if e := open("one").Check(bz.Object{"target": 2}, WriteOptions{Apply: testsite.Account, Confirmation: "code"}, nil); bz.ErrorCode(e) != "PREVIEW_MISMATCH" {
		t.Fatal(e)
	}
}

func TestUnconfirmedValidation(t *testing.T) {
	err := bz.Invalid("Unable to parse the verification response.")
	if bz.Report(err)["error_code"] != "VALIDATION_FAILED" || bz.ErrorInfo(err)["error_code"] != "WRITE_UNKNOWN" {
		t.Fatal(bz.Report(err), bz.ErrorInfo(err))
	}
}

func TestFormResponses(t *testing.T) {
	for _, s := range []string{`{"success":true}`, `<html><body><pre>{&quot;success&quot;:true}</pre></body></html>`} {
		if _, e := bz.FormResult([]byte(s)); e != nil {
			t.Fatal(e)
		}
	}
	for _, s := range []string{`{"success":1}`, `<pre>{"success":true}</pre>extra`, "not-json"} {
		if _, e := bz.FormResult([]byte(s)); bz.ErrorCode(e) != "WRITE_UNKNOWN" {
			t.Fatal(e)
		}
	}
	if _, e := bz.FormResult([]byte(`{"success":false,"message":"secret"}`)); bz.ErrorCode(e) != "REJECTED" || strings.Contains(e.Error(), "secret") {
		t.Fatal(e)
	}
	for _, s := range []string{"", ".", "..", "/a", "a\nb", "a\\b", "a\"b"} {
		if _, _, e := bz.FileForm(nil, "file", s, nil, ""); e == nil {
			t.Fatal(s)
		}
	}
}
