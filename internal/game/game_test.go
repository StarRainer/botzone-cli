package game

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

func gameDetails(body string) string {
	return `<a href="/game/ranklist/` + testsite.Game + `">board</a><div style="min-height:400px">` + body + `</div>outside`
}

func wikiTitle(s string) string {
	return `<a href="http://wiki.botzone.org.cn/index.php?title=` + s + `">Wiki</a>`
}

func TestGameCatalog(t *testing.T) {
	c := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "" || r.URL.Path != "/games" {
			t.Fatal("unexpected request")
		}
		return testsite.Response(200, testsite.GameTable), nil
	})
	rows, e := catalog(c)
	if e != nil || len(rows) != 2 || rows[1]["max_players"] != 4 {
		t.Fatal(rows, e)
	}
	for _, s := range []string{"亚马逊棋", "amAZons", "Ａma zons", testsite.Game} {
		g, e := resolve(rows, s)
		if e != nil || g["game_id"] != testsite.Game {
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
	c := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "" {
			t.Fatal("unexpected login")
		}
		switch r.URL.Path {
		case "/games":
			return testsite.Response(200, testsite.GameTable), nil
		case "/game/Amazons":
			return testsite.Response(200, gameDetails(detail)), nil
		case "/api.php":
			if r.URL.Host != "wiki.botzone.org.cn" || r.URL.Query().Get("page") != "Amazons" {
				t.Fatal("unexpected wiki target")
			}
			raw, _ := json.Marshal(bz.Object{"parse": bz.Object{"title": final, "text": bz.Object{"*": body}}})
			return testsite.Response(status, string(raw)), nil
		}
		t.Fatal("unexpected path")
		return nil, nil
	})
	out, e := Query(c, "rules", "亚马逊棋")
	if e != nil || out["text"] != "交互\n  x < y\n\n\n    next()\n" || !strings.Contains(out.String("source"), "%2Fzh-cn") {
		t.Fatal(out, e)
	}
	for _, s := range []string{"Ataxx", "Amazons2", "", "Amazons/Other"} {
		final = s
		if _, e := Query(c, "rules", testsite.Game); e == nil {
			t.Fatal(s)
		}
		out, e := Query(c, "info", testsite.Game)
		if e != nil || out["warning"] == nil || out["wiki"] != nil {
			t.Fatal(out, e)
		}
	}
	final = "Amazons"
	for _, s := range []string{"<pre>begin", "<div id='toc'><div>index</div>", ""} {
		body = s
		if _, e := Query(c, "rules", testsite.Game); e == nil {
			t.Fatal(s)
		}
	}
	status = 429
	if _, e := Query(c, "rules", testsite.Game); bz.ErrorCode(e) != "RATE_LIMITED" {
		t.Fatal(e)
	}
	for _, s := range []string{wikiTitle("Other"), "规则请见" + wikiTitle("Bot"), "ENOENT", "<div>truncated"} {
		detail = s
		if _, e := Query(c, "rules", testsite.Game); e == nil {
			t.Fatal(s)
		}
	}
	detail = "<p>按" + wikiTitle("Bot") + "格式输入。</p><pre>" + wikiTitle("Bot") + "</pre>"
	out, e = Query(c, "rules", testsite.Game)
	if e != nil || out["text"] != "按Wiki格式输入。\nWiki" {
		t.Fatal(out, e)
	}
}

func TestGameJudge(t *testing.T) {
	data := `{"success":true,"message":"code"}`
	c := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/games" {
			return testsite.Response(200, testsite.GameTable), nil
		}
		if r.Header.Get("Cookie") == "" {
			t.Fatal("missing session")
		}
		if r.URL.Path == "/mybots" {
			return testsite.Response(200, testsite.ListingHTML()), nil
		}
		if r.URL.RequestURI() != "/game/viewsrc/?game="+testsite.Game+"&typ=judge" {
			t.Fatal("unexpected judge path")
		}
		return testsite.Response(200, data), nil
	})
	out, e := Query(c, "judge", testsite.Game)
	if e != nil || out["code"] != "code" {
		t.Fatal(out, e)
	}
	for _, s := range []string{`{"success":false,"message":"private"}`, `{"success":true,"binary":true}`, "html", `{"success":true,"message":null}`} {
		data = s
		if _, e := Query(c, "judge", testsite.Game); e == nil || strings.Contains(e.Error(), "private") {
			t.Fatal(e)
		}
	}
}
