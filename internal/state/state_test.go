package state

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// TestPythonKeys checks fingerprints, creation keys and Unicode escapes against the
// original Python representation.
func TestPythonKeys(t *testing.T) {
	got := fingerprint(JournalFormat, "profile", bz.Object{"test": "张工 <tag>", "v": false})
	if got != "f3f0d01cf6191502d8d696f8fc7295518eeac6cd037b164d473ed4705cf2139f" {
		t.Fatal(got)
	}
	if got := CreationKey(" 中文", "Test "); got != "c-8d882bcb15422e145c8fc37cb95f6a9b" {
		t.Fatal(got)
	}
	if LegacyJSON([]string{"a\nb", "🙂"}) != `["a\nb", "\ud83d\ude42"]` {
		t.Fatal("incompatible escaping")
	}
}

// TestStateProtection checks exclusive access, account isolation and preservation of
// unrecognized pending records.
func TestStateProtection(t *testing.T) {
	client := testsite.Offline(t, nil)
	dir, err := client.AccountDirectory("bot", testsite.Account)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := Exclusive(dir)
	if err != nil {
		t.Fatal(err)
	}
	if peer, err := Exclusive(dir); err == nil {
		peer.Close()
		t.Fatal("concurrent lock")
	}
	lock.Close()
	path := filepath.Join(dir, testsite.Bot+".json")
	if _, err = SavePending(path, bz.Object{"account_id": testsite.Account}, nil); err != nil {
		t.Fatal(err)
	}
	if record, err := LoadState(path, testsite.Account, true); err != nil || !bz.Truth(record["pending"]) {
		t.Fatal(record, err)
	}
	if _, err := LoadState(path, testsite.Other, true); bz.ErrorCode(err) != "INVALID_PENDING" {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("unknown"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadState(path, testsite.Account, true); bz.ErrorCode(err) != "INVALID_PENDING" {
		t.Fatal(err)
	}
	if original, _ := os.ReadFile(path); string(original) != "unknown" {
		t.Fatal("lost pending record")
	}
}

// TestPreview checks task isolation, confirmation codes, single use, expiry and
// rejection of changed plans.
func TestPreview(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.json")
	plan := bz.Object{"confirmation": "code", "confirmation_required": true, "target": 1}
	open := func(task string) *Preview {
		t.Helper()
		t.Setenv("BOTZONE_TASK_ID", task)
		slot, err := NewPreview(path, testsite.Account, "edit", testsite.Bot)
		if err != nil {
			t.Fatal(err)
		}
		return slot
	}
	save := func(task string) {
		s := open(task)
		if err := s.Begin(false); err != nil {
			t.Fatal(err)
		}
		if err := s.Save(plan, nil); err != nil {
			t.Fatal(err)
		}
	}
	save("one")
	if _, err := open("two").Take("code"); bz.ErrorCode(err) != "PREVIEW_REQUIRED" {
		t.Fatal(err)
	}
	save("two")
	if _, err := open("one").Take("wrong"); bz.ErrorCode(err) != "CONFIRMATION_REQUIRED" {
		t.Fatal(err)
	}
	if v, err := open("one").Take("code"); err != nil || !v.Equal(plan) {
		t.Fatal(v, err)
	}
	if _, err := open("one").Take("code"); err == nil {
		t.Fatal("reused approval")
	}
	s := open("two")
	if err := s.Begin(false); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(bz.Object{"target": 2}, nil); bz.ErrorCode(err) != "PREVIEW_CONFLICT" {
		t.Fatal(err)
	}
	save("one")
	slot := open("one")
	slot.rows[0]["expires"] = UnixTime() - 1
	if _, err := slot.Take("code"); bz.ErrorCode(err) != "PREVIEW_REQUIRED" {
		t.Fatal(err)
	}
	options := WriteOptions{ApplyAccountID: testsite.Account, Confirmation: "code"}
	if err := open("one").Check(bz.Object{"target": 2}, options, nil); bz.ErrorCode(err) != "PREVIEW_MISMATCH" {
		t.Fatal(err)
	}
}

// TestUnconfirmedValidation checks that a verification parse failure leaves write
// delivery unknown while retaining the original command error.
func TestUnconfirmedValidation(t *testing.T) {
	err := bz.Invalid("Unable to parse the verification response.")
	if bz.Report(err)["error_code"] != "VALIDATION_FAILED" || bz.ErrorInfo(err)["error_code"] != "WRITE_UNKNOWN" {
		t.Fatal(bz.Report(err), bz.ErrorInfo(err))
	}
}

// TestFormResponses checks explicit success flags, HTML-wrapped replies, rejection
// privacy and unsafe upload names.
func TestFormResponses(t *testing.T) {
	for _, s := range []string{
		`{"success":true}`,
		`<html><body><pre>{&quot;success&quot;:true}</pre></body></html>`,
	} {
		if _, err := bz.FormResult([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range []string{`{"success":1}`, `<pre>{"success":true}</pre>extra`, "not-json"} {
		if _, err := bz.FormResult([]byte(s)); bz.ErrorCode(err) != "WRITE_UNKNOWN" {
			t.Fatal(err)
		}
	}
	_, err := bz.FormResult([]byte(`{"success":false,"message":"secret"}`))
	if bz.ErrorCode(err) != "REJECTED" || strings.Contains(err.Error(), "secret") {
		t.Fatal(err)
	}
	for _, s := range []string{"", ".", "..", "/a", "a\nb", "a\\b", "a\"b"} {
		if _, _, err := bz.FileForm(nil, "file", s, nil, ""); err == nil {
			t.Fatal(s)
		}
	}
}
