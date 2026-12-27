package botzone

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPythonKeys(t *testing.T) {
	if got := fingerprint(journalFormat, "profile", Object{"test": "张工 <tag>", "v": false}); got != "f3f0d01cf6191502d8d696f8fc7295518eeac6cd037b164d473ed4705cf2139f" {
		t.Fatal(got)
	}
	if got := creationKey(" 中文", "Test "); got != "c-8d882bcb15422e145c8fc37cb95f6a9b" {
		t.Fatal(got)
	}
	if legacyJSON([]string{"a\nb", "🙂"}) != `["a\nb", "\ud83d\ude42"]` {
		t.Fatal("incompatible escaping")
	}
}
func TestStateProtection(t *testing.T) {
	c := offline(t, nil)
	dir, e := c.accountDirectory("bot", testAccount)
	if e != nil {
		t.Fatal(e)
	}
	lock, e := exclusive(dir)
	if e != nil {
		t.Fatal(e)
	}
	if peer, e := exclusive(dir); e == nil {
		peer.Close()
		t.Fatal("concurrent lock")
	}
	lock.Close()
	p := filepath.Join(dir, testBot+".json")
	if _, e = savePending(p, Object{"account_id": testAccount}, nil); e != nil {
		t.Fatal(e)
	}
	if st, e := loadState(p, testAccount, true); e != nil || !truth(st["pending"]) {
		t.Fatal(st, e)
	}
	if _, e := loadState(p, testOther, true); ErrorCode(e) != "INVALID_PENDING" {
		t.Fatal(e)
	}
	if e := os.WriteFile(p, []byte("unknown"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := loadState(p, testAccount, true); ErrorCode(e) != "INVALID_PENDING" {
		t.Fatal(e)
	}
	if original, _ := os.ReadFile(p); string(original) != "unknown" {
		t.Fatal("lost pending record")
	}
}
func TestPreview(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.json")
	plan := Object{"confirmation": "code", "confirmation_required": true, "target": 1}
	open := func(task string) *preview {
		t.Helper()
		t.Setenv("BOTZONE_TASK_ID", task)
		slot, e := newPreview(path, testAccount, "edit", testBot)
		if e != nil {
			t.Fatal(e)
		}
		return slot
	}
	save := func(task string) {
		s := open(task)
		if e := s.begin(false); e != nil {
			t.Fatal(e)
		}
		if e := s.save(plan, nil); e != nil {
			t.Fatal(e)
		}
	}
	save("one")
	if _, e := open("two").take("code"); ErrorCode(e) != "PREVIEW_REQUIRED" {
		t.Fatal(e)
	}
	save("two")
	if _, e := open("one").take("wrong"); ErrorCode(e) != "CONFIRMATION_REQUIRED" {
		t.Fatal(e)
	}
	if v, e := open("one").take("code"); e != nil || !v.Equal(plan) {
		t.Fatal(v, e)
	}
	if _, e := open("one").take("code"); e == nil {
		t.Fatal("reused approval")
	}
	s := open("two")
	if e := s.begin(false); e != nil {
		t.Fatal(e)
	}
	if e := s.save(Object{"target": 2}, nil); ErrorCode(e) != "PREVIEW_CONFLICT" {
		t.Fatal(e)
	}
	save("one")
	slot := open("one")
	slot.rows[0]["expires"] = unixTime() - 1
	if _, e := slot.take("code"); ErrorCode(e) != "PREVIEW_REQUIRED" {
		t.Fatal(e)
	}
	if e := open("one").check(Object{"target": 2}, WriteOptions{Apply: testAccount, Confirmation: "code"}, nil); ErrorCode(e) != "PREVIEW_MISMATCH" {
		t.Fatal(e)
	}
}
func TestUnconfirmedValidation(t *testing.T) {
	err := Invalid("Unable to parse the verification response.")
	if Report(err)["error_code"] != "VALIDATION_FAILED" || ErrorInfo(err)["error_code"] != "WRITE_UNKNOWN" {
		t.Fatal(Report(err), ErrorInfo(err))
	}
}

func TestFormResponses(t *testing.T) {
	for _, s := range []string{`{"success":true}`, `<html><body><pre>{&quot;success&quot;:true}</pre></body></html>`} {
		if _, e := formResult([]byte(s)); e != nil {
			t.Fatal(e)
		}
	}
	for _, s := range []string{`{"success":1}`, `<pre>{"success":true}</pre>extra`, "not-json"} {
		if _, e := formResult([]byte(s)); ErrorCode(e) != "WRITE_UNKNOWN" {
			t.Fatal(e)
		}
	}
	if _, e := formResult([]byte(`{"success":false,"message":"secret"}`)); ErrorCode(e) != "REJECTED" || strings.Contains(e.Error(), "secret") {
		t.Fatal(e)
	}
	for _, s := range []string{"", ".", "..", "/a", "a\nb", "a\\b", "a\"b"} {
		if _, _, e := fileForm(nil, "file", s, nil, ""); e == nil {
			t.Fatal(s)
		}
	}
}
