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

// TestSession checks credential protection, environment overrides and local logout.
func TestSession(t *testing.T) {
	client := testsite.Offline(t, nil)
	client.Cookie = ""
	if _, err := client.Credentials(); bz.ErrorCode(err) != "AUTH_REQUIRED" {
		t.Fatal(err)
	}
	if _, err := client.AccountDirectory("bot", testsite.Account); err != nil {
		t.Fatal(err)
	}
	path := client.SessionFile()
	if err := bz.SaveProtected(path, []byte("sid=demo")); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); runtime.GOOS == "windows" && bytes.Contains(data, []byte("demo")) {
		t.Fatal("DPAPI was not used")
	}
	if cookie, err := client.Credentials(); cookie != "sid=demo" || err != nil {
		t.Fatal(err)
	}
	client.Cookie = ""
	t.Setenv("BOTZONE_COOKIE", "sid=external")
	if cookie, err := client.Credentials(); cookie != "sid=external" || err != nil {
		t.Fatal(err)
	}
	client.Cookie = "sid=memory"
	if status := Status(client); status["saved"] != true || client.Cookie != "sid=memory" {
		t.Fatal("status changed the session")
	}
	if status, err := Logout(client); err != nil || client.Cookie != "" || status["external"] != true || status["saved"] != false {
		t.Fatal(status, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("logout failed")
	}
	if err := os.WriteFile(path, make([]byte, 70000), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := bz.ReadSecret(path); err == nil {
		t.Fatal("oversized secret")
	}
	if runtime.GOOS == "windows" {
		t.Setenv("LOCALAPPDATA", "C:\\#!Sandbox.TEST")
		if status := Status(client); status["profile_redirected"] != true {
			t.Fatal(status)
		}
		if _, err := Logout(client); bz.ErrorCode(err) != "WINDOWS_PROFILE_REDIRECTED" {
			t.Fatal(err)
		}
		if _, err := client.AccountDirectory("bot", testsite.Account); bz.ErrorCode(err) != "WINDOWS_PROFILE_REDIRECTED" {
			t.Fatal(err)
		}
	} else {
		if err := os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := bz.ReadSecret(path); err == nil {
			t.Fatal("permissive credentials")
		}
		if err := os.Chmod(client.Home, 0775); err != nil {
			t.Fatal(err)
		}
		if err := bz.SaveProtected(path, []byte("demo")); err == nil {
			t.Fatal("permissive directory")
		}
	}
}

// TestLoginAndIdentity checks that only the new session identifies the account.
func TestLoginAndIdentity(t *testing.T) {
	client := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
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
	info, err := Login(client, "example@example.invalid", "synthetic")
	if err != nil || info["account_id"] != testsite.Account {
		t.Fatal(info, err)
	}
	if _, _, err := client.Listing(testsite.Other); err == nil {
		t.Fatal("account mismatch")
	}
	if _, err := bz.Account(testsite.ListingHTML() + "<a href='/user/" + testsite.Other + "'>x</a>"); err == nil {
		t.Fatal("ambiguous identity")
	}
	if _, err := bz.CheckCookie("x=y\r\nLocation: val"); err == nil {
		t.Fatal("invalid cookie")
	}
	for _, path := range []string{"//bad", "/a\\b", "/a#b", "bad", "/a\r\n"} {
		if _, err := client.Post(path, url.Values{}); err == nil {
			t.Fatal(path)
		}
	}
}

// TestUnverifiedLoginPreservesSession checks the old cookie in memory and on disk.
func TestUnverifiedLoginPreservesSession(t *testing.T) {
	client := testsite.Offline(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/login" {
			resp := testsite.Response(http.StatusOK, `{"success":1}`)
			resp.Header.Add("Set-Cookie", "sid=new; Path=/; Secure")
			return resp, nil
		}
		if req.URL.Path != "/mybots" || req.Header.Get("Cookie") != "sid=new" {
			t.Fatal("expected account verification with the new cookie")
		}
		return testsite.Response(http.StatusUnauthorized, ""), nil
	})
	original := client.Cookie
	if err := bz.SaveProtected(client.SessionFile(), []byte(original)); err != nil {
		t.Fatal(err)
	}
	if _, err := Login(client, "example@example.invalid", "synthetic"); bz.ErrorCode(err) != "AUTH_REQUIRED" {
		t.Fatal(err)
	}
	saved, err := bz.ReadSecret(client.SessionFile())
	if err != nil || string(saved) != original || client.Cookie != original {
		t.Fatal("failed login replaced the previous session")
	}
}
