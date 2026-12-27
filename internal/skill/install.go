// Package skill installs the bundled Botzone guide into a local project.
package skill

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/skills"
)

const target = ".agents/skills/botzone"

// Result records the final location and any previous installation kept on update.
type Result struct {
	Status string `json:"status"`
	Path   string `json:"path"`
	Files  int    `json:"files"`
	Backup string `json:"backup,omitempty"`
}

// Install requires an existing project and explicit approval to replace a changed guide.
func Install(project string, update bool) (Result, error) {
	requested, err := os.Stat(project)
	if errors.Is(err, fs.ErrNotExist) {
		return Result{}, bz.Issue("VALIDATION_FAILED", "validate", "Project directory not found.", bz.Object{"path": project})
	}
	if err != nil || !requested.IsDir() {
		return Result{}, bz.Invalid("Choose an existing, accessible project directory.")
	}

	// Abs cleans ".." before looking up links. Resolve them first so that
	// link/../project selects the same directory as the operating system.
	resolved, err := filepath.EvalSymlinks(project)
	if err != nil {
		return Result{}, bz.Invalid("Could not resolve the project directory.")
	}
	dir, err := filepath.Abs(resolved)
	if err != nil {
		return Result{}, bz.Invalid("Could not determine the absolute project path.")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Result{}, bz.Invalid("Could not open the project directory.")
	}
	defer root.Close()
	actual, err := root.Stat(".")
	if err != nil || !os.SameFile(requested, actual) {
		return Result{}, bz.Invalid("The project path changed. Check --project and try again.")
	}

	result, err := install(root, skills.Botzone(), update)
	if err != nil && bz.ErrorCode(err) == "" {
		return Result{}, bz.Issue("LOCAL_IO", "install", "Could not install the Botzone skill. Check project permissions and file locks.")
	}
	return result, err
}

// directory checks every managed path component before it is used. Windows
// junctions are irregular files, so only an ordinary directory is acceptable.
func directory(root *os.Root, name string, create bool) (bool, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		if create {
			return true, root.Mkdir(name, 0o700)
		}
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.Mode().Type() != fs.ModeDir {
		return false, bz.Invalid("Expected a directory without links or junctions at " + name + ".")
	}
	return true, nil
}

// readBundle loads the entire guide before the installer touches the project.
func readBundle(source fs.FS) (map[string][]byte, error) {
	files := make(map[string][]byte)
	err := fs.WalkDir(source, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		files[name], err = fs.ReadFile(source, name)
		return err
	})
	return files, err
}

// install stages a complete copy beside the skills directory before making it visible.
func install(root *os.Root, source fs.FS, update bool) (Result, error) {
	files, err := readBundle(source)
	if err != nil {
		return Result{}, err
	}
	for _, name := range []string{".agents", ".agents/skills"} {
		if _, err := directory(root, name, true); err != nil {
			return Result{}, err
		}
	}
	exists, err := directory(root, target, false)
	if err != nil {
		return Result{}, err
	}
	result := Result{Path: filepath.Join(root.Name(), target), Files: len(files)}
	if exists {
		same, err := matches(root.FS(), files)
		if err != nil {
			return Result{}, err
		}
		if same {
			result.Status = "unchanged"
			return result, nil
		}
		if !update {
			return Result{}, bz.Invalid("Review the existing Botzone skill before reinstalling with --update.")
		}
	}

	staged := ".agents/.bz-" + rand.Text()
	if err := root.Mkdir(staged, 0o700); err != nil {
		return Result{}, err
	}
	defer root.RemoveAll(staged)
	for name, data := range files {
		path := filepath.Join(staged, name)
		if err := root.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return Result{}, err
		}
		if err := root.WriteFile(path, data, 0o600); err != nil {
			return Result{}, err
		}
	}
	if exists {
		result.Backup, err = replace(root, staged, root.Rename)
		if err != nil {
			return Result{}, err
		}
		result.Status = "updated"
		return result, nil
	}
	if err := root.Rename(staged, target); err != nil {
		return Result{}, err
	}
	result.Status = "installed"
	return result, nil
}

// matches checks exact file names even on case-insensitive volumes. Finish the
// scan after a mismatch so an unreadable directory or link still blocks updates.
func matches(project fs.FS, files map[string][]byte) (bool, error) {
	count := 0
	same := true
	err := fs.WalkDir(project, target, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == "__pycache__" {
				return fs.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return bz.Invalid("Refusing a link or special file in the Botzone skill.")
		}
		if entry.Name() == ".DS_Store" {
			return nil
		}
		count++
		want, ok := files[strings.TrimPrefix(path, target+"/")]
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !ok || info.Size() != int64(len(want)) {
			same = false
			return nil
		}
		got, err := fs.ReadFile(project, path)
		same = same && bytes.Equal(got, want)
		return err
	})
	return same && count == len(files), err
}

// replace keeps the previous tree outside staging so even a failed rollback
// leaves a complete, recoverable copy in the project's backup directory.
func replace(root *os.Root, staged string, rename func(string, string) error) (string, error) {
	if _, err := directory(root, ".agents/backups", true); err != nil {
		return "", err
	}
	dir := ".agents/backups/bz-" + rand.Text()
	if err := root.Mkdir(dir, 0o700); err != nil {
		return "", err
	}
	backup := dir + "/botzone"
	path := filepath.Join(root.Name(), backup)
	if err := rename(target, backup); err != nil {
		root.Remove(dir)
		return "", err
	}
	if err := rename(staged, target); err != nil {
		if restoreErr := rename(backup, target); restoreErr != nil {
			return path, bz.Issue("LOCAL_IO", "install", "Could not restore the previous skill. Recover it from the backup.",
				bz.Object{"backup": path})
		}
		root.Remove(dir)
		return "", err
	}
	return path, nil
}
