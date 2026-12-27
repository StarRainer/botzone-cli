package storage

import (
	"errors"
	"net/url"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
)

// RemotePath validates a slash-separated path relative to the storage root.
func RemotePath(s string) error {
	if strings.ContainsAny(s, "\\?#%:\"") || !utf8.ValidString(s) ||
		strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return bz.Invalid("Invalid storage path. Avoid URL parameters.")
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || part == "." || part == ".." || part != strings.TrimSpace(part) {
			return bz.Invalid("Use a path relative to the storage root with / separators. Avoid empty or dot segments.")
		}
	}
	return nil
}

// remoteSuffix adds a leading slash for non-root paths and leaves the root empty.
func remoteSuffix(s string) string {
	if s == "" {
		return ""
	}
	return "/" + s
}

// quotePath escapes a remote URL path while preserving its directory separators.
// Spaces use percent encoding so a literal plus sign remains distinct.
func quotePath(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(url.QueryEscape(s), "+", "%20"), "%2F", "/")
}

// at joins relative storage paths without normalizing their components.
func at(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + remoteSuffix(name)
}

// splitRemote separates the final path component from its parent.
// An empty parent denotes the storage root.
func splitRemote(s string) (string, string) {
	i := strings.LastIndex(s, "/")
	if i < 0 {
		return "", s
	}
	return s[:i], s[i+1:]
}

// overlaps reports whether the paths are equal or one contains the other.
// A shared filename prefix alone does not count.
func overlaps(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

// destination resolves a rename within the original directory.
// Other operations already supply the full target path.
func (q Request) destination() string {
	if q.Action == "rename" {
		dir, _ := splitRemote(q.Remote)
		return at(dir, q.Target)
	}
	return q.Target
}

// validatePaths checks remote paths and local file constraints before account lookup.
func (q Request) validatePaths() error {
	if q.Action != "usage" && (q.Action != "list" || q.Remote != "") {
		if err := RemotePath(q.Remote); err != nil {
			return err
		}
	}
	switch q.Action {
	case "copy", "move", "rename":
		if q.Action == "rename" && strings.Contains(q.Target, "/") {
			return bz.Invalid("For rename, specify a new name in the same directory. Use move to change directories.")
		}
		if err := RemotePath(q.Target); err != nil {
			return err
		}
		if overlaps(q.Remote, q.destination()) {
			return bz.Invalid("The source and destination must be different and neither may contain the other.")
		}
	case "upload", "verify":
		f, err := os.Lstat(q.Local)
		if err != nil || !f.Mode().IsRegular() {
			return bz.Invalid("Specify a regular local file. Links are not allowed.")
		}
	case "download":
		if _, err := os.Lstat(q.Out); !errors.Is(err, os.ErrNotExist) {
			return bz.Invalid("The download destination already exists. Specify a new file.")
		}
	}

	return nil
}
