package ladder

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	botapi "github.com/StarRainer/botzone-cli/internal/bot"
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// rankRow builds a leaderboard row with distinct Bot and version IDs so tests can
// check which identifier each column represents.
func rankRow(rank int, bot, author, vid string, v int) string {
	return fmt.Sprintf(
		`<tr data-botid="%s"><td>%d</td><td itemprop="name">Demo</td>`+
			`<td itemprop="author"><a href="/account/%s">Alice</a></td>`+
			`<td>1000</td><td>Amazons</td><td itemprop="version">%d</td>`+
			`<td><button class="btnCopyID" onclick="Botzone.copy('%s')"></button></td></tr>`,
		bot, rank, author, v, vid,
	)
}

// rankSite adds anonymous leaderboard and game catalog responses to an offline
// account with a single Bot version.
func rankSite(t *testing.T) (*testsite.BotSite, *bz.Client) {
	s, c := testsite.Bots(t)
	s.Versions = []string{testsite.Version}
	s.Extra = func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/game/ranklist/") {
			if r.Header.Get("Cookie") != "" {
				t.Fatal("ranking should be anonymous")
			}
			return testsite.Response(200, rankRow(1, s.ID, s.Author, s.Versions[len(s.Versions)-1], len(s.Versions)-1)), nil
		}
		if r.URL.Path == "/games" {
			return testsite.Response(200, testsite.GameTable), nil
		}
		return nil, nil
	}
	return s, c
}

// TestLadderBoard checks a short final page, the ranked version ID and rejection of
// gaps in consecutive ranks.
func TestLadderBoard(t *testing.T) {
	s, c := rankSite(t)
	out, e := Board(c, "Amazons", 1, 10)
	if e != nil || out["returned"] != 1 || out["requested"] != 10 {
		t.Fatal(out, e)
	}
	s.Ranked = true
	out, e = Status(c, testsite.Bot)
	if e != nil || out["latest_on_ladder"] != true || out["ranked_version_id"] != testsite.Version {
		t.Fatal(out, e)
	}
	if _, e := leaders(bz.Tables(rankRow(3, testsite.Bot, testsite.Account, testsite.Version, 0)), 1); e == nil {
		t.Fatal("gap")
	}
}

// TestLadderRedirect accepts only redirects to a valid page of the requested game's
// leaderboard with the expected Bot fragment.
// The follow-up request must remain anonymous.
func TestLadderRedirect(t *testing.T) {
	path := "/game/ranklist/" + testsite.Game
	for _, tc := range []struct {
		name, location, page string
		rank                 int
	}{
		{"first", path + "#" + testsite.Bot, path, 1},
		{"zero", bz.Site + path + "?page=0#" + testsite.Bot, path, 1},
		{"second", path + "?page=1#" + testsite.Bot, path + "?page=1", 31},
		{"other host", "https://example.invalid" + path + "#" + testsite.Bot, "", 0},
		{"other game", "/game/ranklist/" + testsite.Other + "#" + testsite.Bot, "", 0},
		{"other bot", path + "#" + testsite.Other, "", 0},
		{"missing fragment", path + "?page=1", "", 0},
		{"extra query", path + "?page=1&x=2#" + testsite.Bot, "", 0},
		{"negative", path + "?page=-1#" + testsite.Bot, "", 0},
		{"oversize", path + "?page=12345678#" + testsite.Bot, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, c := rankSite(t)
			s.Ranked = true
			calls := 0
			s.Extra = func(r *http.Request) (*http.Response, error) {
				if !strings.HasPrefix(r.URL.Path, "/game/ranklist/") {
					return nil, nil
				}
				calls++
				if r.Header.Get("Cookie") != "" || r.URL.Host != "www.botzone.org.cn" {
					t.Fatal("ranking must be public and on the site")
				}
				if calls == 1 && r.URL.RequestURI() == path+"/"+testsite.Bot {
					resp := testsite.Response(302, "")
					resp.Header.Set("Location", tc.location)
					return resp, nil
				}
				if calls != 2 || r.URL.RequestURI() != tc.page {
					t.Fatalf("unexpected request %s", r.URL)
				}
				return testsite.Response(200, rankRow(tc.rank, testsite.Bot, testsite.Account, testsite.Version, 0)), nil
			}
			out, err := Status(c, testsite.Bot)
			if tc.page == "" {
				if bz.ErrorCode(err) != "HTTP_ERROR" || calls != 1 {
					t.Fatal(err, calls)
				}
			} else if err != nil || calls != 2 || out["rank"] != tc.rank || out["rank_source"] != bz.Site+tc.page {
				t.Fatal(out, err, calls)
			}
		})
	}
}

