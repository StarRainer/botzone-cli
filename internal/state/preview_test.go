package state

import (
	"path/filepath"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// TestConfirmationRecords models the legacy code-only preview used by storage
// and a damaged record whose required code is missing.
func TestConfirmationRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "target.json")
	load := func(action string) *Preview {
		t.Helper()
		p, err := NewPreview(path, testsite.Account, action, "src")
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	legacy := bz.Object{"confirmation": "original"}
	if err := load("delete").Save(legacy, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := load("delete").Take(""); bz.ErrorCode(err) != "CONFIRMATION_REQUIRED" {
		t.Fatal(err)
	}
	if _, err := load("delete").Take("original"); err != nil {
		t.Fatal(err)
	}
	if err := load("delete").Save(legacy, nil); err != nil {
		t.Fatal(err)
	}
	if err := load("copy").Begin(false); err != nil {
		t.Fatal(err)
	}
	if _, err := load("delete").Take("original"); bz.ErrorCode(err) != "PREVIEW_REQUIRED" {
		t.Fatalf("old code survived a new action: %v", err)
	}

	if err := load("edit").Save(bz.Object{"confirmation_required": true}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := load("edit").Take(""); bz.ErrorCode(err) != "CONFIRMATION_REQUIRED" {
		t.Fatalf("missing required code: %v", err)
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
	if err := open("one").ConsumeAndCompare(bz.Object{"target": 2}, "code", nil); bz.ErrorCode(err) != "PREVIEW_MISMATCH" {
		t.Fatal(err)
	}
}
