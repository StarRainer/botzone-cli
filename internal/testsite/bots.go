package testsite

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
)

// BotSite models one owner's listing and the endpoints that can change it.
// Lost simulates a write that succeeded before the connection dropped.
type BotSite struct {
	name, Game, uid, Author, ID, Desc           string
	Versions                                    []string
	Simple, Persistent, Public, Ranked, deleted bool
	IgnoreCreate, ignoreEdit                    bool
	Source                                      []byte
	Lost                                        map[string]bool
	Replies                                     map[string]string
	Posts                                       []string
	ModifyHTML                                  func(string) string
	Extra                                       func(*http.Request) (*http.Response, error)
}

// listing renders the owner's current Bots and the forms used to manage them.
func (s *BotSite) listing() string {
	row := ""
	if len(s.Versions) > 0 && !s.deleted {
		row = fmt.Sprintf(
			`<li><a class="botlistitem" data-gameid="%s" data-botid="%s" data-ext="rs" `+
				`data-opensrc="%t" data-simpleio="%t" data-enablekeeprunning="%t">`+
				`<h4>%s</h4><p class="botdesc">%s</p><p class="botversion"><span>%d</span></p>`+
				`</a><a name="btnRemoveBot"></a></li>`,
			s.Game, s.ID, s.Public, s.Simple, s.Persistent,
			html.EscapeString(s.name), html.EscapeString(s.Desc), len(s.Versions)-1,
		)
	}
	const options = `<input type="checkbox" name="simpleio" disabled>` +
		`<input type="checkbox" name="enable_keep_running">` +
		`<input type="checkbox" name="opensource">` +
		`<textarea name="description"></textarea>`
	const createForm = `<form id="frmCreateBot"><select name="game">` +
		`<option value="` + Game + `" data-enable-simpleio="true">Amazons</option>` +
		`<option value="` + Other + `">Other</option></select>` +
		`<select name="extension"><option value="rs">Rust</option>` +
		`<option value="cpp17">C++</option></select>` +
		`<input name="id"><input name="name"><input name="source"><input name="code">` +
		options + `</form>`
	const editForm = `<form id="frmModifyBot"><input name="botid">` + options + `</form>`
	data := `<a href="/user/` + s.uid + `">owner</a><div id="games">` + row + `</div>` +
		createForm + editForm
	if s.ModifyHTML != nil {
		return s.ModifyHTML(data)
	}
	return data
}

// Detail returns the simulated Bot's settings, owner and version history.
func (s *BotSite) Detail() bz.Object {
	items := []bz.Object{}
	for _, id := range s.Versions {
		items = append(items, bz.Object{"_id": id, "disabled": false})
	}
	return bz.Object{
		"_id":                 s.ID,
		"game":                bz.Object{"_id": s.Game, "name": "Amazons"},
		"user":                bz.Object{"_id": s.Author, "name": "Alice"},
		"name":                s.name,
		"desc":                s.Desc,
		"extension":           "rs",
		"opensource":          s.Public,
		"enable_keep_running": s.Persistent,
		"simpleio":            s.Simple,
		"deleted":             s.deleted,
		"ranked":              s.Ranked,
		"score":               1000,
		"versions":            items,
	}
}

// checkTarget verifies the form before simulating either a reply or a change.
// The create endpoint also publishes versions, but only creation sends settings.
func (s *BotSite) checkTarget(t *testing.T, r *http.Request) {
	t.Helper()
	switch r.URL.Path {
	case "/mybots/create":
		if err := r.ParseMultipartForm(5 << 20); err != nil {
			t.Fatal("invalid submission form", err)
		}
		ids := r.PostForm["id"]
		if len(ids) != 1 {
			t.Fatal("expected a single id field")
		}
		if ids[0] == "" {
			if r.PostForm.Get("name") == "" || r.PostForm.Get("game") == "" || r.PostForm.Get("extension") == "" {
				t.Fatal("creation requires a name, game and compiler")
			}
			return
		}
		if ids[0] != s.ID {
			t.Fatal("publication targeted the wrong Bot")
		}
		for _, key := range []string{"name", "game", "extension", "simpleio", "opensource", "enable_keep_running"} {
			if r.PostForm.Has(key) {
				t.Fatal("publication sent a creation-only field", key)
			}
		}
	case "/mybots/modify", "/mybots/delete", "/mybots/rankbot":
		if err := r.ParseForm(); err != nil {
			t.Fatal("invalid Bot form", err)
		}
		if ids := r.PostForm["botid"]; len(ids) != 1 || ids[0] != s.ID {
			t.Fatal("expected one matching Bot ID", r.URL.Path)
		}
	}
}

