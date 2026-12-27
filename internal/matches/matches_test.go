package matches

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// TestRecentMatches checks public pagination and Bot version filters, including the
// resume cursor after a rate limit and the stop condition for a repeated cursor.
func TestRecentMatches(t *testing.T) {
	page := testsite.MatchHTML(testsite.Match) + testsite.MatchHTML(testsite.Other)
	client := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "" {
			t.Fatal("public page received a session")
		}
		if r.URL.Path == "/mybots/detail/"+testsite.Bot {
			return testsite.Response(200, testsite.Encode(testsite.BotDoc())), nil
		}
		if r.URL.Query().Get("startid") == testsite.Version {
			resp := testsite.Response(429, "")
			resp.Header.Set("Retry-After", "73")
			return resp, nil
		}
		return testsite.Response(200, page), nil
	})
	result, err := List(client, "", "", 1, -1, "")
	if err != nil || result["next_before"] != testsite.Match || result["returned"] != 1 {
		t.Fatal(result, err)
	}
	result, err = List(client, "bot", testsite.Bot, 10, 1, testsite.Match)
	if err != nil || result["returned"] != 1 || result["next_before"] != nil {
		t.Fatal(result, err)
	}
	first := result["matches"].([]bz.Object)[0]
	if first["raw_status"] != "已完成" ||
		first["status"] != "finished" ||
		Players(first)[0]["name"] != "Demo" ||
		first["selfplay"] != false {
		t.Fatal(first)
	}
	page += `<a href="/globalmatchlist?game=Amazons&amp;startid=` + testsite.Version + `">more</a>`
	result, err = List(client, "bot", testsite.Bot, 10, 0, "")
	if err != nil ||
		result["returned"] != 0 ||
		result["stop_reason"] != "rate_limited" ||
		result["next_before"] != testsite.Version ||
		result["retry_after"] != 73 ||
		result["error_code"] != "RATE_LIMITED" {
		t.Fatal(result, err)
	}
	page = strings.ReplaceAll(page, testsite.Version, testsite.Other)
	result, err = List(client, "", "", 10, -1, "")
	if err != nil || result["stop_reason"] != "repeated_cursor" || result["returned"] != 2 {
		t.Fatal(result, err)
	}
}

// TestReplayDetails checks that only consistent public metadata is added to each seat
// and rejects unfinished logs and actions for nonexistent players.
func TestReplayDetails(t *testing.T) {
	page := testsite.MatchHTML(testsite.Match)
	client := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/match/") {
			return testsite.Response(200, testsite.ReplayHTML(testsite.Match)), nil
		}
		return testsite.Response(200, page), nil
	})
	result, err := Detail(client, testsite.Match, nil)
	if err != nil ||
		result["game"] != "Amazons" ||
		Players(result)[0]["version"] != 1 ||
		Players(result)[0]["account_id"] != testsite.Account ||
		strings.Contains(testsite.Encode(result), "private") ||
		!strings.Contains(testsite.Encode(result), "TLE") {
		t.Fatal(result, err)
	}
	page += strings.Replace(testsite.MatchHTML(testsite.Match), "Demo", "Other", 1)
	result, err = Detail(client, testsite.Match, nil)
	if err != nil || result["warning"] == nil || Players(result)[0]["version"] != nil {
		t.Fatal(result, err)
	}
	replay := testsite.ReplayHTML(testsite.Match)
	for _, invalid := range []string{
		"",
		testsite.ReplayHTML(testsite.Other),
		strings.Replace(replay, "finish", "request", 1),
		strings.Replace(replay, `"1":{"verdict"`, `"3":{"verdict"`, 1),
	} {
		if _, err := parseReplay(invalid, testsite.Match); err == nil {
			t.Fatal("accepted malformed replay")
		}
	}
}

