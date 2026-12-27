package cli

import (
	"bytes"
	"context"
	"encoding/json"
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"path/filepath"
	"strings"
	"testing"
)

func execute(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	ctx := context.Background()
	var out, stderr bytes.Buffer
	c := bz.NewClient(ctx)
	c.Home = filepath.Join(t.TempDir(), "state")
	a := newApp(c, nil, &out, &stderr)
	n := a.run(ctx, args)
	return n, out.String(), stderr.String()
}
func TestOutput(t *testing.T) {
	t.Setenv("BOTZONE_COOKIE", "sid=secret")
	n, out, err := execute(t, "auth", "status")
	var result map[string]any
	if n != 0 || err != "" || json.Unmarshal([]byte(out), &result) != nil || result["external"] != true || result["authenticated"] != nil || strings.Contains(out, "secret") {
		t.Fatal(n, out, err)
	}
	n, out, err = execute(t, "auth", "login")
	if n != 1 || out != "" || json.Unmarshal([]byte(err), &result) != nil || result["ok"] != false || strings.Contains(err, "secret") {
		t.Fatal(n, out, err)
	}
	for _, s := range []string{"auth --password secret", "auth login secret", "auth secret", "secret", "auth", "auth status --key=secret", "localai key --token secret"} {
		n, out, err = execute(t, strings.Fields(s)...)
		if n != 2 || out != "" || strings.Contains(err, "secret") {
			t.Fatal(n, out, err)
		}
	}
	n, out, err = execute(t, "auth", "login", "--help")
	if n != 0 || !strings.Contains(out, "botzone auth login") || err != "" {
		t.Fatal(n, out, err)
	}
}
