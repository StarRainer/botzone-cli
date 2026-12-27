package auth

import (
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
)

func Status(c *bz.Client, logout bool) (bz.Object, error) {
	p := c.SessionFile()
	if logout {
		if e := c.Persistent(); e != nil {
			return nil, e
		}
		if e := bz.RemoveFile(p); e != nil {
			return nil, e
		}
		c.Cookie = ""
	}
	f, e := os.Lstat(p)
	_, external := os.LookupEnv("BOTZONE_COOKIE")
	o := bz.Object{"saved": c.Home != "" && e == nil && f.Mode().IsRegular(), "external": external, "authenticated": nil}
	if !logout {
		o["profile_redirected"] = bz.Redirected()
	}
	return o, nil
}

func Identity(c *bz.Client) (bz.Object, error) {
	_, id, e := c.Listing("")
	if e != nil {
		return nil, e
	}
	return bz.Object{"authenticated": true, "account_id": id}, nil
}

func Login(c *bz.Client, email, password string) (bz.Object, error) {
	if e := c.Persistent(); e != nil {
		return nil, e
	}
	if _, external := os.LookupEnv("BOTZONE_COOKIE"); external {
		return nil, bz.Invalid("BOTZONE_COOKIE takes precedence. Unset it in this terminal before signing in.")
	}
	if email == "" || password == "" {
		return nil, bz.AuthRequired("authenticate")
	}
	form := url.Values{"email": {email}, "password": {password}}
	r, err := c.Exchange(bz.Request{Path: "/login", Data: []byte(form.Encode()), Login: true})
	if err != nil {
		return nil, err
	}
	data, err := bz.ParseObject(r.Body)
	if err != nil || data["success"] != true && data.Int("success") != 1 {
		return nil, bz.AuthRequired("authenticate")
	}
	jar, _ := cookiejar.New(nil)
	loginURL, _ := url.Parse(bz.Site + "/login")
	jar.SetCookies(loginURL, (&http.Response{Header: r.Header}).Cookies())
	req, _ := http.NewRequest(http.MethodGet, bz.Site+"/mybots", nil)
	for _, cookie := range jar.Cookies(req.URL) {
		req.AddCookie(cookie)
	}
	cookie, e := bz.CheckCookie(req.Header.Get("Cookie"))
	if e != nil {
		return nil, e
	}
	probe := *c
	probe.Cookie = cookie
	identity, e := Identity(&probe)
	if e != nil {
		return nil, e
	}
	if e = bz.SaveProtected(c.SessionFile(), []byte(cookie)); e != nil {
		return nil, e
	}
	c.Cookie = cookie
	return identity, nil
}
