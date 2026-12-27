package auth

import (
	"bytes"

	"net/http"
	"net/url"
	"os"
	"runtime"

	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

func TestSession(t *testing.T) {
	c := testsite.Offline(t, nil)
	c.Cookie = ""
	if _, e := c.Credentials(); bz.ErrorCode(e) != "AUTH_REQUIRED" {
		t.Fatal(e)
	}
	if _, e := c.AccountDirectory("bot", testsite.Account); e != nil {
		t.Fatal(e)
	}
	p := c.SessionFile()
	if e := bz.SaveProtected(p, []byte("sid=demo")); e != nil {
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
	if v, e := Status(c, true); e != nil || v["external"] != true || v["saved"] != false {
		t.Fatal(v, e)
	}
	if _, e := os.Stat(p); !os.IsNotExist(e) {
		t.Fatal("logout failed")
	}
	if e := os.WriteFile(p, make([]byte, 70000), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := bz.ReadSecret(p); e == nil {
		t.Fatal("oversized secret")
	}
	if runtime.GOOS == "windows" {
		t.Setenv("LOCALAPPDATA", "C:\\#!Sandbox.TEST")
		if o, e := Status(c, false); e != nil || o["profile_redirected"] != true {
			t.Fatal(o, e)
		}
		if _, e := Status(c, true); bz.ErrorCode(e) != "WINDOWS_PROFILE_REDIRECTED" {
			t.Fatal(e)
		}
		if _, e := c.AccountDirectory("bot", testsite.Account); bz.ErrorCode(e) != "WINDOWS_PROFILE_REDIRECTED" {
			t.Fatal(e)
		}
	} else {
		if e := os.Chmod(p, 0644); e != nil {
			t.Fatal(e)
		}
		if _, e := bz.ReadSecret(p); e == nil {
			t.Fatal("permissive credentials")
		}
		if e := os.Chmod(c.Home, 0775); e != nil {
			t.Fatal(e)
		}
		if e := bz.SaveProtected(p, []byte("demo")); e == nil {
			t.Fatal("permissive directory")
		}
	}
}

func TestLoginAndIdentity(t *testing.T) {
	c := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/login" {
			if r.Header.Get("Cookie") != "" {
				t.Fatal("login must not use stored credentials")
			}
			out := testsite.Response(200, "{\"success\":true}")
			out.Header.Add("Set-Cookie", "sid=verified; Path=/; Secure")
			return out, nil
		}
		if r.Header.Get("Cookie") != "sid=verified" {
			t.Fatal("unexpected session")
		}
		return testsite.Response(200, testsite.ListingHTML()), nil
	})
	info, e := Login(c, "example@example.invalid", "synthetic")
	if e != nil || info["account_id"] != testsite.Account {
		t.Fatal(info, e)
	}
	if _, _, e := c.Listing(testsite.Other); e == nil {
		t.Fatal("account mismatch")
	}
	if _, e := bz.Account(testsite.ListingHTML() + "<a href='/user/" + testsite.Other + "'>x</a>"); e == nil {
		t.Fatal("ambiguous identity")
	}
	if _, e := bz.CheckCookie("x=y\r\nLocation: val"); e == nil {
		t.Fatal("invalid cookie")
	}
	for _, p := range []string{"//bad", "/a\\b", "/a#b", "bad", "/a\r\n"} {
		if _, e := c.Post(p, url.Values{}); e == nil {
			t.Fatal(p)
		}
	}
}
