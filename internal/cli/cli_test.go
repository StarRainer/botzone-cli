package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
)

type noNetwork struct{ t *testing.T }

// RoundTrip fails the test on any unexpected HTTP request.
func (n noNetwork) RoundTrip(*http.Request) (*http.Response, error) {
	n.t.Fatal("unexpected request")
	return nil, nil
}

// offlineClient isolates local state, clears credentials and rejects network access.
func offlineClient(t *testing.T) *bz.Client {
	t.Helper()
	root := t.TempDir()
	t.Chdir(root)
	for _, name := range []string{"HOME", "USERPROFILE", "LOCALAPPDATA"} {
		t.Setenv(name, root)
	}
	for _, name := range []string{
		"BOTZONE_COOKIE", "BOTZONE_LOCALAI_KEY", "BOTZONE_USER_ID", "BOTZONE_TASK_ID",
	} {
		// An empty value still counts as an externally configured credential.
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	c := bz.NewClient(context.Background())
	c.Home = filepath.Join(root, "state")
	c.HTTP.Transport = noNetwork{t}
	return c
}

// execute runs a command with a new offline client and captures both output streams.
func execute(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	return executeClient(offlineClient(t), args...)
}

// executeClient returns the exit code, stdout and stderr for the supplied client.
func executeClient(c *bz.Client, args ...string) (int, string, string) {
	var out, stderr bytes.Buffer
	a := newApp(c, nil, &out, &stderr)
	n := a.run(c.Ctx, args)
	return n, out.String(), stderr.String()
}

// TestOutput checks session reporting and prevents credential leaks in diagnostics.
func TestOutput(t *testing.T) {
	c := offlineClient(t)
	t.Setenv("BOTZONE_COOKIE", "sid=secret")
	n, out, err := executeClient(c, "auth", "status")
	var result map[string]any
	if n != 0 || err != "" || json.Unmarshal([]byte(out), &result) != nil ||
		result["external"] != true || result["authenticated"] != nil || strings.Contains(out, "secret") {
		t.Fatal(n, out, err)
	}
	n, out, err = executeClient(c, "auth", "login")
	if n != 1 || out != "" || json.Unmarshal([]byte(err), &result) != nil ||
		result["ok"] != false || strings.Contains(err, "secret") {
		t.Fatal(n, out, err)
	}
	for _, s := range []string{
		"auth --password secret", "auth login secret", "auth secret", "secret", "auth",
		"auth status --key=secret", "localai key --token secret",
	} {
		n, out, err = executeClient(c, strings.Fields(s)...)
		if n != 2 || out != "" || strings.Contains(err, "secret") {
			t.Fatal(n, out, err)
		}
	}
	n, out, err = executeClient(c, "auth", "login", "--help")
	if n != 0 || !strings.Contains(out, "botzone auth login") || err != "" {
		t.Fatal(n, out, err)
	}
}
