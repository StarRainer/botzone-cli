package botzone

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

const gameTable = `<table><tr><td itemprop="name">Amazons (亚马逊棋)</td><td itemprop="numberOfPlayers">2</td><td><a href="/game/ranklist/` + testGame + `">rank</a></td></tr>
<tr><td itemprop="name">Other (其他棋)</td><td itemprop="numberOfPlayers">2 - 4</td><td><a href="/game/ranklist/` + testOther + `">rank</a></td></tr></table>`

func gameDetails(body string) string {
	return `<a href="/game/ranklist/` + testGame + `">board</a><div style="min-height:400px">` + body + `</div>outside`
}
func wikiTitle(s string) string {
	return `<a href="http://wiki.botzone.org.cn/index.php?title=` + s + `">Wiki</a>`
}
func TestGameCatalog(t *testing.T) {
	c := offline(t, func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "" || r.URL.Path != "/games" {
			t.Fatal("unexpected request")
		}
		return responseFor(200, gameTable), nil
	})
	rows, e := c.catalog()
	if e != nil || len(rows) != 2 || rows[1]["max_players"] != 4 {
		t.Fatal(rows, e)
	}
	for _, s := range []string{"亚马逊棋", "amAZons", "Ａma zons", testGame} {
		g, e := resolve(rows, s)
		if e != nil || g["game_id"] != testGame {
			t.Fatal(g, e)
		}
	}
	for _, s := range []string{"", "棋", "Amazons2", "Am"} {
		if _, e := resolve(rows, s); e == nil {
			t.Fatal(s)
		}
	}
}
func TestWiki(t *testing.T) {
	final, body, status := "Amazons/zh-cn", "<script>discard</script><div id='toc'><div>skip</div></div><h2>交互<span class='mw-editsection'>edit</span></h2><pre>  x &lt; y\n\n\n<span>    next()</span>\n</pre>", 200
	detail := wikiTitle("Amazons/en") + wikiTitle("Amazons") + wikiTitle("Bot")
	c := offline(t, func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "" {
			t.Fatal("unexpected login")
		}
		switch r.URL.Path {
		case "/games":
			return responseFor(200, gameTable), nil
		case "/game/Amazons":
			return responseFor(200, gameDetails(detail)), nil
		case "/api.php":
			if r.URL.Host != "wiki.botzone.org.cn" || r.URL.Query().Get("page") != "Amazons" {
				t.Fatal("unexpected wiki target")
			}
			raw, _ := json.Marshal(Object{"parse": Object{"title": final, "text": Object{"*": body}}})
			return responseFor(status, string(raw)), nil
		}
		t.Fatal("unexpected path")
		return nil, nil
	})
	out, e := c.Game("rules", "亚马逊棋")
	if e != nil || out["text"] != "交互\n  x < y\n\n\n    next()\n" || !strings.Contains(out.String("source"), "%2Fzh-cn") {
		t.Fatal(out, e)
	}
	for _, s := range []string{"Ataxx", "Amazons2", "", "Amazons/Other"} {
		final = s
		if _, e := c.Game("rules", testGame); e == nil {
			t.Fatal(s)
		}
		out, e := c.Game("info", testGame)
		if e != nil || out["warning"] == nil || out["wiki"] != nil {
			t.Fatal(out, e)
		}
	}
	final = "Amazons"
	for _, s := range []string{"<pre>begin", "<div id='toc'><div>index</div>", ""} {
		body = s
		if _, e := c.Game("rules", testGame); e == nil {
			t.Fatal(s)
		}
	}
	status = 429
	if _, e := c.Game("rules", testGame); ErrorCode(e) != "RATE_LIMITED" {
		t.Fatal(e)
	}
	for _, s := range []string{wikiTitle("Other"), "规则请见" + wikiTitle("Bot"), "ENOENT", "<div>truncated"} {
		detail = s
		if _, e := c.Game("rules", testGame); e == nil {
			t.Fatal(s)
		}
	}
	detail = "<p>按" + wikiTitle("Bot") + "格式输入。</p><pre>" + wikiTitle("Bot") + "</pre>"
	out, e = c.Game("rules", testGame)
	if e != nil || out["text"] != "按Wiki格式输入。\nWiki" {
		t.Fatal(out, e)
	}
}
func TestGameJudge(t *testing.T) {
	data := `{"success":true,"message":"code"}`
	c := offline(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/games" {
			return responseFor(200, gameTable), nil
		}
		if r.Header.Get("Cookie") == "" {
			t.Fatal("missing session")
		}
		if r.URL.Path == "/mybots" {
			return responseFor(200, listingHTML()), nil
		}
		if r.URL.RequestURI() != "/game/viewsrc/?game="+testGame+"&typ=judge" {
			t.Fatal("unexpected judge path")
		}
		return responseFor(200, data), nil
	})
	out, e := c.Game("judge", testGame)
	if e != nil || out["code"] != "code" {
		t.Fatal(out, e)
	}
	for _, s := range []string{`{"success":false,"message":"private"}`, `{"success":true,"binary":true}`, "html", `{"success":true,"message":null}`} {
		data = s
		if _, e := c.Game("judge", testGame); e == nil || strings.Contains(e.Error(), "private") {
			t.Fatal(e)
		}
	}
}
