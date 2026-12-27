package localai

import (
	"net/http"
	"os"
	"strings"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

func localEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"BOTZONE_USER_ID", localKeyEnv} {
		t.Setenv(key, "")
		if e := os.Unsetenv(key); e != nil {
			t.Fatal(e)
		}
	}
}

func TestOnlineKey(t *testing.T) {
	localEnv(t)
	link := "/api/" + testsite.Account + "/ab%252F%2B/localai"
	form := `<form id="frmLocalAIConfig"><a id="aConnectURL_localai" href="` + link + `"></a></form>`
	calls := 0
	c := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/mybots" || r.Method != "GET" {
			t.Fatal("Unexpected online key request")
		}
		return testsite.Response(200, testsite.ListingHTML()+form), nil
	})
	out, e := CheckKey(c)
	if e != nil || out["key_source"] != "online" || out["available"] != true || calls != 1 || strings.Contains(testsite.Encode(out), "ab%") {
		t.Fatal(out, e)
	}
	info, page, e := resolveLocalAI(c)
	if e != nil {
		t.Fatal(e)
	}
	secret, e := localCredential(c, info, page, nil)
	if e != nil || secret != "ab%2F+" || calls != 2 {
		t.Fatal("single decode", e)
	}
	for _, bad := range []string{"", form + form, strings.Replace(form, link, "https://wrong.test"+link, 1), strings.Replace(form, testsite.Account, testsite.Bot, 1), strings.Replace(form, "frmLocalAIConfig", "other", 1), strings.Replace(form, "ab%252F%2B", "%2e%2e", 1), strings.Replace(form, link, link+`" href="`+link, 1)} {
		if _, e := onlineKey(testsite.Account, bad); e == nil || strings.Contains(e.Error(), "ab%") {
			t.Fatal("bad link")
		}
	}
	t.Setenv(localKeyEnv, "synthetic")
	t.Setenv("BOTZONE_USER_ID", testsite.Bot)
	if _, e := CheckKey(c); e == nil {
		t.Fatal("ignored mismatch")
	}
	if _, e := ConfigureKey(c, "", true, nil); e == nil {
		t.Fatal("removed another key")
	}
}

func TestSavedKeys(t *testing.T) {
	localEnv(t)
	c := testsite.Offline(t, nil)
	c.Cookie = ""
	if _, e := CheckKey(c); e == nil {
		t.Fatal("missing account")
	}
	prompt := func(id string, save bool) (string, error) {
		if !save || id != testsite.Account {
			t.Fatal("bad prompt")
		}
		return "synthetic", nil
	}
	if _, e := ConfigureKey(c, testsite.Account, false, prompt); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{" ", ".", "..", "too-long-key", "line\n", "a\tb"} {
		if _, e := ConfigureKey(c, testsite.Account, false, func(string, bool) (string, error) { return bad, nil }); e == nil {
			t.Fatal("accepted malformed key")
		}
	}
	out, e := CheckKey(c)
	if e != nil || out["login_account"] != nil || out["key_source"] != "saved" || out["available"] != false {
		t.Fatal(e, out)
	}
	v, e := localCredential(c, out, "", nil)
	if e != nil || v != "synthetic" {
		t.Fatal("saved key lost")
	}
	if e = os.Rename(keyPath(c, testsite.Account), keyPath(c, testsite.Other)); e != nil {
		t.Fatal(e)
	}
	out, e = CheckKey(c)
	if e != nil || out["account_id"] != testsite.Other {
		t.Fatal(e, out)
	}
	if _, e = localCredential(c, out, "", nil); e == nil {
		t.Fatal("renamed key accepted")
	}
	t.Setenv(localKeyEnv, "temp")
	if _, e = CheckKey(c); e == nil {
		t.Fatal("implicit key override")
	}
	t.Setenv("BOTZONE_USER_ID", testsite.Other)
	if _, e = ConfigureKey(c, testsite.Other, false, nil); e == nil {
		t.Fatal("overwrote key")
	}
	if _, e = ConfigureKey(c, testsite.Other, true, nil); e != nil {
		t.Fatal(e)
	}
	out, e = CheckKey(c)
	if e != nil || out["key_source"] != "environment" {
		t.Fatal(out, e)
	}
	if e = os.WriteFile(c.SessionFile(), []byte("broken"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = CheckKey(c); bz.ErrorCode(e) != "AUTH_REQUIRED" {
		t.Fatal("bad session should block", e)
	}
}
