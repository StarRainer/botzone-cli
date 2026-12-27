package botzone

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// CheckProfilePath rejects redirected or non-absolute profile paths. A different profile
// can hide pending writes from earlier commands.
func (c *Client) CheckProfilePath() error {
	if Redirected() {
		return Issue(
			"WINDOWS_PROFILE_REDIRECTED", "environment",
			"Windows redirected the application data directory. Use the original persistent profile. "+
				"Verify prior operations before signing in or retrying.",
			Object{"profile_redirected": true, "persistent_profile_required": true},
		)
	}
	if !filepath.IsAbs(c.Home) {
		return Invalid("Cannot locate the persistent profile.")
	}
	return nil
}

// SessionFile locates the platform-specific session file under the client's home.
func (c *Client) SessionFile() string { return filepath.Join(c.Home, sessionName) }

// privateDir optionally creates the directory and checks its type and
// platform-specific access restrictions.
func privateDir(path string, create bool) error {
	if create {
		if err := os.MkdirAll(path, 0700); err != nil {
			return err
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !ownerOnly(info, true) {
		return Invalid("The credentials directory must belong to you and must not be writable by other users.")
	}
	return nil
}

// AccountDirectory prepares a separate state directory for each account and operation
// group, checking every directory on the way.
func (c *Client) AccountDirectory(scope, accountID string) (string, error) {
	if err := c.CheckProfilePath(); err != nil {
		return "", err
	}
	if !ValidID(accountID) || filepath.Base(scope) != scope {
		return "", Invalid("Invalid account directory.")
	}
	directory := c.Home
	// Validate each directory component before creating the next one.
	for _, component := range []string{"", scope, accountID} {
		directory = filepath.Join(directory, component)
		if err := privateDir(directory, true); err != nil {
			return "", err
		}
	}
	return directory, nil
}

// SaveProtected applies the platform's protection to the bytes before atomically
// replacing the destination file.
func SaveProtected(path string, raw []byte) error {
	data, err := Protect(raw, false)
	if err != nil {
		return err
	}
	return WriteAtomic(path, data, true)
}

// WriteAtomic stages and syncs data in the destination directory. With replacement
// disabled, a hard link publishes the file only if the name is still free.
func WriteAtomic(path string, data []byte, replace bool) error {
	folder := filepath.Dir(path)
	if replace {
		if err := privateDir(folder, true); err != nil {
			return err
		}
	}
	file, err := os.CreateTemp(folder, ".botzone-*")
	if err != nil {
		return err
	}
	tempPath := file.Name()
	defer os.Remove(tempPath)
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if !replace {
		return os.Link(tempPath, path)
	}
	return os.Rename(tempPath, path)
}

// ReadSecret checks the file's identity before and after opening it and limits the
// stored size to 64 KiB before any decryption.
func ReadSecret(path string) ([]byte, error) {
	if err := privateDir(filepath.Dir(path), false); err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || !ownerOnly(info, false) {
		return nil, Invalid("Use a regular file that only you can access.")
	}
	file, err := openPrivate(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	// Recheck the opened handle in case the path changed after Lstat.
	current, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, current) || !current.Mode().IsRegular() || !ownerOnly(current, false) {
		return nil, Invalid("Invalid local credentials file.")
	}
	const maxSecretSize = 64 << 10
	data, err := io.ReadAll(io.LimitReader(file, maxSecretSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxSecretSize {
		return nil, Invalid("The local credentials file is too large.")
	}
	return Protect(data, true)
}

// RemoveFile removes a regular file. A missing path is harmless, while a link or
// directory fails validation.
func RemoveFile(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return Invalid("Expected a regular file.")
	}
	return os.Remove(path)
}

// CheckCookie requires a bounded, printable ASCII cookie header containing an equals
// sign. It does not check whether the session is active.
func CheckCookie(value string) (string, error) {
	const maxCookieSize = 16 << 10
	nonPrintable := func(r rune) bool { return r < 32 || r > 126 }
	if len(value) > maxCookieSize || !strings.Contains(value, "=") || strings.IndexFunc(value, nonPrintable) >= 0 {
		return "", AuthRequired("authenticate")
	}
	return value, nil
}

// Credentials tries the client cookie, then BOTZONE_COOKIE, then the saved session.
// An invalid explicit value stops the lookup to avoid switching accounts.
func (c *Client) Credentials() (string, error) {
	if c.Cookie != "" {
		return CheckCookie(c.Cookie)
	}
	if value, ok := os.LookupEnv("BOTZONE_COOKIE"); ok {
		return CheckCookie(strings.TrimSpace(value))
	}
	if err := c.CheckProfilePath(); err != nil {
		return "", err
	}
	data, err := ReadSecret(c.SessionFile())
	if err != nil {
		return "", AuthRequired("authenticate")
	}
	value, err := CheckCookie(string(data))
	if err == nil {
		c.Cookie = value
	}
	return value, err
}

var loginForm = regexp.MustCompile("id=[\"']frmLogin[\"']")

var gameList = regexp.MustCompile("id=[\"']games[\"']|botlistitem")

var userLink = regexp.MustCompile("href=[\"']/user/([a-f0-9]{24})[\"']")

// Account accepts a Bot listing only when all user links identify one owner.
func Account(html string) (string, error) {
	if !gameList.MatchString(html) {
		return "", AuthRequired("authenticate")
	}
	ids := map[string]bool{}
	for _, match := range userLink.FindAllStringSubmatch(html, -1) {
		ids[match[1]] = true
	}
	id, err := OneID(ids)
	if err != nil {
		return "", Invalid("Could not determine the account ID. Check your Bot list.")
	}
	return id, nil
}

// Listing fetches the signed-in user's Bot list and account ID. A nonempty expected
// ID must match before the caller can use the list.
func (c *Client) Listing(expected string) (string, string, error) {
	html, err := c.Private("/mybots")
	if err != nil {
		return "", "", err
	}
	id, err := Account(html)
	if err != nil {
		return "", "", err
	}
	if expected != "" && expected != id {
		return "", "", Invalid("The signed-in account does not match the target.")
	}
	return html, id, nil
}
