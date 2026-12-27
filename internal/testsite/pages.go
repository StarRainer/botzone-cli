package testsite

import "fmt"

const GameTable = `<table><tr><td itemprop="name">Amazons (亚马逊棋)</td><td itemprop="numberOfPlayers">2</td><td><a href="/game/ranklist/` + Game + `">rank</a></td></tr>
<tr><td itemprop="name">Other (其他棋)</td><td itemprop="numberOfPlayers">2 - 4</td><td><a href="/game/ranklist/` + Other + `">rank</a></td></tr></table>`

// ReplayHTML includes unrelated JavaScript and private global data so tests
// can verify that only the public replay fields are extracted.
func ReplayHTML(id string) string {
	return fmt.Sprintf(`matchID='%s';
var playerNames=[{"name":"[Alice]Demo","id":"%s","imgid":"/avatar/%s.png"},{"name":"Guest"}];
initdata={"seed":1};
globaldata=["private"];
var _rawLogJSON=[{"0":{"response":[1],"debug":"inert"},"1":{"verdict":"TLE"}},{"output":{"command":"finish","content":{"0":2,"1":0}}}];
alert("not executed");`, id, Version, Account)
}

// MatchHTML renders a completed two-player match with a public replay link.
func MatchHTML(matchID string) string {
	return fmt.Sprintf(`<tr><td>today</td><td>Amazons</td><td>已完成</td><td>
<div class="matchresult"><div class="score">2</div><a class="smallusername">Alice</a>`+
		`<a class="botname">Demo <span class="version">1</span></a><a href="/game/ranklist/%s/%s"></a></div>
<div class="matchresult"><div class="score">0</div><a class="username">Guest</a></div></td><td><a href="/match/%s">Replay</a></td></tr>`, Game, Bot, matchID)
}