// Bots returns a mutable test site and a client that sends requests only to it.
func Bots(t *testing.T) (*BotSite, *bz.Client) {
	t.Helper()
	s := &BotSite{
		name:    "Demo",
		Game:    Game,
		ID:      Bot,
		uid:     Account,
		Author:  Account,
		Desc:    "Amazons",
		Source:  []byte("fn main() {}\n"),
		Replies: map[string]string{},
		Lost:    map[string]bool{},
	}
	c := Offline(t, func(r *http.Request) (*http.Response, error) {
		if s.Extra != nil {
			if resp, err := s.Extra(r); resp != nil || err != nil {
				return resp, err
			}
		}
		p := r.URL.Path
		if r.Method == "GET" {
			switch {
			case p == "/mybots":
				return Response(200, s.listing()), nil
			case p == "/mybots/detail/"+s.ID:
				return Response(200, Encode(bz.Object{"success": true, "bot": s.Detail(), "table": ""})), nil
			case strings.HasPrefix(p, "/mybots/viewsrc/"+s.ID+"/"):
				if r.Header.Get("Cookie") == "" {
					t.Fatal("missing owner session")
				}
				n, _ := strconv.Atoi(filepath.Base(p))
				return SourceResponse(s.Versions[n], string(s.Source)), nil
			}
		}
		if r.Method != "POST" || r.Header.Get("Cookie") == "" {
			t.Fatalf("unexpected %s %s", r.Method, p)
		}
		s.checkTarget(t, r)
		s.Posts = append(s.Posts, p)
		if raw, ok := s.Replies[p]; ok {
			return Response(200, raw), nil
		}
		switches := func() {
			s.Public = r.FormValue("opensource") == "true"
			s.Simple = r.FormValue("simpleio") == "true"
			s.Persistent = r.FormValue("enable_keep_running") == "true"
		}
		switch p {
		case "/mybots/create":
			f, _, err := r.FormFile("source")
			if err != nil {
				t.Fatal(err)
			}
			s.Source, _ = io.ReadAll(f)
			f.Close()
			if r.FormValue("id") == "" {
				s.name = r.FormValue("name")
				s.Game = r.FormValue("game")
				s.deleted = false
				s.Versions = nil
				s.ID = Bot
				if !s.IgnoreCreate {
					switches()
				}
			}
			versionID := Version
			if len(s.Versions) > 0 {
				versionID = Other
			}
			s.Versions = append(s.Versions, versionID)
			s.Desc = r.FormValue("description")
		case "/mybots/modify":
			if !s.ignoreEdit {
				switches()
				s.Desc = r.FormValue("description")
			}
		case "/mybots/delete":
			s.deleted = true
			s.Ranked = false
		case "/mybots/rankbot":
			s.Ranked = !s.Ranked
		default:
			t.Fatal("unexpected endpoint", p)
		}
		// Return EOF only after the simulated remote mutation.
		if s.Lost[p] {
			return nil, io.EOF
		}
		return Response(200, Encode(bz.Object{"success": true, "bot": s.Detail()})), nil
	})
	return s, c
}

// Encode serializes a test response and panics if the fixture cannot be encoded.
func Encode(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// BotDoc returns a public ranked Bot with two versions in a successful response.
func BotDoc() bz.Object {
	return bz.Object{
		"success": true,
		"bot": bz.Object{
			"_id":                 Bot,
			"name":                "Demo",
			"desc":                "test",
			"deleted":             false,
			"user":                bz.Object{"name": "Alice", "_id": Account},
			"game":                bz.Object{"_id": Game, "name": "Amazons"},
			"ranked":              true,
			"score":               1100,
			"simpleio":            true,
			"enable_keep_running": false,
			"opensource":          true,
			"extension":           "rs",
			"versions": []any{
				bz.Object{"_id": Other, "disabled": false},
				bz.Object{"_id": Version, "disabled": false},
			},
		},
	}
}

// SourceResponse attaches a Rust source file named for its version ID.
func SourceResponse(versionID, text string) *http.Response {
	r := Response(200, text)
	r.Header.Set("Content-Disposition", fmt.Sprintf("attachment; filename=%s.rs", versionID))
	return r
}
