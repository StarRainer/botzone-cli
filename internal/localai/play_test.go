package localai

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// TestParsePoll checks event selection, malformed batches, seat counts and ties.
// It distinguishes an absent result from an aborted match.
func TestParsePoll(t *testing.T) {
	body := "1 2\n" + testsite.Match + "\nfirst\n" + testsite.Version + " 1 2 2 0\n" + testsite.Bot + " 0 0"
	event, err := parsePoll(body, testsite.Match)
	if err != nil || event.move != "first" || event.scores != nil {
		t.Fatal(err, event)
	}
	event, err = parsePoll(body, testsite.Bot)
	if err != nil || event.scores == nil || len(event.scores) != 0 {
		t.Fatal(err, event)
	}
	for _, bad := range []string{
		"", "0 1", "0 0\nextra", "1 0\nbad\nmove",
		"0 1\n" + testsite.Match + " 0 2 1 nan",
		"2 0\n" + testsite.Match + "\na\n" + testsite.Match + "\nb",
		"0 1\n" + testsite.Match + " 2 2 1 1",
		"0 1\n" + testsite.Match + " 0 1 1e999",
	} {
		if _, err := parsePoll(bad, testsite.Match); err == nil {
			t.Fatal(bad)
		}
	}
	for _, tc := range []struct {
		scores []json.Number
		result string
		rank   any
	}{
		{[]json.Number{}, "aborted", nil},
		{[]json.Number{"1", "2"}, "loss", 2},
		{[]json.Number{"2", "1"}, "win", 1},
		{[]json.Number{"1", "1"}, "draw", 1},
		{[]json.Number{"4", "1", "5", "4"}, "finished", 2},
	} {
		out, err := localResult(0, len(tc.scores), localEvent{scores: tc.scores})
		if err != nil || out["result"] != tc.result || out["rank"] != tc.rank {
			t.Fatal(out, err)
		}
	}
	if _, err = localResult(0, 2, localEvent{seat: 1, scores: []json.Number{"2", "1"}}); err == nil {
		t.Fatal("wrong seat")
	}
}

// TestLocalAccess checks HTTP error codes and retry delays for creation and polling.
// It also checks that the API key stays out of error reports.
func TestLocalAccess(t *testing.T) {
	for _, tc := range []struct {
		status            int
		pause, body, code string
		delay             any
	}{
		{429, "150", "mockOnly", "RATE_LIMITED", 150},
		{403, "60", "", "RATE_LIMITED", 60},
		{403, "", "", "LOCALAI_ACCESS_DENIED", nil},
		{401, "", "", "LOCALAI_ACCESS_DENIED", nil},
		{503, "90", "", "HTTP_ERROR", 90},
		{429, "0", "", "RATE_LIMITED", 0},
		{400, "", "", "REJECTED", nil},
		{403, "4", "wait for another 150 seconds", "RATE_LIMITED", 150},
	} {
		for _, create := range []bool{false, true} {
			c := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
				resp := testsite.Response(tc.status, tc.body)
				if tc.body == "" {
					resp.ContentLength = 8
				}
				resp.Header.Set("Retry-After", tc.pause)
				return resp, nil
			})
			api := newAPI(c, testsite.Account, "mockOnly")
			var err error
			code := tc.code
			if create {
				_, err = api.create("Game", []bz.Object{{"player": "me"}, {"version_id": testsite.Other}})
				if code == "HTTP_ERROR" {
					code = "WRITE_UNKNOWN"
				}
			} else {
				_, err = api.poll(testsite.Match)
			}
			info := bz.Report(err)
			if bz.ErrorCode(err) != code || info["retry_after"] != tc.delay ||
				strings.Contains(testsite.Encode(info), "mockOnly") ||
				(!create && info["match_id"] != testsite.Match) {
				t.Fatal(info, tc)
			}
		}
	}
}

type fakePlayer struct{ calls int }

// Decide counts local turns and returns a fixed reply for delivery assertions.
func (p *fakePlayer) Decide(context.Context, string) (string, error) {
	p.calls++
	return "PASS", nil
}

// Persistent reports one-shot mode for the fake player.
func (p *fakePlayer) Persistent() bool { return false }

// TestSameMoveNumbers checks numeric equality without rounding large turn numbers.
func TestSameMoveNumbers(t *testing.T) {
	const prev = `{"turn":[9007199254740993],"x":1}`
	if sameMove(prev, `{"x":1,"turn":[9007199254740992]}`) {
		t.Fatal("adjacent large turn numbers were treated as duplicates")
	}
	if !sameMove(prev, `{"x":1.0, "turn": [9007199254740993]}`) {
		t.Fatal("equivalent moves were treated as different turns")
	}
	if sameMove(prev, prev+" {}") {
		t.Fatal("ignored trailing move data")
	}
}

