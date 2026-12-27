package botzone_test

import (
	"encoding/json"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// TestObjectRows checks that reading a CLI result directly or through JSON
// preserves every row, its order and the distinction between empty and invalid.
func TestObjectRows(t *testing.T) {
	result := bz.Object{
		"rows":    []bz.Object{{"name": "first"}, {"name": "second"}},
		"empty":   []bz.Object{},
		"invalid": []bz.Object{{"name": "partial"}, nil},
	}
	var decoded bz.Object
	if err := json.Unmarshal([]byte(testsite.Encode(result)), &decoded); err != nil {
		t.Fatal(err)
	}
	for _, obj := range []bz.Object{result, decoded} {
		rows := obj.Objects("rows")
		if len(obj.List("rows")) != 2 || len(rows) != 2 || rows[0]["name"] != "first" || rows[1]["name"] != "second" {
			t.Fatalf("lost or reordered rows: %v", rows)
		}
		if obj.Objects("empty") == nil || obj.Objects("missing") != nil || obj.Objects("invalid") != nil {
			t.Fatal("empty, missing and invalid rows must stay distinguishable")
		}
	}
}

// TestVersionIDs rejects incomplete or ambiguous histories independently of
// whether they came from a receipt, a saved record or the live Bot.
func TestVersionIDs(t *testing.T) {
	if !bz.ValidVersionIDs(testsite.Bot, []string{testsite.Version, testsite.Other}) {
		t.Fatal("valid history rejected")
	}
	for _, ids := range [][]string{nil, {""}, {testsite.Bot}, {testsite.Version, testsite.Version}} {
		if bz.ValidVersionIDs(testsite.Bot, ids) {
			t.Fatal("accepted ambiguous history", ids)
		}
	}
}