// TestReplayNumbers checks that large integers survive both replay encodings and the
// local file round trip. A score off by one must still fail verification.
func TestReplayNumbers(t *testing.T) {
	const seed = `"seed":18446744073709551615`
	const response = `"response":[9007199254740993,-9007199254740993]`
	const score = `"score":9007199254740993`
	const log = `[{"0":{` + response + `}},{"output":{"command":"finish","error":0,"display":{"error":-0.0},"content":{"0":9007199254740993,"1":0.0}}}]`
	prefix, _, _ := strings.Cut(testsite.ReplayHTML(testsite.Match), "_rawLogJSON=")
	prefix = strings.Replace(prefix, `"seed":1`, seed, 1) + "_rawLogJSON="
	for _, raw := range []string{log, testsite.Encode(log)} {
		page := strings.Replace(testsite.MatchHTML(testsite.Match), `class="score">2`, `class="score">9007199254740993`, 1)
		client := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/match/"+testsite.Match {
				return testsite.Response(200, prefix+raw+";"), nil
			}
			return testsite.Response(200, page), nil
		})
		detail, err := Detail(client, testsite.Match, nil)
		if err != nil ||
			detail["judge_error"] != false ||
			detail["warning"] != nil ||
			Players(detail)[0]["bot_id"] != testsite.Bot {
			t.Fatal(detail, err)
		}
		dir := t.TempDir()
		if result := Download(client, dir, []string{testsite.Match}); result["downloaded"] != 1 {
			t.Fatal(result)
		}
		path := filepath.Join(dir, testsite.Match+".json")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		cached, err := existingMatch(path, testsite.Match)
		if err != nil {
			t.Fatal(err)
		}
		for _, text := range []string{testsite.Encode(detail), string(data), testsite.Encode(cached)} {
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
		if _, err := existingMatch(path, testsite.Match); err == nil {
			t.Fatal("accepted adjacent but different scores")
		}
		page = strings.Replace(page, "9007199254740993", "9007199254740992", 1)
		detail, err = Detail(client, testsite.Match, nil)
		if err != nil || detail["warning"] == nil || Players(detail)[0]["bot_id"] != nil {
			t.Fatal(detail, err)
		}
	}
	if _, err := parseReplay(prefix+testsite.Encode(log+" {}")+";", testsite.Match); err == nil {
		t.Fatal("accepted trailing data in a stringified log")
	}
}

// TestMatchFiles checks deduplication, partial downloads and local reuse.
// A damaged replay must be reported without fetching a replacement.
func TestMatchFiles(t *testing.T) {
	calls := 0
	client := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
		calls++
		switch r.URL.Path {
		case "/match/" + testsite.Match:
			return testsite.Response(200, testsite.ReplayHTML(testsite.Match)), nil
		case "/globalmatchlist":
			return testsite.Response(200, testsite.MatchHTML(testsite.Match)), nil
		case "/match/" + testsite.Other:
			resp := testsite.Response(429, "")
			resp.Header.Set("Retry-After", "73")
			return resp, nil
		default:
			t.Fatal("unexpected download")
			return nil, nil
		}
	})
	dir := t.TempDir()
	result := Download(client, dir, []string{testsite.Match, testsite.Match, testsite.Other, testsite.Bot})
	if result["requested"] != 3 ||
		result["failed"] != 1 ||
		result["downloaded"] != 1 ||
		result["duplicates"] != 1 ||
		len(result["pending_ids"].([]string)) != 1 {
		t.Fatal(result)
	}
	failure := result["failures"].([]bz.Object)[0]
	if failure["error_code"] != "RATE_LIMITED" || failure["http_status"] != 429 || failure["retry_after"] != 73 {
		t.Fatal(failure)
	}
	result = Download(client, dir, []string{testsite.Match})
	if result["skipped"] != 1 || calls != 3 {
		t.Fatal(result)
	}
	path := filepath.Join(dir, testsite.Match+".json")
	data, _ := os.ReadFile(path)
	original := string(data)
	for _, raw := range []string{
		"",
		original + " {}",
		strings.ReplaceAll(original, testsite.Match, testsite.Other),
		strings.Replace(original, `"seat":0`, `"seat":1`, 1),
		strings.Replace(original, `"score":2`, `"score":9`, 1),
		strings.Replace(original, "Demo", `\ud800`, 1),
	} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		result = Download(client, dir, []string{testsite.Match})
		if result["failed"] != 1 || calls != 3 {
			t.Fatal(result)
		}
	}
}

// TestEquivalentScoreSpellings checks that equivalent decimal scores share one
// representation without losing precision on large values.
func TestEquivalentScoreSpellings(t *testing.T) {
	for raw, want := range map[string]string{"002.000": "2", "-0.00": "0", "0010.2500": "10.25", "9007199254740993.00": "9007199254740993"} {
		if got := testsite.Encode(parseMatchScore(raw)); got != want {
			t.Errorf("score %s encoded as %s, want %s", raw, got, want)
		}
	}
}
