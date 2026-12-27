package localai

import (
	"net/http"
	"os"
	"strings"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// localEnv unsets the LocalAI account and key overrides for the duration of a test.
func localEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"BOTZONE_USER_ID", localKeyEnv} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
}

// TestOnlineKey checks single decoding and rejects ambiguous or misdirected URLs.
// It also checks that an account mismatch blocks key lookup and removal.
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
	out, err := CheckKey(c)
	if err != nil || out["key_source"] != "online" || out["available"] != true ||
		calls != 1 || strings.Contains(testsite.Encode(out), "ab%") {
		t.Fatal(out, err)
	}
	info, page, err := resolveLocalAI(c)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := localCredential(c, info, page, nil)
	if err != nil || secret != "ab%2F+" || calls != 2 {
		t.Fatal("single decode", err)
	}
	for _, bad := range []string{
		"", form + form,
		strings.Replace(form, link, "https://wrong.test"+link, 1),
		strings.Replace(form, testsite.Account, testsite.Bot, 1),
		strings.Replace(form, "frmLocalAIConfig", "other", 1),
		strings.Replace(form, "ab%252F%2B", "%2e%2e", 1),
		strings.Replace(form, link, link+`" href="`+link, 1),
	} {
		if _, err := onlineKey(testsite.Account, bad); err == nil || strings.Contains(err.Error(), "ab%") {
			t.Fatal("bad link")
		}
	}
	t.Setenv(localKeyEnv, "synthetic")
	t.Setenv("BOTZONE_USER_ID", testsite.Bot)
	if _, err := CheckKey(c); err == nil {
		t.Fatal("ignored mismatch")
	}
	if _, err := ConfigureKey(c, "", true, nil); err == nil {
		t.Fatal("removed another key")
	}
}

// TestSavedKeys checks account binding, key precedence and invalid local state.
// Renaming a saved key must not transfer it to another account.
func TestSavedKeys(t *testing.T) {
	localEnv(t)
	c := testsite.Offline(t, nil)
	c.Cookie = ""
	if _, err := CheckKey(c); err == nil {
		t.Fatal("missing account")
	}
	prompt := func(id string, save bool) (string, error) {
		if !save || id != testsite.Account {
			t.Fatal("bad prompt")
		}
		return "synthetic", nil
	}
	if _, err := ConfigureKey(c, testsite.Account, false, prompt); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{" ", ".", "..", "too-long-key", "line\n", "a\tb"} {
		if _, err := ConfigureKey(c, testsite.Account, false, func(string, bool) (string, error) { return bad, nil }); err == nil {
			t.Fatal("accepted malformed key")
		}
	}
	out, err := CheckKey(c)
	if err != nil || out["login_account"] != nil || out["key_source"] != "saved" || out["available"] != false {
		t.Fatal(err, out)
	}
	v, err := localCredential(c, out, "", nil)
	if err != nil || v != "synthetic" {
		t.Fatal("saved key lost")
	}
	if err = os.Rename(keyPath(c, testsite.Account), keyPath(c, testsite.Other)); err != nil {
		t.Fatal(err)
	}
	out, err = CheckKey(c)
	if err != nil || out["account_id"] != testsite.Other {
		t.Fatal(err, out)
	}
	if _, err = localCredential(c, out, "", nil); err == nil {
		t.Fatal("renamed key accepted")
	}
	t.Setenv(localKeyEnv, "temp")
	if _, err = CheckKey(c); err == nil {
		t.Fatal("implicit key override")
	}
	t.Setenv("BOTZONE_USER_ID", testsite.Other)
	if _, err = ConfigureKey(c, testsite.Other, false, nil); err == nil {
		t.Fatal("overwrote key")
	}
	if _, err = ConfigureKey(c, testsite.Other, true, nil); err != nil {
		t.Fatal(err)
	}
	out, err = CheckKey(c)
	if err != nil || out["key_source"] != "environment" {
		t.Fatal(out, err)
	}
	if err = os.WriteFile(c.SessionFile(), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = CheckKey(c); bz.ErrorCode(err) != "AUTH_REQUIRED" {
		t.Fatal("bad session should block", err)
	}
}
