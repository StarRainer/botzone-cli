package botzone

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func rankRow(rank int, bot, author, vid string, v int) string {
	return fmt.Sprintf(`<tr data-botid="%s"><td>%d</td><td itemprop="name">Demo</td><td itemprop="author"><a href="/account/%s">Alice</a></td><td>1000</td><td>Amazons</td><td itemprop="version">%d</td><td><button class="btnCopyID" onclick="Botzone.copy('%s')"></button></td></tr>`, bot, rank, author, v, vid)
}
func rankSite(t *testing.T) (*botSite, *Client) {
	s, c := fakeBots(t)
	s.versions = []string{testVersion}
	s.extra = func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/game/ranklist/") {
			if r.Header.Get("Cookie") != "" {
				t.Fatal("ranking should be anonymous")
			}
			return responseFor(200, rankRow(1, s.id, s.author, s.versions[len(s.versions)-1], len(s.versions)-1)), nil
		}
		if r.URL.Path == "/games" {
			return responseFor(200, gameTable), nil
		}
		return nil, nil
	}
	return s, c
}
func TestLadderBoard(t *testing.T) {
	s, c := rankSite(t)
	out, e := c.Board("Amazons", 1, 10)
	if e != nil || out["returned"] != 1 || out["requested"] != 10 {
		t.Fatal(out, e)
	}
	s.ranked = true
	out, e = c.LadderStatus(testBot)
	if e != nil || out["latest_on_ladder"] != true || out["ranked_version_id"] != testVersion {
		t.Fatal(out, e)
	}
	s.extra = func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/game/ranklist/") {
			if r.URL.Query().Get("page") == "1" {
				return responseFor(200, rankRow(31, testBot, testAccount, testVersion, 0)), nil
			}
			v := responseFor(302, "")
			v.Header.Set("Location", "/game/ranklist/"+testGame+"?page=1#"+testBot)
			return v, nil
		}
		return nil, nil
	}
	out, e = c.LadderStatus(testBot)
	if e != nil || out["rank"] != 31 {
		t.Fatal(out, e)
	}
	if _, e := leaders(tables(rankRow(3, testBot, testAccount, testVersion, 0)), 1); e == nil {
		t.Fatal("gap")
	}
}
func TestLadderSwitch(t *testing.T) {
	for _, action := range []string{"join", "leave"} {
		for _, scenario := range []string{"ok", "lost", "missing-risk", "version", "pending", "reject"} {
			t.Run(action+"/"+scenario, func(t *testing.T) {
				s, c := rankSite(t)
				s.ranked = action == "leave"
				q := LadderRequest{Action: action, BotID: testBot}
				plan, e := c.Membership(q)
				if e != nil || plan["score_reset_risk"] != true || len(s.posts) > 0 {
					t.Fatal(plan, e)
				}
				q.Apply = testAccount
				q.AcceptScoreReset = scenario != "missing-risk"
				switch scenario {
				case "version":
					s.versions[0] = testOther
				case "lost":
					s.lost["/mybots/rankbot"] = true
				case "pending":
					dir, _ := c.accountDirectory("bot", testAccount)
					os.WriteFile(filepath.Join(dir, "bad.json"), []byte("unknown"), 0600)
				case "reject":
					s.replies["/mybots/rankbot"] = `{"success":false}`
				}
				out, e := c.Membership(q)
				switch scenario {
				case "lost":
					if e == nil || len(s.posts) != 1 {
						t.Fatal(e)
					}
					if _, e = c.Membership(q); ErrorCode(e) != "PENDING_OPERATION" {
						t.Fatal(e)
					}
					if _, e = c.ChangeBot(BotRequest{Action: "delete", BotID: testBot}); ErrorCode(e) != "PENDING_OPERATION" {
						t.Fatal(e)
					}
					q.Apply = ""
					q.Reconcile = true
					q.AcceptScoreReset = false
					out, e = c.Membership(q)
					if e != nil || out["reconciled"] != true || len(s.posts) != 1 {
						t.Fatal(out, e)
					}
				case "ok":
					if e != nil || out["changed"] != true || out["ranked"] != (action == "join") || len(s.posts) != 1 {
						t.Fatal(out, e)
					}
				case "reject":
					if ErrorCode(e) != "REJECTED" {
						t.Fatal(e)
					}
				default:
					if e == nil || len(s.posts) > 0 {
						t.Fatal(out, e)
					}
				}
			})
		}
	}
}
func TestLadderHistory(t *testing.T) {
	s, c := rankSite(t)
	row := strings.Replace(matchHTML(testMatch), "已完成", "回放", 1)
	table := row + row
	s.extra = func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/mybots/detail/") {
			return responseFor(200, encode(Object{"success": true, "bot": s.detail(), "table": table})), nil
		}
		return nil, nil
	}
	out, e := c.History(testBot)
	if e != nil {
		t.Fatal(e)
	}
	rows := out["matches"].([]Object)
	if len(rows) != 1 || rows[0]["result"] != "win" {
		t.Fatal(rows)
	}
	table += strings.Replace(row, "today", "yesterday", 1)
	if _, e = c.History(testBot); e == nil {
		t.Fatal("conflicting duplicate")
	}
}
