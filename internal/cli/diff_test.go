package cli

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// TestDiffSelectors exercises the real command with an empty shell argument.
// A bad comparison must never print or write the source of the first version.
func TestDiffSelectors(t *testing.T) {
	for _, tc := range []struct {
		name, newer     string
		exit, downloads int
	}{
		{"empty", "", 2, 0},
		{"unknown", "999", 1, 0},
		{"same ID", testsite.Other, 0, 1},
		{"latest", "latest", 0, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			downloads := 0
			client := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodGet || r.Header.Get("Cookie") != "" {
					t.Fatal("public comparison must use anonymous reads")
				}
				switch r.URL.Path {
				case "/mybots/detail/" + testsite.Bot:
					return testsite.Response(200, testsite.Encode(testsite.BotDoc())), nil
				case "/mybots/viewsrc/" + testsite.Bot + "/0":
					downloads++
					return testsite.SourceResponse(testsite.Other, "old\n"), nil
				case "/mybots/viewsrc/" + testsite.Bot + "/1":
					downloads++
					return testsite.SourceResponse(testsite.Version, "new\n"), nil
				default:
					t.Fatal("unexpected path", r.URL.Path)
					return nil, nil
				}
			})
			args := []string{"bot", "diff", testsite.Bot, "0", tc.newer}
			path := filepath.Join(t.TempDir(), "out.diff")
			if tc.exit != 0 {
				args = append(args, path)
			}
			code, out, diag := executeClient(client, args...)
			if code != tc.exit || downloads != tc.downloads {
				t.Fatalf("exit %d, downloads %d, want %d and %d", code, downloads, tc.exit, tc.downloads)
			}
			if tc.exit != 0 {
				if _, err := os.Stat(path); !os.IsNotExist(err) || out != "" || diag == "" {
					t.Fatal("invalid comparison produced output or omitted the diagnostic")
				}
				return
			}
			var result bz.Object
			if err := json.Unmarshal([]byte(out), &result); err != nil || result["code"] != nil {
				t.Fatal("expected a diff, got", out, err)
			}
			diff, ok := result["diff"].(string)
			if !ok || (diff == "") != (tc.downloads == 1) {
				t.Fatalf("unexpected comparison result: %v", result)
			}
		})
	}
}
