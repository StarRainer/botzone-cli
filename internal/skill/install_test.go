package skill

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/skills"
)

// write creates a test fixture and its parent directories inside a temporary project.
func write(t *testing.T, file, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

// checkFile verifies that an edit or a neighboring skill survived the operation.
func checkFile(t *testing.T, path, expected string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != expected {
		t.Fatalf("unexpected data at %q: %v", path, err)
	}
}

// TestInstall checks the installed files and verifies that a repeat changes nothing.
func TestInstall(t *testing.T) {
	t.Chdir(t.TempDir())
	dir := "棋局 Demo"
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	result, err := Install(dir, false)
	if err != nil || result.Status != "installed" || result.Backup != "" || !filepath.IsAbs(result.Path) {
		t.Fatal(result, err)
	}
	installed := os.DirFS(filepath.Join(dir, target))
	count := 0
	err = fs.WalkDir(installed, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		count++
		want, err := fs.ReadFile(skills.Botzone(), name)
		if err != nil {
			return err
		}
		got, err := fs.ReadFile(installed, name)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatal(name, err)
		}
		return nil
	})
	if err != nil || count != result.Files || count < 3 {
		t.Fatal(count, result, err)
	}
	entry := filepath.Join(result.Path, "SKILL.md")
	stamp := time.Unix(1000000000, 0)
	if err := os.Chtimes(entry, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(result.Path, "scripts/__pycache__/bot.pyc"), "old cache")
	write(t, filepath.Join(result.Path, "references/.DS_Store"), "metadata")
	for _, update := range []bool{false, true} {
		again, err := Install(dir, update)
		if err != nil || again.Status != "unchanged" || again.Path != result.Path || again.Backup != "" {
			t.Fatal(again, err)
		}
		info, err := os.Stat(entry)
		if err != nil || !info.ModTime().Equal(stamp) {
			t.Fatal("rewrote an unchanged file", err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".agents/backups")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("unexpected backup", err)
	}
}

// TestUpdate checks consent and a complete backup of local edits and legacy scripts.
func TestUpdate(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, target, "SKILL.md")
	other := filepath.Join(dir, ".agents/skills/other/SKILL.md")
	write(t, entry, "local edit")
	write(t, filepath.Join(dir, target, "scripts/auth.py"), "legacy")
	write(t, other, "unrelated")
	if _, err := Install(dir, false); err == nil || !strings.Contains(bz.Report(err).String("message"), "--update") {
		t.Fatal(err)
	}
	checkFile(t, entry, "local edit")
	result, err := Install(dir, true)
	if err != nil || result.Status != "updated" || !strings.HasPrefix(filepath.Base(filepath.Dir(result.Backup)), "bz-") {
		t.Fatal(result, err)
	}
	checkFile(t, filepath.Join(result.Backup, "SKILL.md"), "local edit")
	checkFile(t, filepath.Join(result.Backup, "scripts/auth.py"), "legacy")
	checkFile(t, other, "unrelated")
	if _, err := os.Stat(filepath.Join(result.Path, "scripts")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("legacy scripts still installed", err)
	}
	if again, err := Install(dir, false); err != nil || again.Status != "unchanged" {
		t.Fatal(again, err)
	}
}

