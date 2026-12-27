package matches

import (
	"strings"
	"testing"

	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// TestReplayAssignmentEnd rejects extra data before an assignment's terminator.
// A separate script statement after the semicolon is valid.
func TestReplayAssignmentEnd(t *testing.T) {
	page := testsite.ReplayHTML(testsite.Match)
	prefix, remaining, _ := strings.Cut(page, "_rawLogJSON=")
	log, _, _ := strings.Cut(remaining, ";")
	for _, raw := range []string{log, testsite.Encode(log)} {
		start := prefix + "_rawLogJSON=" + raw
		for _, suffix := range []string{"", " ;\nalert(1);", "  </script>"} {
			if _, err := parseReplay(start+suffix, testsite.Match); err != nil {
				t.Errorf("valid assignment ending %q: %v", suffix, err)
			}
		}
		for _, suffix := range []string{" {};", "\n{};", "+ [];", " garbage;"} {
			if _, err := parseReplay(start+suffix, testsite.Match); err == nil {
				t.Errorf("accepted trailing data %q", suffix)
			}
		}
	}
}
