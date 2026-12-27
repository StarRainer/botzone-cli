package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// testBinary uses the supplied CLI or builds a temporary copy offline.
func testBinary(t *testing.T) string {
	t.Helper()
	if binary := os.Getenv("BOTZONE_TEST_BINARY"); binary != "" {
		path, err := filepath.Abs(binary)
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	path := filepath.Join(t.TempDir(), "botzone")
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	build := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", path, ".")
	build.Env = append(os.Environ(), "GOPROXY=off", "GOTOOLCHAIN=local")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v\n%s", err, output)
	}
	return path
}

// TestCLIProcess checks exit codes, output streams and cookie privacy.
func TestCLIProcess(t *testing.T) {
	binary := testBinary(t)
	run := func(t *testing.T, want int, args ...string) (string, string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		home := t.TempDir()
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Dir = home
		// No inherited credentials. The synthetic cookie also makes login
		// fail locally before the interactive prompt or any HTTP request.
		const sentinel = "offline-test-only"
		cmd.Env = []string{
			"HOME=" + home, "USERPROFILE=" + home, "LOCALAPPDATA=" + home,
			"APPDATA=" + home, "XDG_CONFIG_HOME=" + home, "XDG_STATE_HOME=" + home,
			"BOTZONE_COOKIE=sid=" + sentinel,
		}
		var out, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &stderr
		err := cmd.Run()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want {
			t.Fatalf("%q: expected exit %d, got %v (%v)", args, want, cmd.ProcessState, err)
		}
		if strings.Contains(out.String(), sentinel) || strings.Contains(stderr.String(), sentinel) {
			t.Fatalf("%q: leaked the test cookie", args)
		}
		return out.String(), stderr.String()
	}

	out, stderr := run(t, 0, "--help")
	if !strings.Contains(out, "botzone") || !strings.Contains(out, "Usage:") || stderr != "" {
		t.Fatalf("help: stdout %q, stderr %q", out, stderr)
	}

	t.Run("install bundled skill without a source checkout", func(t *testing.T) {
		project := filepath.Join(t.TempDir(), "棋局 Demo")
		if err := os.Mkdir(project, 0o700); err != nil {
			t.Fatal(err)
		}
		args := []string{"skill", "install", "--project", project}
		stdout, stderr := run(t, 0, args...)
		var result struct{ Status, Backup string }
		if stderr != "" || json.Unmarshal([]byte(stdout), &result) != nil || result.Status != "installed" {
			t.Fatalf("install: stdout %q, stderr %q", stdout, stderr)
		}
		entry := filepath.Join(project, ".agents", "skills", "botzone", "SKILL.md")
		content, err := os.ReadFile(entry)
		if err != nil || !bytes.Contains(content, []byte("name: botzone")) {
			t.Fatalf("expected the bundled SKILL.md in the target project: %v", err)
		}
		if err := os.WriteFile(entry, []byte("local edits"), 0o600); err != nil {
			t.Fatal(err)
		}
		stdout, stderr = run(t, 1, args...)
		if stdout != "" || !strings.Contains(stderr, "--update") {
			t.Fatalf("expected update instructions, got stdout %q, stderr %q", stdout, stderr)
		}
		stdout, stderr = run(t, 0, append(args, "--update")...)
		if stderr != "" || json.Unmarshal([]byte(stdout), &result) != nil ||
			result.Status != "updated" || result.Backup == "" {
			t.Fatalf("update: stdout %q, stderr %q", stdout, stderr)
		}
		original, err := os.ReadFile(filepath.Join(result.Backup, "SKILL.md"))
		if err != nil || string(original) != "local edits" {
			t.Fatalf("expected saved edits in backup, got %q (%v)", original, err)
		}
	})

	out, stderr = run(t, 2, "matches", "detail")
	var usage map[string]string
	if json.Unmarshal([]byte(out), &usage) != nil || usage["error"] == "" || !strings.Contains(stderr, usage["error"]) {
		t.Fatalf("missing argument: stdout %q, stderr %q", out, stderr)
	}

	out, stderr = run(t, 1, "auth", "login")
	var failure map[string]any
	if out != "" || json.Unmarshal([]byte(stderr), &failure) != nil || failure["ok"] != false || failure["error_code"] != "VALIDATION_FAILED" {
		t.Fatalf("offline login failure: stdout %q, stderr %q", out, stderr)
	}

	out, stderr = run(t, 0, "auth", "status")
	var status map[string]any
	if stderr != "" || json.Unmarshal([]byte(out), &status) != nil || status["saved"] != false || status["external"] != true {
		t.Fatalf("offline status: stdout %q, stderr %q", out, stderr)
	}
	if value, ok := status["authenticated"]; !ok || value != nil {
		t.Fatalf("offline status must report authenticated as null: %q", out)
	}
}
