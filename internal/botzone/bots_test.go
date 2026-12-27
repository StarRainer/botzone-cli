package botzone

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func encode(v any) string {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return string(b)
}
func botDoc() Object {
	return Object{"success": true, "bot": Object{"_id": testBot, "name": "Demo", "desc": "test", "deleted": false, "user": Object{"name": "Alice", "_id": testAccount}, "game": Object{"_id": testGame, "name": "Amazons"}, "ranked": true, "score": 1100, "simpleio": true, "enable_keep_running": false, "opensource": true, "extension": "rs", "versions": []any{Object{"_id": testOther, "disabled": false}, Object{"_id": testVersion, "disabled": false}}}}
}
func ownedHTML() string {
	return listingHTML() + `<a class="botlistitem"><h4></h4></a><a class="botlistitem" data-botid="` + testBot + `" data-gameid="` + testGame + `" data-opensrc="true" data-simpleio="true" data-enablekeeprunning="false" data-ext="rs"><h4>Demo</h4><p class="botdesc">test</p><p class="botversion"><span>1</span></p></a>`
}
func sourceResponse(vid, text string) *http.Response {
	r := responseFor(200, text)
	r.Header.Set("Content-Disposition", fmt.Sprintf("attachment; filename=%s.rs", vid))
	return r
}
func TestBotVersions(t *testing.T) {
	d := botDoc()
	c := offline(t, func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "" {
			t.Fatal("unexpected private access")
		}
		switch r.URL.Path {
		case "/account/" + testAccount:
			return responseFor(200, ownedHTML()), nil
		case "/games":
			return responseFor(200, gameTable), nil
		case "/mybots/detail/" + testBot:
			return responseFor(200, encode(d)), nil
		}
		t.Fatalf("unexpected %s", r.URL.Path)
		return nil, nil
	})
	bots, e := c.Bots(testAccount, "亚马逊棋", "Ｄemo")
	if e != nil || len(bots["bots"].([]Object)) != 1 {
		t.Fatal(bots, e)
	}
	latest, e := c.BotInfo(testBot, "", false)
	if e != nil || latest["version_id"] != testVersion || latest["version"] != 1 {
		t.Fatal(latest, e)
	}
	for _, q := range []string{"1", "latest", testVersion} {
		obj, e := c.BotInfo(testBot, q, true)
		if e != nil || len(versions(obj)) != 1 || versions(obj)[0]["version"] != 1 {
			t.Fatal(obj, e)
		}
	}
	for _, v := range []string{testBot, testOther, "invalid"} {
		AsObject(d.Map("bot").List("versions")[1])["_id"] = v
		if _, e = c.BotInfo(testBot, "", true); e == nil {
			t.Fatal("bad version")
		}
	}
	if _, e := inventory(strings.ReplaceAll(ownedHTML(), testBot, "")); e == nil {
		t.Fatal("bad listing")
	}
}
func TestSourceAndExport(t *testing.T) {
	d := botDoc()
	incorrect := false
	c := offline(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/mybots":
			return responseFor(200, ownedHTML()), nil
		case "/mybots/detail/" + testBot:
			return responseFor(200, encode(d)), nil
		case "/mybots/viewsrc/" + testBot + "/0":
			return sourceResponse(testOther, "old\n"), nil
		case "/mybots/viewsrc/" + testBot + "/1":
			if incorrect {
				return sourceResponse(testOther, "wrong"), nil
			}
			return sourceResponse(testVersion, "new\n"), nil
		}
		t.Fatal("unexpected path")
		return nil, nil
	})
	dir := t.TempDir()
	out, e := c.Source(testBot, "0", "latest", "", false)
	if e != nil || out["diff"] != "--- v0\n+++ v1\n@@ -1 +1 @@\n-old\n+new" {
		t.Fatal(out, e)
	}
	if _, e = c.Source(testBot, "latest", "", "", true); e == nil {
		t.Fatal("private source to stdout")
	}
	path := filepath.Join(dir, "code")
	out, e = c.Source(testBot, "latest", "", path, true)
	if e != nil || out["code"] != nil || out["sha256"] != digest([]byte("new\n")) {
		t.Fatal(out, e)
	}
	if _, e = c.Source(testBot, "latest", "", path, true); e == nil {
		t.Fatal("overwrote file")
	}
	out, e = c.Export(testBot, dir, []string{"0", "1", "latest"}, true)
	if e != nil || len(out["files"].([]Object)) != 2 {
		t.Fatal(out, e)
	}
	if _, e = os.Stat(filepath.Join(dir, testBot, "v1.json")); e != nil {
		t.Fatal(e)
	}
	if _, e = c.Export(testBot, dir, []string{"all"}, true); e == nil {
		t.Fatal("reused directory")
	}
	incorrect = true
	if _, e = c.Source(testBot, "latest", "", "", false); e == nil {
		t.Fatal("wrong download")
	}
	d.Map("bot").Map("user")["_id"] = testOther
	if _, e = c.detailsForBot(testBot, true); e == nil {
		t.Fatal("wrong owner")
	}
}
