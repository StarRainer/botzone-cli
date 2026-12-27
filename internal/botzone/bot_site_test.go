package botzone

import (
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type botSite struct {
	name, game, uid, author, id, desc           string
	versions                                    []string
	simple, persistent, public, ranked, deleted bool
	ignoreCreate, ignoreEdit                    bool
	source                                      []byte
	lost                                        map[string]bool
	replies                                     map[string]string
	posts                                       []string
	modifyHTML                                  func(string) string
	extra                                       func(*http.Request) (*http.Response, error)
}

func (s *botSite) listing() string {
	row := ""
	if len(s.versions) > 0 && !s.deleted {
		row = fmt.Sprintf(`<li><a class="botlistitem" data-gameid="%s" data-botid="%s" data-ext="rs" data-opensrc="%t" data-simpleio="%t" data-enablekeeprunning="%t"><h4>%s</h4><p class="botdesc">%s</p><p class="botversion"><span>%d</span></p></a><a name="btnRemoveBot"></a></li>`, s.game, s.id, s.public, s.simple, s.persistent, html.EscapeString(s.name), html.EscapeString(s.desc), len(s.versions)-1)
	}
	toggles := `<input type="checkbox" name="simpleio" disabled><input type="checkbox" name="enable_keep_running"><input type="checkbox" name="opensource"><textarea name="description"></textarea></form>`
	data := `<a href="/user/` + s.uid + `">owner</a><div id="games">` + row + `</div><form id="frmCreateBot"><select name="game"><option value="` + testGame + `" data-enable-simpleio="true">Amazons</option><option value="` + testOther + `">Other</option></select><select name="extension"><option value="rs">Rust</option><option value="cpp17">C++</option></select><input name="id"><input name="name"><input name="source"><input name="code">` + toggles + `<form id="frmModifyBot"><input name="botid">` + toggles
	if s.modifyHTML != nil {
		return s.modifyHTML(data)
	}
	return data
}
func (s *botSite) detail() Object {
	items := []Object{}
	for _, id := range s.versions {
		items = append(items, Object{"_id": id, "disabled": false})
	}
	return Object{"_id": s.id, "game": Object{"_id": s.game, "name": "Amazons"}, "user": Object{"_id": s.author, "name": "Alice"}, "name": s.name, "desc": s.desc, "extension": "rs", "opensource": s.public, "enable_keep_running": s.persistent, "simpleio": s.simple, "deleted": s.deleted, "ranked": s.ranked, "score": 1000, "versions": items}
}
func fakeBots(t *testing.T) (*botSite, *Client) {
	s := &botSite{name: "Demo", game: testGame, id: testBot, uid: testAccount, author: testAccount, desc: "Amazons", source: []byte("fn main() {}\n"), replies: map[string]string{}, lost: map[string]bool{}}
	c := offline(t, func(r *http.Request) (*http.Response, error) {
		if s.extra != nil {
			if resp, e := s.extra(r); resp != nil || e != nil {
				return resp, e
			}
		}
		p := r.URL.Path
		if r.Method == "GET" {
			switch {
			case p == "/mybots":
				return responseFor(200, s.listing()), nil
			case p == "/mybots/detail/"+s.id:
				return responseFor(200, encode(Object{"success": true, "bot": s.detail(), "table": ""})), nil
			case strings.HasPrefix(p, "/mybots/viewsrc/"+s.id+"/"):
				if r.Header.Get("Cookie") == "" {
					t.Fatal("missing owner session")
				}
				n, _ := strconv.Atoi(filepath.Base(p))
				return sourceResponse(s.versions[n], string(s.source)), nil
			}
		}
		if r.Method != "POST" || r.Header.Get("Cookie") == "" {
			t.Fatalf("unexpected %s %s", r.Method, p)
		}
		s.posts = append(s.posts, p)
		if raw, ok := s.replies[p]; ok {
			return responseFor(200, raw), nil
		}
		switches := func() {
			s.public = r.FormValue("opensource") == "true"
			s.simple = r.FormValue("simpleio") == "true"
			s.persistent = r.FormValue("enable_keep_running") == "true"
		}
		switch p {
		case "/mybots/create":
			f, _, e := r.FormFile("source")
			if e != nil {
				t.Fatal(e)
			}
			s.source, _ = io.ReadAll(f)
			f.Close()
			if r.FormValue("id") == "" {
				s.name = r.FormValue("name")
				s.game = r.FormValue("game")
				s.deleted = false
				s.versions = nil
				s.id = testBot
				if !s.ignoreCreate {
					switches()
				}
			}
			vid := testVersion
			if len(s.versions) > 0 {
				vid = testOther
			}
			s.versions = append(s.versions, vid)
			s.desc = r.FormValue("description")
		case "/mybots/modify":
			if !s.ignoreEdit {
				switches()
				s.desc = r.FormValue("description")
			}
		case "/mybots/delete":
			s.deleted = true
			s.ranked = false
		case "/mybots/rankbot":
			s.ranked = !s.ranked
		default:
			t.Fatal("unexpected endpoint", p)
		}
		if s.lost[p] {
			return nil, io.EOF
		}
		return responseFor(200, encode(Object{"success": true, "bot": s.detail()})), nil
	})
	return s, c
}
func newBot(t *testing.T) BotRequest {
	path := filepath.Join(t.TempDir(), "submission.rs")
	if e := os.WriteFile(path, []byte("fn main() {}\n"), 0600); e != nil {
		t.Fatal(e)
	}
	return BotRequest{Action: "create", Game: "Amazons", Name: "Demo", Language: "rs", Protocol: "simple", Persistent: true, Source: path}
}
