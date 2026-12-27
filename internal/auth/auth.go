// Package auth manages local sessions and verifies the signed-in Botzone account.
package auth

import (
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
)

// sessionSources reads local session metadata without fetching the credentials.
func sessionSources(client *bz.Client) bz.Object {
	info, err := os.Lstat(client.SessionFile())
	_, external := os.LookupEnv("BOTZONE_COOKIE")
	return bz.Object{
		"saved":         client.Home != "" && err == nil && info.Mode().IsRegular(),
		"external":      external,
		"authenticated": nil,
	}
}

// Status inspects local session sources without changing them or going online.
// Use Identity to verify the signed-in account.
func Status(client *bz.Client) bz.Object {
	status := sessionSources(client)
	status["profile_redirected"] = bz.Redirected()
	return status
}

// Logout clears the saved session and its in-memory copy. An environment
// override remains available to the next command.
func Logout(client *bz.Client) (bz.Object, error) {
	if err := client.CheckProfilePath(); err != nil {
		return nil, err
	}
	if err := bz.RemoveFile(client.SessionFile()); err != nil {
		return nil, err
	}
	client.Cookie = ""
	return sessionSources(client), nil
}

// Identity verifies the active session online and returns the signed-in account ID.
func Identity(client *bz.Client) (bz.Object, error) {
	_, accountID, err := client.Listing("")
	if err != nil {
		return nil, err
	}
	return bz.Object{"authenticated": true, "account_id": accountID}, nil
}

// Login verifies the new session against the Bot listing before replacing
// either the saved session or the one in use by the caller.
func Login(client *bz.Client, email, password string) (bz.Object, error) {
	if err := client.CheckProfilePath(); err != nil {
		return nil, err
	}
	if _, external := os.LookupEnv("BOTZONE_COOKIE"); external {
		return nil, bz.Invalid("BOTZONE_COOKIE takes precedence. Unset it in this terminal before signing in.")
	}
	if email == "" || password == "" {
		return nil, bz.AuthRequired("authenticate")
	}
	form := url.Values{"email": {email}, "password": {password}}
	resp, err := client.Exchange(bz.Request{
		Path:  "/login",
		Data:  []byte(form.Encode()),
		Login: true,
	})
	if err != nil {
		return nil, err
	}
	data, err := bz.ParseObject(resp.Body)
	if err != nil || (data["success"] != true && data.Int("success") != 1) {
		return nil, bz.AuthRequired("authenticate")
	}
	cookie, err := sessionCookie(resp.Header)
	if err != nil {
		return nil, err
	}

	probe := *client
	probe.Cookie = cookie
	identity, err := Identity(&probe)
	if err != nil {
		return nil, err
	}
	if err := bz.SaveProtected(client.SessionFile(), []byte(cookie)); err != nil {
		return nil, err
	}
	client.Cookie = cookie
	return identity, nil
}

// sessionCookie lets the cookie jar apply domain, path and expiry rules.
// Only cookies that would be sent to /mybots can identify the account.
func sessionCookie(header http.Header) (string, error) {
	jar, _ := cookiejar.New(nil)
	loginURL, _ := url.Parse(bz.Site + "/login")
	jar.SetCookies(loginURL, (&http.Response{Header: header}).Cookies())
	req, _ := http.NewRequest(http.MethodGet, bz.Site+"/mybots", nil)
	for _, cookie := range jar.Cookies(req.URL) {
		req.AddCookie(cookie)
	}
	return bz.CheckCookie(req.Header.Get("Cookie"))
}
