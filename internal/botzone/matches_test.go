package botzone

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func replayHTML(id string) string {
	return fmt.Sprintf(`matchID='%s';
var playerNames=[{"name":"[Alice]Demo","id":"%s","imgid":"/avatar/%s.png"},{"name":"Guest"}];
initdata={"seed":1};
globaldata=["private"];
var _rawLogJSON=[{"0":{"response":[1],"debug":"inert"},"1":{"verdict":"TLE"}},{"output":{"command":"finish","content":{"0":2,"1":0}}}];
alert("not executed");`, id, testVersion, testAccount)
}
func matchHTML(mid string) string {
	return fmt.Sprintf(`<tr><td>today</td><td>Amazons</td><td>已完成</td><td>
<div class="matchresult"><div class="score">2</div><a class="smallusername">Alice</a><a class="botname">Demo <span class="version">1</span></a><a href="/game/ranklist/%s/%s"></a></div>
<div class="matchresult"><div class="score">0</div><a class="username">Guest</a></div></td><td><a href="/match/%s">Replay</a></td></tr>`, testGame, testBot, mid)
}
func TestRecentMatches(t *testing.T) {
	page := matchHTML(testMatch) + matchHTML(testOther)
	calls := 0
	c := offline(t, func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "" {
			t.Fatal("public page received a session")
		}
		if r.URL.Path == "/mybots/detail/"+testBot {
			return responseFor(200, encode(botDoc())), nil
		}
		if r.URL.Query().Get("startid") == testVersion {
			resp := responseFor(429, "")
			resp.Header.Set("Retry-After", "73")
			return resp, nil
		}
		calls++
		return responseFor(200, page), nil
	})
	result, e := c.Matches("", "", 1, -1, "")
	if e != nil || result["next_before"] != testMatch || result["returned"] != 1 {
		t.Fatal(result, e)
	}
	result, e = c.Matches("bot", testBot, 10, 1, testMatch)
	if e != nil || result["returned"] != 1 || result["next_before"] != nil {
		t.Fatal(result, e)
	}
	first := result["matches"].([]Object)[0]
	if first["raw_status"] != "已完成" || first["status"] != "finished" || players(first)[0]["name"] != "Demo" || first["selfplay"] != false {
		t.Fatal(first)
	}
	page += `<a href="/globalmatchlist?game=Amazons&amp;startid=` + testVersion + `">more</a>`
	result, e = c.Matches("bot", testBot, 10, 0, "")
	if e != nil || result["returned"] != 0 || result["stop_reason"] != "rate_limited" || result["next_before"] != testVersion || result["retry_after"] != 73 || result["error_code"] != "RATE_LIMITED" {
		t.Fatal(result, e)
	}
	page = strings.ReplaceAll(page, testVersion, testOther)
	result, e = c.Matches("", "", 10, -1, "")
	if e != nil || result["stop_reason"] != "repeated_cursor" || result["returned"] != 2 {
		t.Fatal(result, e)
	}
}
func TestReplayDetails(t *testing.T) {
	page := matchHTML(testMatch)
	c := offline(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/match/") {
			return responseFor(200, replayHTML(testMatch)), nil
		}
		return responseFor(200, page), nil
	})
	v, e := c.Match(testMatch, nil)
	if e != nil || v["game"] != "Amazons" || players(v)[0]["version"] != 1 || players(v)[0]["account_id"] != testAccount || strings.Contains(encode(v), "private") || !strings.Contains(encode(v), "TLE") {
		t.Fatal(v, e)
	}
	page += strings.Replace(matchHTML(testMatch), "Demo", "Other", 1)
	v, e = c.Match(testMatch, nil)
	if e != nil || v["warning"] == nil || players(v)[0]["version"] != nil {
		t.Fatal(v, e)
	}
	for _, s := range []string{"", replayHTML(testOther), strings.Replace(replayHTML(testMatch), "finish", "request", 1), strings.Replace(replayHTML(testMatch), `"1":{"verdict"`, `"3":{"verdict"`, 1)} {
		if _, e := parseReplay(s, testMatch); e == nil {
			t.Fatal("accepted malformed replay")
		}
	}
}
func TestReplayNumbers(t *testing.T) {
	const seed = `"seed":18446744073709551615`
	const response = `"response":[9007199254740993,-9007199254740993]`
	const score = `"score":9007199254740993`
	const log = `[{"0":{` + response + `}},{"output":{"command":"finish","error":0,"display":{"error":-0.0},"content":{"0":9007199254740993,"1":0.0}}}]`
	prefix, _, _ := strings.Cut(replayHTML(testMatch), "_rawLogJSON=")
	prefix = strings.Replace(prefix, `"seed":1`, seed, 1) + "_rawLogJSON="
	for _, raw := range []string{log, encode(log)} {
		page := strings.Replace(matchHTML(testMatch), `class="score">2`, `class="score">9007199254740993`, 1)
		c := offline(t, func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/match/"+testMatch {
				return responseFor(200, prefix+raw+";"), nil
			}
			return responseFor(200, page), nil
		})
		detail, err := c.Match(testMatch, nil)
		if err != nil || detail["judge_error"] != false || detail["warning"] != nil || players(detail)[0]["bot_id"] != testBot {
			t.Fatal(detail, err)
		}
		dir := t.TempDir()
		if result := c.DownloadMatches(dir, []string{testMatch}); result["downloaded"] != 1 {
			t.Fatal(result)
		}
		path := filepath.Join(dir, testMatch+".json")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		cached, err := existingMatch(path, testMatch)
		if err != nil {
			t.Fatal(err)
		}
		for _, text := range []string{encode(detail), string(data), encode(cached)} {
			for _, want := range []string{seed, response, score} {
				if !strings.Contains(text, want) {
					t.Fatalf("lost %s in %s", want, text)
				}
			}
		}
		damaged := strings.Replace(string(data), score, `"score":9007199254740992`, 1)
		if err := os.WriteFile(path, []byte(damaged), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := existingMatch(path, testMatch); err == nil {
			t.Fatal("accepted adjacent but different scores")
		}
		page = strings.Replace(page, "9007199254740993", "9007199254740992", 1)
		detail, err = c.Match(testMatch, nil)
		if err != nil || detail["warning"] == nil || players(detail)[0]["bot_id"] != nil {
			t.Fatal(detail, err)
		}
	}
	if _, err := parseReplay(prefix+encode(log+" {}")+";", testMatch); err == nil {
		t.Fatal("accepted trailing data in a stringified log")
	}
}

