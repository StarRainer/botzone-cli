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
	latest, err := Info(c, testsite.Bot)
	if err != nil || latest["version_id"] != testsite.Version || latest["version"] != 1 {
		t.Fatal(latest, err)
	}
	for _, q := range []string{"1", "latest", testsite.Version} {
		obj, err := FetchVersionHistory(c, testsite.Bot, q)
		if err != nil || len(VersionRows(obj)) != 1 || VersionRows(obj)[0]["version"] != 1 {
			t.Fatal(obj, err)
		}
	}
	for _, v := range []string{testsite.Bot, testsite.Other, "invalid"} {
		bz.AsObject(d.Map("bot").List("versions")[1])["_id"] = v
		if _, err = FetchVersionHistory(c, testsite.Bot, ""); err == nil {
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
	private := false
	c := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
		if (r.Header.Get("Cookie") != "") != private {
			t.Fatalf("unexpected access mode for %s, want private=%v", r.URL.Path, private)
		}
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
	out, err := Diff(c, testsite.Bot, "0", "latest", "", false)
	if err != nil || out["diff"] != "--- v0\n+++ v1\n@@ -1 +1 @@\n-old\n+new" {
		t.Fatal(out, err)
	}
	if _, err = Source(c, testsite.Bot, "latest", "", true); err == nil {
		t.Fatal("private source to stdout")
	}
	private = true
	path := filepath.Join(dir, "code")
	out, err = Source(c, testsite.Bot, "latest", path, true)
	if err != nil || out["code"] != nil || out["sha256"] != fileio.Digest([]byte("new\n")) {
		t.Fatal(out, err)
	}
	if _, err = Source(c, testsite.Bot, "latest", path, true); err == nil {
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
	private = false
	incorrect = true
	if _, err = Source(c, testsite.Bot, "latest", "", false); err == nil {
		t.Fatal("wrong download")
	}
	private = true
	d.Map("bot").Map("user")["_id"] = testsite.Other
	if _, err = DetailsForBot(c, testsite.Bot, true); err == nil {
		t.Fatal("wrong owner")
	}
}

// TestEmptyInventory requires a closed list with no trace of an unparsed Bot.
func TestEmptyInventory(t *testing.T) {
	for _, page := range []string{testsite.ListingHTML(), strings.ReplaceAll(testsite.ListingHTML(), "'", "\"")} {
		if _, err := bz.Account(page); err != nil {
			t.Fatal(err)
		}
		bots, err := Inventory(page)
		if err != nil || bots == nil || len(bots) != 0 {
			t.Fatalf("empty inventory = %v, %v", bots, err)
		}
	}
	for _, page := range []string{
		"<div id='games'>",
		strings.Replace(ownedHTML(), "</div>", "", 1),
		"<div id='games'><a data-botid = 'unparsed'></a></div>",
		"<div id='games'><a class='botlistitem' data-id='missing'></div>",
		"<!-- <div id=\"games\"></div> -->",
	} {
		if _, err := Inventory(page); err == nil {
			t.Error("incomplete page accepted as an empty inventory", page)
		}
	}
}

// TestSourceSelection checks all selectors before downloading any source.
// Different selectors for the same ID must share one validated attachment.
func TestSourceSelection(t *testing.T) {
	downloads := 0
	client := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.Header.Get("Cookie") != "" {
			t.Fatal("only public reads are expected")
		}
		switch r.URL.Path {
		case "/mybots/detail/" + testsite.Bot:
			return testsite.Response(200, testsite.Encode(testsite.BotDoc())), nil
		case "/mybots/viewsrc/" + testsite.Bot + "/1":
			downloads++
			return testsite.SourceResponse(testsite.Version, "same\n"), nil
		default:
			t.Fatal("unexpected path", r.URL.Path)
			return nil, nil
		}
	})
	out := filepath.Join(t.TempDir(), "result.diff")
	for _, selector := range []string{"", "999", "bad"} {
		if _, err := Diff(client, testsite.Bot, "latest", selector, out, false); err == nil {
			t.Errorf("accepted NEW=%q", selector)
		}
	}
	if _, err := Diff(client, testsite.Bot, "latest", "latest", "", true); err == nil {
		t.Error("private diff without destination")
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) || downloads != 0 {
		t.Fatalf("invalid diff touched output or downloaded source: stat=%v, downloads=%d", err, downloads)
	}
	result, err := Diff(client, testsite.Bot, "latest", testsite.Version, "", false)
	if err != nil || downloads != 1 || result["diff"] != "" || result["identical_bytes"] != true ||
		result.Map("old")["version_id"] != testsite.Version || !result.Map("new").Equal(result.Map("old")) {
		t.Fatalf("same-version diff = %v, %v, downloads=%d", result, err, downloads)
	}
}

// TestPublicHistory checks that internal history never enters command JSON and
// that a missing disabled flag stays distinct from an explicit false.
func TestPublicHistory(t *testing.T) {
	doc := testsite.BotDoc()
	delete(bz.AsObject(doc.Map("bot").List("versions")[0]), "disabled")
	client := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "" || r.URL.Path != "/mybots/detail/"+testsite.Bot {
			t.Fatal("expected anonymous Bot details")
		}
		return testsite.Response(200, testsite.Encode(doc)), nil
	})
	summary, history, err := PublicWithHistory(client, testsite.Bot)
	if err != nil || len(history) != 2 || history[0].ID != testsite.Other || history[1].ID != testsite.Version {
		t.Fatal(summary, history, err)
	}
	if history[0].Disabled != nil || history[1].Disabled == nil || *history[1].Disabled {
		t.Fatal("disabled flags lost their original meaning")
	}
	if summary["history"] != nil || summary["versions"] != nil || summary["version_id"] != testsite.Version {
		t.Fatal("unexpected summary fields", summary)
	}
	if history.PreviousID() != testsite.Other || history[:1].PreviousID() != "" {
		t.Fatal("unexpected prior version")
	}
}