// TestCaseChange checks exact spelling even on a case-insensitive filesystem.
func TestCaseChange(t *testing.T) {
	dir := t.TempDir()
	result, err := Install(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	swap := filepath.Join(result.Path, "swap")
	if err := os.Rename(filepath.Join(result.Path, "references/auth.md"), swap); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(swap, filepath.Join(result.Path, "references/Auth.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(dir, false); err == nil || !strings.Contains(err.Error(), "--update") {
		t.Fatal(err)
	}
}

// TestInvalidProject checks missing roots and non-directory destinations.
func TestInvalidProject(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, target)
	write(t, file, "unrelated")
	for _, project := range []string{"", filepath.Join(dir, "missing"), file, dir} {
		if _, err := Install(project, true); bz.ErrorCode(err) != "VALIDATION_FAILED" {
			t.Fatal(project, err)
		}
	}
	missing := filepath.Join(dir, "missing")
	if _, err := Install(missing, false); err == nil || bz.Report(err).String("path") != missing {
		t.Fatal("missing project error must identify its target", err)
	}
	checkFile(t, file, "unrelated")
}

// TestProjectParent keeps ".." relative to the actual directory behind a Unix symlink.
func TestProjectParent(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, dir := range []string{"nested/child", "nested/project", "project"} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	project := "nested/child/../project"
	if runtime.GOOS != "windows" {
		if err := os.Symlink("nested/child", "link"); err != nil {
			t.Fatal(err)
		}
		project = "link/../project"
	}

	if _, err := Install(project, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join("nested/project", target, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("project/.agents"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("modified the wrong project", err)
	}
}

// TestLinks uses an unprivileged directory junction on Windows and a symlink elsewhere.
func TestLinks(t *testing.T) {
	for _, path := range []string{".agents", ".agents/skills", target, target + "/z-extra", ".agents/backups"} {
		t.Run(path, func(t *testing.T) {
			dir := t.TempDir()
			other := filepath.Join(dir, "other")
			write(t, filepath.Join(other, "SKILL.md"), "untouched")
			link := filepath.Join(dir, path)
			if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
				t.Fatal(err)
			}
			if path == ".agents/backups" || path == target+"/z-extra" {
				write(t, filepath.Join(dir, target, "SKILL.md"), "changed")
			}
			if runtime.GOOS == "windows" {
				cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", "junction", "other")
				cmd.Dir = dir
				if output, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%v: %s", err, output)
				}
				if err := os.Rename(filepath.Join(dir, "junction"), link); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Symlink(other, link); err != nil {
				t.Fatal(err)
			}
			if _, err := Install(dir, true); err == nil {
				t.Fatal("accepted linked path")
			}
			checkFile(t, filepath.Join(other, "SKILL.md"), "untouched")
		})
	}
}

// unreadable simulates a scan failure independently of OS permissions.
type unreadable struct {
	fs.FS
	dir string
}

// ReadDir denies a single directory after earlier entries have been examined.
func (u unreadable) ReadDir(name string) ([]fs.DirEntry, error) {
	if name == u.dir {
		return nil, fs.ErrPermission
	}
	return fs.ReadDir(u.FS, name)
}

// TestIncompleteScan verifies that neither source nor destination errors authorize replacement.
func TestIncompleteScan(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, target, "SKILL.md")
	write(t, entry, "local edit")
	write(t, filepath.Join(dir, target, "references/auth.md"), "extra")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if _, err := install(root, unreadable{skills.Botzone(), "references"}, true); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	if _, err := matches(unreadable{root.FS(), target + "/references"}, nil); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	checkFile(t, entry, "local edit")
}

// TestStagingFailure uses an invalid filename to fail a write before the old tree is moved.
func TestStagingFailure(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, target, "SKILL.md")
	write(t, entry, "original")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	source := fstest.MapFS{"SKILL.md": {}, "references/bad\x00.md": {}}
	if _, err := install(root, source, true); err == nil {
		t.Fatal("accepted an invalid file name")
	}
	checkFile(t, entry, "original")
	entries, err := fs.ReadDir(root.FS(), ".agents")
	if err != nil || len(entries) != 1 || entries[0].Name() != "skills" {
		t.Fatal("unexpected staging or backup directory", entries, err)
	}
}

// TestRollback fails the final rename, then checks both successful and blocked recovery.
func TestRollback(t *testing.T) {
	for _, locked := range []bool{false, true} {
		dir := t.TempDir()
		write(t, filepath.Join(dir, target, "SKILL.md"), "original")
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		backup, err := replace(root, "staged", func(from, to string) error {
			if from == "staged" || (locked && to == target) {
				return fs.ErrPermission
			}
			return root.Rename(from, to)
		})
		root.Close()
		if locked {
			if backup == "" || bz.Report(err).String("backup") != backup {
				t.Fatal(backup, err)
			}
			checkFile(t, filepath.Join(backup, "SKILL.md"), "original")
		} else {
			if !errors.Is(err, fs.ErrPermission) || backup != "" {
				t.Fatal(backup, err)
			}
			checkFile(t, filepath.Join(dir, target, "SKILL.md"), "original")
		}
	}
}
