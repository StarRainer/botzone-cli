package testsite

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
)

// RankRow builds a leaderboard row with distinct Bot and version IDs so tests can
// check which identifier each column represents.
func RankRow(rank int, botID, authorID, versionID string, version int) string {
	return fmt.Sprintf(
		`<tr data-botid="%s"><td>%d</td><td itemprop="name">Demo</td>`+
			`<td itemprop="author"><a href="/account/%s">Alice</a></td>`+
			`<td>1000</td><td>Amazons</td><td itemprop="version">%d</td>`+
			`<td><button class="btnCopyID" onclick="Botzone.copy('%s')"></button></td></tr>`,
		botID, rank, authorID, version, versionID,
	)
}

// RankSite adds anonymous leaderboard and game catalog responses to an offline
// account with a single Bot version.
func RankSite(t *testing.T) (*BotSite, *bz.Client) {
	t.Helper()
	s, c := Bots(t)
	s.Versions = []string{Version}
	s.Extra = func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/game/ranklist/") {
			if r.Header.Get("Cookie") != "" {
				t.Fatal("ranking should be anonymous")
			}
			latest := len(s.Versions) - 1
			if latest < 0 {
				t.Fatal("ranking requires a Bot version")
			}
			return Response(200, RankRow(1, s.ID, s.Author, s.Versions[latest], latest)), nil
		}
		if r.URL.Path == "/games" {
			return Response(200, GameTable), nil
		}
		return nil, nil
	}
	return s, c
}
