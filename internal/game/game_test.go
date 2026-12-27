package game

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// gameDetails wraps test content in a game page with a ranking link and stray text.
func gameDetails(body string) string {
	return `<a href="/game/ranklist/` + testsite.Game + `">board</a>` +
		`<div style="min-height:400px">` + body + `</div>outside`
}

// wikiTitle builds a rule link for testing wiki selection.
func wikiTitle(s string) string {
	return `<a href="http://wiki.botzone.org.cn/index.php?title=` + s + `">Wiki</a>`
}

// TestGameCatalog checks player ranges and rejects partial game names.
func TestGameCatalog(t *testing.T) {
	client := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "" || r.URL.Path != "/games" {
			t.Fatal("unexpected request")
		}
		return testsite.Response(200, testsite.GameTable), nil
	})
	rows, err := catalog(client)
	if err != nil || len(rows) != 2 || rows[1]["max_players"] != 4 {
		t.Fatal(rows, err)
	}
	for _, s := range []string{"亚马逊棋", "amAZons", "Ａma zons", testsite.Game} {
		game, err := resolve(rows, s)
		if err != nil || game["game_id"] != testsite.Game {
			t.Fatal(game, err)
		}
	}
	for _, s := range []string{"", "棋", "Amazons2", "Am"} {
		if _, err := resolve(rows, s); err == nil {
			t.Fatal(s)
		}
	}
}

// TestWiki checks redirect targets, example formatting and fallback rules.
func TestWiki(t *testing.T) {
	final := "Amazons/zh-cn"
	status := http.StatusOK
	body := "<script>discard</script><div id='toc'><div>skip</div></div>" +
		"<h2>交互<span class='mw-editsection'>edit</span></h2>" +
		"<pre>  x &lt; y\n\n\n<span>    next()</span>\n</pre>"
	detail := wikiTitle("Amazons/en") + wikiTitle("Amazons") + wikiTitle("Bot")
	client := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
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
	out, err := Query(client, "rules", "亚马逊棋")
	expectedText := "交互\n  x < y\n\n\n    next()\n"
	if err != nil || out["text"] != expectedText || !strings.Contains(out.String("source"), "%2Fzh-cn") {
		t.Fatal(out, err)
	}
	for _, s := range []string{"Ataxx", "Amazons2", "", "Amazons/Other"} {
		final = s
		if _, err := Query(client, "rules", testsite.Game); err == nil {
			t.Fatal(s)
		}
		out, err := Query(client, "info", testsite.Game)
		if err != nil || out["warning"] == nil || out["wiki"] != nil {
			t.Fatal(out, err)
		}
	}
	final = "Amazons"
	for _, s := range []string{"<pre>begin", "<div id='toc'><div>index</div>", ""} {
		body = s
		if _, err := Query(client, "rules", testsite.Game); err == nil {
			t.Fatal(s)
		}
	}
	status = 429
	if _, err := Query(client, "rules", testsite.Game); bz.ErrorCode(err) != "RATE_LIMITED" {
		t.Fatal(err)
	}
	for _, s := range []string{wikiTitle("Other"), "规则请见" + wikiTitle("Bot"), "ENOENT", "<div>truncated"} {
		detail = s
		if _, err := Query(client, "rules", testsite.Game); err == nil {
			t.Fatal(s)
		}
	}
	detail = "<p>按" + wikiTitle("Bot") + "格式输入。</p><pre>" + wikiTitle("Bot") + "</pre>"
	out, err = Query(client, "rules", testsite.Game)
	if err != nil || out["text"] != "按Wiki格式输入。\nWiki" {
		t.Fatal(out, err)
	}
}

// TestGameJudge checks authenticated access and rejects unavailable or binary source.
func TestGameJudge(t *testing.T) {
	data := `{"success":true,"message":"code"}`
	client := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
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
	out, err := Query(client, "judge", testsite.Game)
	if err != nil || out["code"] != "code" {
		t.Fatal(out, err)
	}
	for _, s := range []string{
		`{"success":false,"message":"private"}`,
		`{"success":true,"binary":true}`,
		"html",
		`{"success":true,"message":null}`,
	} {
		data = s
		if _, err := Query(client, "judge", testsite.Game); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal(err)
		}
	}
}

// TestArticleText keeps formatting in code samples while filtering surrounding
// navigation and standalone links from a game's description.
func TestArticleText(t *testing.T) {
	body := "<h2>Rules</h2><p>" + wikiTitle("Amazons") + "</p>" +
		"<p>See " + wikiTitle("Amazons") + " for examples.</p>" +
		"<pre>  one<br>    two\r\n\r\n  three</pre>"
	page, err := readArticle(gameDetails(body), false)
	want := "Rules\nSee Wiki for examples.\n  one\n    two\n\n  three"
	if err != nil || page.text != want || !page.games[testsite.Game] {
		t.Fatalf("article text %q, want %q, err %v", page.text, want, err)
	}
}
