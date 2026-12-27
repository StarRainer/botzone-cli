package matches

import (
	"net/http"
	"strings"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// TestPlayerLinkScope ensures that links outside a player's block cannot change
// the player's identity or turn a guest match into apparent self-play.
func TestPlayerLinkScope(t *testing.T) {
	page := testsite.MatchHTML(testsite.Match)
	extra := `<a href="/game/ranklist/` + testsite.Game + "/" + testsite.Bot + `">leaderboard</a>`
	page = strings.Replace(page, "Replay</a>", "Replay</a>"+extra, 1)
	client := testsite.Offline(t, func(*http.Request) (*http.Response, error) {
		return testsite.Response(200, page), nil
	})
	out, err := List(client, "", "", 1, -1, "")
	if err != nil {
		t.Fatal(err)
	}
	rows := out.Objects("matches")
	if len(rows) != 1 {
		t.Fatalf("expected one match, got %d", len(rows))
	}
	row := rows[0]
	seats := Players(row)
	if len(seats) != 2 || seats[0]["bot_id"] != testsite.Bot || seats[1]["bot_id"] != nil || row["selfplay"] != false {
		t.Fatalf("outside link changed a player: %v", row)
	}
}

// TestPlayerConflict rejects contradictory links inside one player block on
// both the public list and the account's ladder history.
func TestPlayerConflict(t *testing.T) {
	page := testsite.MatchHTML(testsite.Match)
	for _, extra := range []string{
		`<a href="/game/ranklist/` + testsite.Game + "/" + testsite.Other + `"></a>`,
		`<a onclick="AddFavoriteBot(this,'` + testsite.Other + `')"></a>`,
	} {
		for _, ranked := range []bool{true, false} {
			html := strings.Replace(page, "</a></div>", "</a>"+extra+"</div>", 1)
			if _, _, err := MatchTable(html, ranked); bz.ErrorCode(err) != "VALIDATION_FAILED" {
				t.Errorf("ranked=%t conflicting identifier accepted: %v", ranked, err)
			}
		}
	}
}

// TestMatchRowsRoundTrip checks typed access before and after JSON encoding.
func TestMatchRowsRoundTrip(t *testing.T) {
	rows, _, err := MatchTable(testsite.MatchHTML(testsite.Match), false)
	if err != nil {
		t.Fatal(err)
	}
	parsed := bz.Object{"matches": rows}
	var decoded bz.Object
	if !bz.DecodeGameJSON(testsite.Encode(parsed), &decoded) {
		t.Fatal("decode match")
	}
	for _, result := range []bz.Object{parsed, decoded} {
		matches := result.Objects("matches")
		if len(matches) != 1 {
			t.Fatalf("matches: %v", matches)
		}
		seats := Players(matches[0])
		if len(seats) != 2 || seats[0]["bot_id"] != testsite.Bot || seats[1]["name"] != "Guest" {
			t.Fatalf("players: %v", seats)
		}
	}
}

// TestSeatFields rejects conflicting fields without losing text split across
// inline elements of a single score.
func TestSeatFields(t *testing.T) {
	page := testsite.MatchHTML(testsite.Match)
	const score = `<div class="score">2</div>`
	const version = `<span class="version">1</span>`
	for _, field := range []string{score, version} {
		duplicate := strings.Replace(page, field, field+field, 1)
		if _, _, err := MatchTable(duplicate, false); err == nil {
			t.Errorf("accepted repeated field %s", field)
		}
	}
	split := strings.Replace(page, score, `<div class="score">1<b>2</b></div>`, 1)
	rows, _, err := MatchTable(split, false)
	if err != nil || len(rows) != 1 || len(Players(rows[0])) != 2 || !bz.Same(Players(rows[0])[0]["score"], 12) {
		t.Fatal("lost score text within a single element", rows, err)
	}
}
