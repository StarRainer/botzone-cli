package botzone

import (
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

func (c *Client) Persistent() error {
	if Redirected() {
		return Issue("WINDOWS_PROFILE_REDIRECTED", "environment", "Windows redirected the application data directory. Use the original persistent profile. Verify prior operations before signing in or retrying.", Object{"profile_redirected": true, "persistent_profile_required": true})
	}
	if !filepath.IsAbs(c.Home) {
		return Invalid("Cannot locate the persistent profile.")
	}
	return nil
}
func (c *Client) SessionFile() string { return filepath.Join(c.Home, sessionName) }

func privateDir(path string, create bool) error {
	if create {
		if e := os.MkdirAll(path, 0700); e != nil {
			return e
		}
	}
	info, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !ownerOnly(info, true) {
		return Invalid("The credentials directory must belong to you and must not be writable by other users.")
	}
	return nil
}
func (c *Client) accountDirectory(scope, id string) (string, error) {
	if e := c.Persistent(); e != nil {
		return "", e
	}
	if !ValidID(id) || filepath.Base(scope) != scope {
		return "", Invalid("Invalid account directory.")
	}
	p := c.Home
	for _, s := range []string{"", scope, id} {
		p = filepath.Join(p, s)
		if e := privateDir(p, true); e != nil {
			return "", e
		}
	}
	return p, nil
}

func SaveProtected(path string, raw []byte) error {
	data, err := protect(raw, false)
	if err != nil {
		return err
	}
	return writeAtomic(path, data, true)
}
func writeAtomic(path string, data []byte, replace bool) error {
	folder := filepath.Dir(path)
	if replace {
		if e := privateDir(folder, true); e != nil {
			return e
		}
	}
	f, err := os.CreateTemp(folder, ".botzone-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if !replace {
		return os.Link(tmp, path)
	}
	return os.Rename(tmp, path)
}
func ReadSecret(path string) ([]byte, error) {
	if e := privateDir(filepath.Dir(path), false); e != nil {
		return nil, e
	}
	info, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !info.Mode().IsRegular() || !ownerOnly(info, false) {
		return nil, Invalid("Use a regular file that only you can access.")
	}
	f, e := openPrivate(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	current, e := f.Stat()
	if e != nil {
		return nil, e
	}
	if !os.SameFile(info, current) || !current.Mode().IsRegular() || !ownerOnly(current, false) {
		return nil, Invalid("Invalid local credentials file.")
	}
	data, e := io.ReadAll(io.LimitReader(f, 65537))
	if e != nil {
		return nil, e
	}
	if len(data) > 65536 {
		return nil, Invalid("The local credentials file is too large.")
	}
	return protect(data, true)
}
func RemoveFile(path string) error {
	info, e := os.Lstat(path)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	if !info.Mode().IsRegular() {
		return Invalid("Expected a regular file.")
	}
	return os.Remove(path)
}
func (c *Client) Status(logout bool) (Object, error) {
	p := c.SessionFile()
	if logout {
		if e := c.Persistent(); e != nil {
			return nil, e
		}
		if e := RemoveFile(p); e != nil {
			return nil, e
		}
		c.Cookie = ""
	}
	f, e := os.Lstat(p)
	_, external := os.LookupEnv("BOTZONE_COOKIE")
	o := Object{"saved": c.Home != "" && e == nil && f.Mode().IsRegular(), "external": external, "authenticated": nil}
	if !logout {
		o["profile_redirected"] = Redirected()
	}
	return o, nil
}
func checkCookie(value string) (string, error) {
	if len(value) > 16384 || !strings.Contains(value, "=") || strings.IndexFunc(value, func(r rune) bool { return r < 32 || r > 126 }) >= 0 {
		return "", AuthRequired("authenticate")
	}
	return value, nil
}
func (c *Client) Credentials() (string, error) {
	if c.Cookie != "" {
		return checkCookie(c.Cookie)
	}
	if s, ok := os.LookupEnv("BOTZONE_COOKIE"); ok {
		return checkCookie(strings.TrimSpace(s))
	}
	if err := c.Persistent(); err != nil {
		return "", err
	}
	data, err := ReadSecret(c.SessionFile())
	if err != nil {
		return "", AuthRequired("authenticate")
	}
	s, err := checkCookie(string(data))
	if err == nil {
		c.Cookie = s
	}
	return s, err
}

var loginForm = regexp.MustCompile("id=[\"']frmLogin[\"']")
var gameList = regexp.MustCompile("id=[\"']games[\"']|botlistitem")
var userLink = regexp.MustCompile("href=[\"']/user/([a-f0-9]{24})[\"']")

func account(html string) (string, error) {
	if !gameList.MatchString(html) {
		return "", AuthRequired("authenticate")
	}
	ids := map[string]bool{}
	for _, m := range userLink.FindAllStringSubmatch(html, -1) {
		ids[m[1]] = true
	}
	id, e := OneID(ids)
	if e != nil {
		return "", Invalid("Could not determine the account ID. Check your Bot list.")
	}
	return id, nil
}
func (c *Client) listing(expected string) (string, string, error) {
	html, e := c.private("/mybots")
	if e != nil {
		return "", "", e
	}
	id, e := account(html)
	if e != nil {
		return "", "", e
	}
	if expected != "" && expected != id {
		return "", "", Invalid("The signed-in account does not match the target.")
	}
	return html, id, nil
}
func (c *Client) Identity() (Object, error) {
	_, id, e := c.listing("")
	if e != nil {
		return nil, e
	}
	return Object{"authenticated": true, "account_id": id}, nil
}
func (c *Client) Login(email, password string) (Object, error) {
	if e := c.Persistent(); e != nil {
		return nil, e
	}
	if _, external := os.LookupEnv("BOTZONE_COOKIE"); external {
		return nil, Invalid("BOTZONE_COOKIE takes precedence. Unset it in this terminal before signing in.")
	}
	if email == "" || password == "" {
		return nil, AuthRequired("authenticate")
	}
	form := url.Values{"email": {email}, "password": {password}}
	r, err := c.exchange(request{path: "/login", data: []byte(form.Encode()), login: true})
	if err != nil {
		return nil, err
	}
	data, err := ParseObject(r.Body)
	if err != nil || data["success"] != true && data.Int("success") != 1 {
		return nil, AuthRequired("authenticate")
	}
	jar, _ := cookiejar.New(nil)
	loginURL, _ := url.Parse(Site + "/login")
	jar.SetCookies(loginURL, (&http.Response{Header: r.Header}).Cookies())
	req, _ := http.NewRequest(http.MethodGet, Site+"/mybots", nil)
	for _, cookie := range jar.Cookies(req.URL) {
		req.AddCookie(cookie)
	}
	cookie, e := checkCookie(req.Header.Get("Cookie"))
	if e != nil {
		return nil, e
	}
	probe := *c
	probe.Cookie = cookie
	identity, e := probe.Identity()
	if e != nil {
		return nil, e
	}
	if e = SaveProtected(c.SessionFile(), []byte(cookie)); e != nil {
		return nil, e
	}
	c.Cookie = cookie
	return identity, nil
}