// TestRelayDelivery checks that only known unsent moves are retried.
// Equivalent requests must not trigger another reply while delivery is uncertain.
func TestRelayDelivery(t *testing.T) {
	for _, scenario := range []string{"recovered", "same", "unknown", "unsent", "cancelled", "no-result"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var replies []string
			c := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
				replies = append(replies, r.Header.Get("X-Match-"+testsite.Match))
				turn := len(replies)
				if turn == 1 || (scenario == "same" && turn == 2) {
					if scenario == "cancelled" {
						cancel()
					}
					return testsite.Response(200, "1 0\n"+testsite.Match+"\n"+`{"a":1,"b":2}`), nil
				}
				if scenario == "same" || (scenario == "recovered" && turn == 7) {
					return testsite.Response(200, "0 1\n"+testsite.Match+" 0 2 2 0"), nil
				}
				if scenario == "no-result" {
					return testsite.Response(200, "0 0"), nil
				}
				if turn <= 3 || scenario == "unsent" {
					return nil, notSent
				}
				if turn == 4 {
					return testsite.Response(503, ""), nil
				}
				if turn == 5 {
					return testsite.Response(200, "1 0\n"+testsite.Other+"\nother"), nil
				}
				return testsite.Response(200, "1 0\n"+testsite.Match+"\n"+`{"b": 2,"a":1}`), nil
			})
			c.Ctx = ctx
			log := &bytes.Buffer{}
			relay := localRelay{
				api:      newAPI(c, testsite.Account, "fake"),
				matchID:  testsite.Match,
				progress: log,
				sleep:    c.Sleep,
			}
			p := &fakePlayer{}
			out, err := relay.relay(p, 0, 2)
			switch scenario {
			case "recovered":
				// Two unsent requests may be retried. The 503 makes delivery
				// uncertain, so every later request must omit the reply.
				want := []string{"", "PASS", "PASS", "PASS", "", "", ""}
				if err != nil || out["result"] != "win" || p.calls != 1 || !slices.Equal(replies, want) {
					t.Fatal(err, out, replies)
				}
			case "same":
				if err != nil || p.calls != 2 || out["turns"] != 2 {
					t.Fatal(err, out)
				}
			case "cancelled":
				if err == nil || p.calls != 0 || len(replies) != 1 {
					t.Fatal(err)
				}
			default:
				if err == nil || len(replies) != 7 || p.calls != 1 {
					t.Fatal(err, replies)
				}
				if scenario == "unknown" && (!strings.Contains(err.Error(), testsite.Match) || replies[6] != "") {
					t.Fatal(err, replies)
				}
			}
		})
	}
}

// TestMatchCreation checks seat headers, version reuse and the single creation attempt.
// A missing or malformed receipt must stop the relay before polling.
func TestMatchCreation(t *testing.T) {
	localEnv(t)
	t.Setenv("BOTZONE_USER_ID", testsite.Account)
	t.Setenv(localKeyEnv, "mock/+")
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{"success", "lost", "unsent", "partial", "redirect", "invalid-count", "rejected"} {
		t.Run(scenario, func(t *testing.T) {
			s, c := testsite.Bots(t)
			c.Cookie = ""
			s.Versions = []string{testsite.Version}
			s.Game = testsite.Other
			botReads, created, polls := 0, 0, 0
			s.Extra = func(r *http.Request) (*http.Response, error) {
				if r.Header.Get("Cookie") != "" || r.URL.Scheme != "https" || r.URL.Host != "www.botzone.org.cn" {
					t.Fatal("leaked session or wrong origin")
				}
				switch r.URL.Path {
				case "/games":
					return testsite.Response(200, testsite.GameTable), nil
				case "/mybots/detail/" + testsite.Bot:
					botReads++
					return nil, nil
				}
				if !strings.HasPrefix(r.URL.EscapedPath(), "/api/"+testsite.Account+"/mock%2F%2B/") ||
					r.Header.Get("Cache-Control") != "no-cache" {
					t.Fatal("bad API scope")
				}
				if strings.HasSuffix(r.URL.Path, "/runmatch") {
					created++
					if r.Header.Get("X-Game") != "Other" ||
						r.Header.Get("X-Player-0") != testsite.Version ||
						r.Header.Get("X-Player-1") != "me" ||
						r.Header.Get("X-Player-2") != testsite.Version {
						t.Fatal("invalid seats")
					}
					switch scenario {
					case "lost":
						return nil, io.EOF
					case "unsent":
						return nil, notSent
					case "partial":
						v := testsite.Response(200, testsite.Match)
						v.ContentLength++
						return v, nil
					case "redirect":
						return testsite.Response(302, ""), nil
					case "rejected":
						return testsite.Response(403, ""), nil
					}
					return testsite.Response(200, testsite.Match), nil
				}
				polls++
				return testsite.Response(200, "0 1\n"+testsite.Match+" 1 3 1 4 4"), nil
			}
			players := []string{testsite.Bot, "me", testsite.Bot}
			if scenario == "invalid-count" {
				players = append(players, testsite.Bot, testsite.Bot)
			}
			var log bytes.Buffer
			out, err := Play(c, "Other", path, "json", players, nil, &log)
			if strings.Contains(testsite.Encode(out)+log.String(), "mock") {
				t.Fatal("secret in output")
			}
			if scenario == "invalid-count" {
				if err == nil || botReads+created+polls != 0 {
					t.Fatal(err)
				}
				return
			}
			if botReads != 1 || created != 1 {
				t.Fatal(botReads, created, err)
			}
			if scenario == "success" {
				if err != nil || polls != 1 || out["running"] != nil || out["rank"] != 1 ||
					out["average_ms"] != nil || out["key_source"] != "environment" {
					t.Fatal(out, err)
				}
			} else {
				code := "WRITE_UNKNOWN"
				if scenario == "unsent" {
					code = "CONNECTION_FAILED"
				} else if scenario == "rejected" {
					code = "LOCALAI_ACCESS_DENIED"
				}
				if polls != 0 || bz.ErrorCode(err) != code {
					t.Fatal(err, polls)
				}
			}
		})
	}
}
