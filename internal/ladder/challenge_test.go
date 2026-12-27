package ladder

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

const opponentOwner = "111111111111111111111111"

const opponentVersion = "222222222222222222222222"

// rosterHTML builds a two-player challenge form with the user's Bot already selected
// and one eligible opponent.
func rosterHTML() string {
	field := func(name, v string) string {
		return fmt.Sprintf(`<span class="pull-left">%s</span><span class="pull-right">%s</span>`, name, v)
	}
	row := func(id, uid, flags, attr string) string {
		return fmt.Sprintf(
			`<tr class="%s"><td><input type="checkbox" name="%s" value="true" %s/>`+
				`<a class="smallusername" href="/account/%s">Alice</a>`+
				`<a class="botname">Demo <span class="version">0</span></a>`+
				`<a class="rank" href="/game/ranklist/%s/%s"></a></td>`+
				`<td>1000.00</td><td></td><td>0</td><td></td></tr>`,
			flags, id, attr, uid, testsite.Game, id,
		)
	}
	return `<form id="frmRankMatch">` +
		field("游戏", "Amazons") +
		field("Bot 名", "Demo") +
		field("Bot 最新版本", "0") +
		field("今日使用次数", "2 / 3") +
		field("已经选取的 Bot 数目", "1 / 2") +
		`<a data-submitform="#frmRankMatch">Go</a><table id="tabBots"><tr><th>Bot 名</th><th>排名分</th></tr>` +
		row(testsite.Bot, testsite.Account, "disabled selected", "checked ") +
		row(testsite.Other, opponentOwner, "", "") +
		`</table></form>`
}

// TestRoster distinguishes malformed challenge forms from valid forms with exhausted
// quota, unavailable controls or no eligible opponent.
func TestRoster(t *testing.T) {
	me := bz.Object{
		"name":      "Demo",
		"author_id": testsite.Account,
		"score":     1000,
		"version":   0,
		"game":      "Amazons",
		"bot_id":    testsite.Bot,
		"game_id":   testsite.Game,
	}
	page := rosterHTML()
	const enabled = `<a data-submitform="#frmRankMatch">Go</a>`
	const disabled = `<a disabled data-submitform="#frmRankMatch">Go</a>`
	invalid := []string{
		strings.Replace(page, enabled, enabled+disabled, 1),
		strings.Replace(page, enabled, disabled+enabled, 1),
		page + page,
		page[:len(page)-9],
		strings.Replace(page, "checked", "", 1),
		strings.Replace(page, "1 / 2", "1 / 4", 1),
		strings.ReplaceAll(page, "1000.00", "NaN"),
		strings.ReplaceAll(page, testsite.Other, testsite.Bot),
		strings.Replace(page, "tabBots", "other", 1),
		strings.Replace(page, "</tr>", "", 1),
		strings.Replace(page, "</table>", "", 1),
		strings.Replace(page, "</form>", "<form></form></form>", 1),
		strings.Replace(page, `<table id="tabBots">`, `<input type="checkbox"><table id="tabBots">`, 1),
		strings.Replace(page, `<span class="version">0`, `<span class="version">1`, 1),
		strings.Replace(page, "<table", `<span class="pull-left">游戏</span><span class="pull-right">Amazons</span><table`, 1),
	}
	for _, p := range invalid {
		if _, e := parseRoster(p, me); e == nil {
			t.Fatal(p)
		}
	}
	for _, tc := range []struct{ before, after, reason string }{
		{"2 / 3", "3 / 3", "quota_exhausted"},
		{"data-submitform", `class="disabled" data-submitform`, "unavailable"},
		{opponentOwner, testsite.Account, "empty"},
		{`<tr class="">`, `<tr class="disabled">`, "empty"},
	} {
		r, e := parseRoster(strings.Replace(page, tc.before, tc.after, 1), me)
		if e != nil || r["reason"] != tc.reason || len(r.Objects("candidates")) != 0 {
			t.Fatal(e, r)
		}
	}
}