// TestLadderSwitch checks join and leave approval, stale versions and pending writes.
// A lost response must be reconciled without toggling membership again.
func TestLadderSwitch(t *testing.T) {
	for _, action := range []string{"join", "leave"} {
		for _, scenario := range []string{"ok", "lost", "missing-risk", "version", "pending", "reject"} {
			t.Run(action+"/"+scenario, func(t *testing.T) {
				s, c := rankSite(t)
				s.Ranked = action == "leave"
				q := Request{Action: action, BotID: testsite.Bot}
				plan, e := Membership(c, q)
				if e != nil || plan["score_reset_risk"] != true || len(s.Posts) > 0 {
					t.Fatal(plan, e)
				}
				q.ApplyAccountID = testsite.Account
				q.AcceptScoreReset = scenario != "missing-risk"
				switch scenario {
				case "version":
					s.Versions[0] = testsite.Other
				case "lost":
					s.Lost["/mybots/rankbot"] = true
				case "pending":
					dir, _ := c.AccountDirectory("bot", testsite.Account)
					os.WriteFile(filepath.Join(dir, "bad.json"), []byte("unknown"), 0600)
				case "reject":
					s.Replies["/mybots/rankbot"] = `{"success":false}`
				}
				out, e := Membership(c, q)
				switch scenario {
				case "lost":
					if e == nil || len(s.Posts) != 1 {
						t.Fatal(e)
					}
					if _, e = Membership(c, q); bz.ErrorCode(e) != "PENDING_OPERATION" {
						t.Fatal(e)
					}
					if _, e = botapi.Change(c, botapi.Request{Action: "delete", BotID: testsite.Bot}); bz.ErrorCode(e) != "PENDING_OPERATION" {
						t.Fatal(e)
					}
					q.ApplyAccountID = ""
					q.Reconcile = true
					q.AcceptScoreReset = false
					out, e = Membership(c, q)
					if e != nil || out["reconciled"] != true || len(s.Posts) != 1 {
						t.Fatal(out, e)
					}
				case "ok":
					if e != nil || out["changed"] != true || out["ranked"] != (action == "join") || len(s.Posts) != 1 {
						t.Fatal(out, e)
					}
				case "reject":
					if bz.ErrorCode(e) != "REJECTED" {
						t.Fatal(e)
					}
				default:
					if e == nil || len(s.Posts) > 0 {
						t.Fatal(out, e)
					}
				}
			})
		}
	}
}

// TestLadderHistory checks that identical rows yield one result from the Bot's
// perspective and that conflicting duplicates fail.
func TestLadderHistory(t *testing.T) {
	s, c := rankSite(t)
	row := strings.Replace(testsite.MatchHTML(testsite.Match), "已完成", "回放", 1)
	table := row + row
	s.Extra = func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/mybots/detail/") {
			return testsite.Response(200, testsite.Encode(bz.Object{"success": true, "bot": s.Detail(), "table": table})), nil
		}
		return nil, nil
	}
	out, e := History(c, testsite.Bot)
	if e != nil {
		t.Fatal(e)
	}
	rows := out["matches"].([]bz.Object)
	if len(rows) != 1 || rows[0]["result"] != "win" {
		t.Fatal(rows)
	}
	table += strings.Replace(row, "today", "yesterday", 1)
	if _, e = History(c, testsite.Bot); e == nil {
		t.Fatal("conflicting duplicate")
	}
}
