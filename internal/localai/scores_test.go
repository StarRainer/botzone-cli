package localai

import (
	"strings"
	"testing"

	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// TestPreciseResults checks ranking and the emitted scores without a float64
// round trip. The first two integers would otherwise appear to be equal.
func TestPreciseResults(t *testing.T) {
	for _, tc := range []struct {
		scores    string
		result    string
		rank      int
		wantFirst string
	}{
		{"2 9007199254740993 9007199254740992", "win", 1, "9007199254740993"},
		{"2 9007199254740992 9007199254740993", "loss", 2, "9007199254740992"},
		{"2 0.125 1.25e-1", "draw", 1, "0.125"},
		{"3 9007199254740992 9007199254740993 9007199254740992", "finished", 2, "9007199254740992"},
		{"2 09007199254740993 9007199254740992", "win", 1, "9007199254740993"},
		{"2 -000.50 -.5", "draw", 1, "-0.50"},
		{"2 +2.5 02.5", "draw", 1, "2.5"},
	} {
		event, err := parsePoll("0 1\n"+testsite.Match+" 0 "+tc.scores, testsite.Match)
		if err != nil {
			t.Fatal(err)
		}
		result, err := localResult(0, len(event.scores), event)
		if err != nil || result["rank"] != tc.rank || result["result"] != tc.result {
			t.Fatalf("scores %s: got %v, %v", tc.scores, result, err)
		}
		if !strings.HasPrefix(testsite.Encode(result["scores"]), "["+tc.wantFirst+",") {
			t.Fatalf("wrong first score: %s", testsite.Encode(result["scores"]))
		}
	}
}