// TestManualChallenge checks opponent selection, changes since preview and recovery
// from missing or invalid receipts.
// Each scenario permits at most one submission.
func TestManualChallenge(t *testing.T) {
	for _, scenario := range []string{
		"ok", "lost", "wrong-version", "rejected", "reconcile", "invalid-receipt",
		"changed", "other-choice", "quota", "timeout", "backoff", "lost-timeout",
	} {
		run := func(t *testing.T) {
			s, c := testsite.Bots(t)
			s.Versions = []string{testsite.Version}
			s.Ranked = true
			op := *s
			op.ID = testsite.Other
			op.Author = opponentOwner
			op.Versions = []string{opponentVersion}
			page := rosterHTML()
			history := strings.NewReplacer(
				"已完成", "回放",
				`class="version">1`, `class="version">0`,
				`<a class="username">Guest</a>`,
				`<a class="smallusername">Alice</a><a class="botname">Demo <span class="version">0</span></a>`+
					`<a href="/game/ranklist/`+testsite.Game+"/"+testsite.Other+`"></a>`,
			).Replace(testsite.MatchHTML(testsite.Match))
			replay := strings.Replace(testsite.ReplayHTML(testsite.Match),
				`{"name":"Guest"}`, `{"name":"[Alice]Demo","id":"`+opponentVersion+`"}`, 1)
			timeout := scenario == "timeout" || scenario == "backoff" || scenario == "lost-timeout"
			checkLater := scenario == "reconcile" || timeout
			if timeout {
				c.Wait = bz.NewClient(context.Background()).Wait
			}
			checks := 0
			s.Extra = func(r *http.Request) (*http.Response, error) {
				p := r.URL.Path
				switch {
				case p == "/game/ranklist/match/"+testsite.Bot:
					if r.Method == "GET" {
						return testsite.Response(200, page), nil
					}
					if r.FormValue(testsite.Bot) != "true" || r.FormValue(testsite.Other) != "true" || len(r.PostForm) != 2 {
						t.Fatal("bad post")
					}
					s.Posts = append(s.Posts, p)
					switch scenario {
					case "lost", "lost-timeout":
						return nil, io.EOF
					case "rejected":
						return testsite.Response(200, `{"success":false}`), nil
					case "invalid-receipt":
						return testsite.Response(200, `{"success":true}`), nil
					}
					return testsite.Response(200, testsite.Encode(bz.Object{"success": true, "matchid": testsite.Match})), nil
				case strings.HasPrefix(p, "/game/ranklist/"):
					board := testsite.RankRow(1, testsite.Bot, testsite.Account, testsite.Version, 0) +
						testsite.RankRow(2, testsite.Other, opponentOwner, op.Versions[0], 0)
					return testsite.Response(200, board), nil
				case p == "/mybots/detail/"+testsite.Other:
					return testsite.Response(200, testsite.Encode(bz.Object{
						"success": true,
						"bot":     op.Detail(),
						"table":   "",
					})), nil
				case p == "/mybots/detail/"+testsite.Bot && len(s.Posts) > 0:
					if checkLater {
						checks++
						switch scenario {
						case "timeout", "lost-timeout":
							<-r.Context().Done()
							return nil, r.Context().Err()
						case "backoff":
							return testsite.Response(503, ""), nil
						}
						return testsite.Response(429, ""), nil
					}
					return testsite.Response(200, testsite.Encode(bz.Object{
						"success": true,
						"bot":     s.Detail(),
						"table":   history,
					})), nil
				case p == "/match/"+testsite.Match:
					return testsite.Response(200, replay), nil
				}
				return nil, nil
			}
			for _, choice := range []string{"above", "below", "highest", "lowest", testsite.Other} {
				out, e := Opponents(c, Request{Action: "opponents", BotID: testsite.Bot, Choice: choice})
				if e != nil || (choice == "above") != (out.Map("selected") == nil) {
					t.Fatal(choice, e, out)
				}
			}
			q := Request{Action: "challenge", BotID: testsite.Bot, Choice: "highest"}
			plan, e := Challenge(c, q)
			if e != nil || plan["ready"] != true || len(s.Posts) != 0 {
				t.Fatal(e, plan)
			}
			q.ApplyAccountID = testsite.Account
			q.Wait = 1
			switch scenario {
			case "wrong-version":
				replay = strings.Replace(replay, opponentVersion, testsite.Version, 1)
			case "changed":
				op.Versions[0] = testsite.Account
			case "other-choice":
				q.Choice = testsite.Other
			case "quota":
				page = strings.Replace(page, "2 / 3", "3 / 3", 1)
			}
			start := time.Now()
			out, e := Challenge(c, q)
			if timeout {
				status := bz.Report(e)
				wantChecks := 1
				if scenario == "backoff" {
					wantChecks = 2
				}
				if elapsed := time.Since(start); elapsed != time.Second || checks != wantChecks ||
					status["status"] != "pending" || status["phase"] != "verify" ||
					!bz.Same(status["next_command"], q.reconcileCommand()) {
					t.Fatal(elapsed, checks, status)
				}
				if scenario != "lost-timeout" && status["match_id"] != testsite.Match {
					t.Fatal("missing receipt", status)
				}
			}
			switch scenario {
			case "other-choice", "changed":
				if e == nil || len(s.Posts) != 0 {
					t.Fatal(e, out)
				}
				return
			case "quota":
				if e != nil || out["submitted"] != false || len(s.Posts) != 0 {
					t.Fatal(e, out)
				}
				return
			case "rejected":
				if bz.ErrorCode(e) != "REJECTED" {
					t.Fatal(e, out)
				}
			case "ok":
				if e != nil || out["event"] != "verified" || out["result"] != "win" {
					t.Fatal(e, out)
				}
			default:
				if e == nil {
					t.Fatal(out)
				}
				if _, e = Challenge(c, q); bz.ErrorCode(e) != "PENDING_OPERATION" {
					t.Fatal(e)
				}
				q.ApplyAccountID = ""
				q.Choice = ""
				q.Reconcile = true
				checkLater = false
				out, e = Challenge(c, q)
				if scenario == "reconcile" || scenario == "timeout" || scenario == "backoff" {
					if e != nil || out["event"] != "verified" {
						t.Fatal(e, out)
					}
				} else if e == nil {
					t.Fatal(out)
				}
			}
			if len(s.Posts) != 1 {
				t.Fatal("unexpected submissions", s.Posts)
			}
		}
		t.Run(scenario, func(t *testing.T) { synctest.Test(t, run) })
	}
}