func TestMatchFiles(t *testing.T) {
	calls := 0
	c := offline(t, func(r *http.Request) (*http.Response, error) {
		calls++
		switch r.URL.Path {
		case "/match/" + testMatch:
			return responseFor(200, replayHTML(testMatch)), nil
		case "/globalmatchlist":
			return responseFor(200, matchHTML(testMatch)), nil
		case "/match/" + testOther:
			resp := responseFor(429, "")
			resp.Header.Set("Retry-After", "73")
			return resp, nil
		default:
			t.Fatal("unexpected download")
			return nil, nil
		}
	})
	dir := t.TempDir()
	v := c.DownloadMatches(dir, []string{testMatch, testMatch, testOther, testBot})
	if v["requested"] != 3 || v["failed"] != 1 || v["downloaded"] != 1 || v["duplicates"] != 1 || len(v["pending_ids"].([]string)) != 1 {
		t.Fatal(v)
	}
	failure := v["failures"].([]Object)[0]
	if failure["error_code"] != "RATE_LIMITED" || failure["http_status"] != 429 || failure["retry_after"] != 73 {
		t.Fatal(failure)
	}
	v = c.DownloadMatches(dir, []string{testMatch})
	if v["skipped"] != 1 || calls != 3 {
		t.Fatal(v)
	}
	path := filepath.Join(dir, testMatch+".json")
	data, _ := os.ReadFile(path)
	for _, raw := range []string{"", string(data) + " {}", strings.ReplaceAll(string(data), testMatch, testOther), strings.Replace(string(data), `"seat":0`, `"seat":1`, 1), strings.Replace(string(data), `"score":2`, `"score":9`, 1), strings.Replace(string(data), "Demo", `\ud800`, 1)} {
		if e := os.WriteFile(path, []byte(raw), 0600); e != nil {
			t.Fatal(e)
		}
		v = c.DownloadMatches(dir, []string{testMatch})
		if v["failed"] != 1 || calls != 3 {
			t.Fatal(v)
		}
	}
}
