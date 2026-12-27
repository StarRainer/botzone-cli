package botzone

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const (
	testAccount = "aaaaaaaaaaaaaaaaaaaaaaaa"
	testGame    = "bbbbbbbbbbbbbbbbbbbbbbbb"
	testBot     = "cccccccccccccccccccccccc"
	testVersion = "dddddddddddddddddddddddd"
	testMatch   = "eeeeeeeeeeeeeeeeeeeeeeee"
	testOther   = "ffffffffffffffffffffffff"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func offline(t *testing.T, f roundTrip) *Client {
	t.Helper()
	t.Setenv("BOTZONE_COOKIE", "")
	os.Unsetenv("BOTZONE_COOKIE")
	t.Setenv("LOCALAPPDATA", t.TempDir())
	c := NewClient(context.Background())
	c.Home = filepath.Join(t.TempDir(), "个人 目录", "crystaskills")
	c.Cookie = "sid=synthetic"
	c.wait = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	c.delay = 0
	if f == nil {
		f = func(r *http.Request) (*http.Response, error) {
			t.Fatalf("unexpected network request: %s", r.URL.Path)
			return nil, nil
		}
	}
	c.HTTP.Transport = f
	return c
}
func responseFor(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)), Header: make(http.Header)}
}
func listingHTML() string {
	return "<div id='games'></div><a href='/user/" + testAccount + "'>test</a>"
}
func TestRetryAndPrivacy(t *testing.T) {
	for _, priv := range []bool{false, true} {
		calls := 0
		c := offline(t, func(r *http.Request) (*http.Response, error) {
			calls++
			if (r.Header.Get("Cookie") != "") == (!priv) {
				t.Fatal("wrong credential scope")
			}
			switch calls {
			case 1:
				return nil, errors.New("secret")
			case 2:
				return responseFor(503, "secret"), nil
			}
			return responseFor(200, "ok"), nil
		})
		data, e := c.page("/test", priv)
		if e != nil || data != "ok" || calls != 3 {
			t.Fatal(calls, data, e)
		}
	}
	for _, tc := range []struct {
		status   int
		code     string
		attempts int
	}{
		{401, "AUTH_REQUIRED", 1}, {403, "AUTH_REQUIRED", 1}, {302, "AUTH_REQUIRED", 1}, {429, "RATE_LIMITED", 1}, {404, "HTTP_ERROR", 1}, {502, "HTTP_ERROR", 3}, {206, "INCOMPLETE_RESPONSE", 3}, {503, "HTTP_ERROR", 1},
	} {
		calls := 0
		c := offline(t, func(*http.Request) (*http.Response, error) {
			calls++
			r := responseFor(tc.status, "secret")
			if tc.status == 503 || tc.status == 429 {
				r.Header.Set("Retry-After", "12")
			}
			return r, nil
		})
		_, e := c.private("/mybots")
		if calls != tc.attempts || ErrorCode(e) != tc.code {
			t.Fatal(tc, calls, e)
		}
		if tc.status == 429 && ErrorInfo(e)["retry_after"] != 12 {
			t.Fatal(e)
		}
	}
}
func TestWriteOnce(t *testing.T) {
	for _, scenario := range []string{"eof", "status", "short", "partial", "large", "range", "429"} {
		calls := 0
		c := offline(t, func(r *http.Request) (*http.Response, error) {
			calls++
			if r.Method != "POST" || r.GetBody != nil || r.Header.Get("Origin") != Site {
				t.Fatal("invalid write")
			}
			out := responseFor(200, "secret")
			switch scenario {
			case "eof":
				return nil, io.EOF
			case "status":
				out.StatusCode = 503
			case "short":
				out.Header.Set("Content-Length", "200")
			case "partial":
				out.StatusCode = 206
			case "large":
				return responseFor(200, strings.Repeat("a", 50)), nil
			case "range":
				out.Header.Set("Content-Range", "bytes 1-7/8")
			case "429":
				out.StatusCode = 429
			}
			return out, nil
		})
		_, e := c.exchange(request{path: "/mybots/create", data: []byte("secret"), private: true, limit: 10})
		expected := "WRITE_UNKNOWN"
		if scenario == "429" {
			expected = "RATE_LIMITED"
		}
		if calls != 1 || ErrorCode(e) != expected || strings.Contains(e.Error(), "secret") {
			t.Fatal(scenario, calls, e)
		}
	}
}
func TestSession(t *testing.T) {
	c := offline(t, nil)
	c.Cookie = ""
	if _, e := c.Credentials(); ErrorCode(e) != "AUTH_REQUIRED" {
		t.Fatal(e)
	}
	if _, e := c.accountDirectory("bot", testAccount); e != nil {
		t.Fatal(e)
	}
	p := c.SessionFile()
	if e := SaveProtected(p, []byte("sid=demo")); e != nil {
		t.Fatal(e)
	}
	if data, _ := os.ReadFile(p); runtime.GOOS == "windows" && bytes.Contains(data, []byte("demo")) {
		t.Fatal("DPAPI was not used")
	}
	if v, e := c.Credentials(); v != "sid=demo" || e != nil {
		t.Fatal(e)
	}
	c.Cookie = ""
	t.Setenv("BOTZONE_COOKIE", "sid=external")
	if v, e := c.Credentials(); v != "sid=external" || e != nil {
		t.Fatal(e)
	}
	if v, e := c.Status(true); e != nil || v["external"] != true || v["saved"] != false {
		t.Fatal(v, e)
	}
	if _, e := os.Stat(p); !os.IsNotExist(e) {
		t.Fatal("logout failed")
	}
	if e := os.WriteFile(p, make([]byte, 70000), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := ReadSecret(p); e == nil {
		t.Fatal("oversized secret")
	}
	if runtime.GOOS == "windows" {
		t.Setenv("LOCALAPPDATA", "C:\\#!Sandbox.TEST")
		if o, e := c.Status(false); e != nil || o["profile_redirected"] != true {
			t.Fatal(o, e)
		}
		if _, e := c.Status(true); ErrorCode(e) != "WINDOWS_PROFILE_REDIRECTED" {
			t.Fatal(e)
		}
		if _, e := c.accountDirectory("bot", testAccount); ErrorCode(e) != "WINDOWS_PROFILE_REDIRECTED" {
			t.Fatal(e)
		}
	} else {
		if e := os.Chmod(p, 0644); e != nil {
			t.Fatal(e)
		}
		if _, e := ReadSecret(p); e == nil {
			t.Fatal("permissive credentials")
		}
		if e := os.Chmod(c.Home, 0775); e != nil {
			t.Fatal(e)
		}
		if e := SaveProtected(p, []byte("demo")); e == nil {
			t.Fatal("permissive directory")
		}
	}
}
func TestLoginAndIdentity(t *testing.T) {
	c := offline(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/login" {
			if r.Header.Get("Cookie") != "" {
				t.Fatal("login must not use stored credentials")
			}
			out := responseFor(200, "{\"success\":true}")
			out.Header.Add("Set-Cookie", "sid=verified; Path=/; Secure")
			return out, nil
		}
		if r.Header.Get("Cookie") != "sid=verified" {
			t.Fatal("unexpected session")
		}
		return responseFor(200, listingHTML()), nil
	})
	info, e := c.Login("example@example.invalid", "synthetic")
	if e != nil || info["account_id"] != testAccount {
		t.Fatal(info, e)
	}
	if _, _, e := c.listing(testOther); e == nil {
		t.Fatal("account mismatch")
	}
	if _, e := account(listingHTML() + "<a href='/user/" + testOther + "'>x</a>"); e == nil {
		t.Fatal("ambiguous identity")
	}
	if _, e := checkCookie("x=y\r\nLocation: val"); e == nil {
		t.Fatal("invalid cookie")
	}
	for _, p := range []string{"//bad", "/a\\b", "/a#b", "bad", "/a\r\n"} {
		if _, e := c.post(p, url.Values{}); e == nil {
			t.Fatal(p)
		}
	}
}
