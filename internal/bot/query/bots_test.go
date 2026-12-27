package query

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// ownedHTML models an account page with one populated Bot row and an empty template
// row that the inventory parser must ignore.
func ownedHTML() string {
	return testsite.ListingHTML() +
		`<a class="botlistitem"><h4></h4></a>` +
		`<a class="botlistitem" data-botid="` + testsite.Bot + `" data-gameid="` + testsite.Game +
		`" data-opensrc="true" data-simpleio="true" data-enablekeeprunning="false" data-ext="rs">` +
		`<h4>Demo</h4><p class="botdesc">test</p><p class="botversion"><span>1</span></p></a>`
}

// TestBotVersions checks public filtering and version selection by number, ID and
// latest, including rejection of duplicate or invalid identifiers.
func TestBotVersions(t *testing.T) {
	d := testsite.BotDoc()
	c := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "" {
			t.Fatal("unexpected private access")
		}
		switch r.URL.Path {
		case "/account/" + testsite.Account:
			return testsite.Response(200, ownedHTML()), nil
		case "/games":
			return testsite.Response(200, testsite.GameTable), nil
		case "/mybots/detail/" + testsite.Bot:
			return testsite.Response(200, testsite.Encode(d)), nil
		}
		t.Fatalf("unexpected %s", r.URL.Path)
		return nil, nil
	})
	bots, err := List(c, testsite.Account, "亚马逊棋", "Ｄemo")
	if err != nil || len(bots["bots"].([]bz.Object)) != 1 {
		t.Fatal(bots, err)
	}
	latest, err := Info(c, testsite.Bot, "", false)
	if err != nil || latest["version_id"] != testsite.Version || latest["version"] != 1 {
		t.Fatal(latest, err)
	}
	for _, q := range []string{"1", "latest", testsite.Version} {
		obj, err := Info(c, testsite.Bot, q, true)
		if err != nil || len(Versions(obj)) != 1 || Versions(obj)[0]["version"] != 1 {
			t.Fatal(obj, err)
		}
	}
	for _, v := range []string{testsite.Bot, testsite.Other, "invalid"} {
		bz.AsObject(d.Map("bot").List("versions")[1])["_id"] = v
		if _, err = Info(c, testsite.Bot, "", true); err == nil {
			t.Fatal("bad version")
		}
	}
	if _, err := Inventory(strings.ReplaceAll(ownedHTML(), testsite.Bot, "")); err == nil {
		t.Fatal("bad listing")
	}
}

// TestSourceAndExport checks diff output, private file handling and export isolation.
// It also rejects a mismatched owner or attachment version.
func TestSourceAndExport(t *testing.T) {
	d := testsite.BotDoc()
	incorrect := false
	c := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/mybots":
			return testsite.Response(200, ownedHTML()), nil
		case "/mybots/detail/" + testsite.Bot:
			return testsite.Response(200, testsite.Encode(d)), nil
		case "/mybots/viewsrc/" + testsite.Bot + "/0":
			return testsite.SourceResponse(testsite.Other, "old\n"), nil
		case "/mybots/viewsrc/" + testsite.Bot + "/1":
			if incorrect {
				return testsite.SourceResponse(testsite.Other, "wrong"), nil
			}
			return testsite.SourceResponse(testsite.Version, "new\n"), nil
		}
		t.Fatal("unexpected path")
		return nil, nil
	})
	dir := t.TempDir()
	out, err := Source(c, testsite.Bot, "0", "latest", "", false)
	if err != nil || out["diff"] != "--- v0\n+++ v1\n@@ -1 +1 @@\n-old\n+new" {
		t.Fatal(out, err)
	}
	if _, err = Source(c, testsite.Bot, "latest", "", "", true); err == nil {
		t.Fatal("private source to stdout")
	}
	path := filepath.Join(dir, "code")
	out, err = Source(c, testsite.Bot, "latest", "", path, true)
	if err != nil || out["code"] != nil || out["sha256"] != fileio.Digest([]byte("new\n")) {
		t.Fatal(out, err)
	}
	if _, err = Source(c, testsite.Bot, "latest", "", path, true); err == nil {
		t.Fatal("overwrote file")
	}
	out, err = Export(c, testsite.Bot, dir, []string{"0", "1", "latest"}, true)
	if err != nil || len(out["files"].([]bz.Object)) != 2 {
		t.Fatal(out, err)
	}
	if _, err = os.Stat(filepath.Join(dir, testsite.Bot, "v1.json")); err != nil {
		t.Fatal(err)
	}
	if _, err = Export(c, testsite.Bot, dir, []string{"all"}, true); err == nil {
		t.Fatal("reused directory")
	}
	incorrect = true
	if _, err = Source(c, testsite.Bot, "latest", "", "", false); err == nil {
		t.Fatal("wrong download")
	}
	d.Map("bot").Map("user")["_id"] = testsite.Other
	if _, err = DetailsForBot(c, testsite.Bot, true); err == nil {
		t.Fatal("wrong owner")
	}
}
