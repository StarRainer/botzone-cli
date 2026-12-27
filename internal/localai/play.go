package localai

import (
	"context"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/StarRainer/botzone-cli/internal/bot/query"
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/engine"
	games "github.com/StarRainer/botzone-cli/internal/game"
)

func lineup(c *bz.Client, game bz.Object, players []string) ([]bz.Object, error) {
	low, high := game.Int("min_players"), game.Int("max_players")
	if low < 1 || high < low {
		return nil, bz.Invalid("Could not verify the player count. No match was created.")
	}
	if len(players) < low || len(players) > high {
		count := strconv.Itoa(low)
		if high != low {
			count += " to " + strconv.Itoa(high)
		}
		return nil, bz.Invalid(fmt.Sprintf("%s requires %s players. Got %d.", game.String("game"), count, len(players)))
	}
	seats := []bz.Object{}
	bots := map[string]bz.Object{}
	local := 0
	for i, id := range players {
		p := bz.Object{"seat": i, "player": id}
		if id == "me" {
			local++
		} else {
			if !bz.ValidID(id) {
				return nil, bz.Invalid("Invalid Bot ID.")
			}
			b := bots[id]
			if b == nil {
				var e error
				b, e = query.Public(c, id, false)
				if e != nil {
					return nil, e
				}
				bots[id] = b
			}
			if b["game_id"] != game["game_id"] || b["disabled"] != false {
				return nil, bz.Invalid(fmt.Sprintf("Seat %d has a Bot for a different game or an unavailable version.", i))
			}
			p.With(bz.Subset(b, "version", "version_id"))
		}
		seats = append(seats, p)
	}
	if local != 1 || len(players) < 2 {
		return nil, bz.Invalid("Specify exactly one me and at least one Bot ID.")
	}
	return seats, nil
}

func localResult(seat, n int, ev localEvent) (bz.Object, error) {
	if len(ev.scores) == 0 {
		return bz.Object{"result": "aborted", "scores": []float64{}, "rank": nil}, nil
	}
	if seat != ev.seat || len(ev.scores) != n {
		return nil, bz.Invalid("The reported seat or player count differs from the initial lineup. Check the replay.")
	}
	rank := 1
	for _, score := range ev.scores {
		if score > ev.scores[seat] {
			rank++
		}
	}
	result := "finished"
	if n == 2 {
		switch {
		case ev.scores[seat] > ev.scores[1-seat]:
			result = "win"
		case rank == 2:
			result = "loss"
		default:
			result = "draw"
		}
	}
	return bz.Object{"result": result, "rank": rank, "scores": ev.scores}, nil
}

func sameMove(prev, current string) bool {
	if prev == current {
		return true
	}
	s := strings.TrimSpace(prev)
	if len(s) > 0 && strings.ContainsRune("{[\"", rune(s[0])) {
		var a, b any
		if bz.DecodeGameJSON(prev, &a) && bz.DecodeGameJSON(current, &b) {
			return bz.EqualGameJSON(a, b)
		}
	}
	return slices.Equal(strings.Fields(prev), strings.Fields(current))
}

type localRelay struct {
	api      *localAPI
	mid      string
	progress io.Writer
	sleep    func(time.Duration) error
}

func (r *localRelay) next(prev, reply string) (localEvent, error) {
	var empty localEvent
	uncertain := false
	for i := 0; i < 6; i++ {
		if i > 0 {
			if e := r.sleep(time.Second); e != nil {
				return empty, e
			}
		}
		if e := r.api.ctx.Err(); e != nil {
			return empty, e
		}
		ev, e := r.api.poll(r.mid, reply)
		switch e {
		case notSent:
			continue
		case deliveryUnknown:
			if reply != "" {
				uncertain = true
				reply = ""
				fmt.Fprintln(r.progress, "Move delivery is unconfirmed. Pausing moves and checking the original match.")
			}
			continue
		case nil:
			reply = ""
			if ev.scores != nil || ev.move != "" && !(uncertain && sameMove(prev, ev.move)) {
				return ev, nil
			}
		default:
			return empty, e
		}
	}
	link := bz.Site + "/match/" + r.mid
	if uncertain {
		return empty, bz.Invalid("Could not confirm move delivery. Forwarding stopped. Check " + link + " and do not restart automatically.")
	}
	if reply != "" {
		return empty, bz.Invalid("Connection failed. The last move was not sent. Check " + link + ".")
	}
	return empty, bz.Invalid("No next turn or final result received. Check " + link + ".")
}

type localPlayer interface {
	Decide(context.Context, string) (string, error)
	Persistent() bool
}

func (r *localRelay) relay(player localPlayer, seat, n int) (bz.Object, error) {
	var elapsed time.Duration
	var prev, reply string
	var mode any
	for turns := 0; ; turns++ {
		ev, e := r.next(prev, reply)
		if e != nil {
			return nil, e
		}
		if e = r.api.ctx.Err(); e != nil {
			return nil, e
		}
		if ev.scores != nil {
			result, e := localResult(seat, n, ev)
			if e != nil {
				return nil, e
			}
			var average any
			if turns > 0 {
				average = math.RoundToEven(float64(elapsed)/float64(time.Millisecond)*10/float64(turns)) / 10
			}
			return result.With(bz.Object{"turns": turns, "average_ms": average, "running": mode}), nil
		}
		prev = ev.move
		start := time.Now()
		reply, e = player.Decide(r.api.ctx, prev)
		if e != nil {
			return nil, bz.Invalid(e.Error())
		}
		elapsed += time.Since(start)
		mode = "normal"
		if player.Persistent() {
			mode = "persistent"
		}
		if turns == 0 {
			fmt.Fprintf(r.progress, "First local move complete. Running in %s mode.\n", mode)
		}
	}
}

func Play(c *bz.Client, gameName, path, protocol string, players []string, prompt KeyPrompt, progress io.Writer) (bz.Object, error) {
	path, e := engine.Executable(path)
	if e != nil {
		return nil, bz.Invalid(e.Error())
	}
	game, e := games.Select(c, gameName)
	if e != nil {
		return nil, e
	}
	seats, e := lineup(c, game, players)
	if e != nil {
		return nil, e
	}
	info, page, e := resolveLocalAI(c)
	if e != nil {
		return nil, e
	}
	secret, e := localCredential(c, info, page, prompt)
	if e != nil {
		return nil, e
	}
	uid := info.String("account_id")
	fmt.Fprintf(progress, "Match account %s. Key source %s.\n", uid, info["key_source"])
	api := newAPI(c, uid, secret)
	name := game.String("game")
	mid, e := api.create(name, seats)
	if e != nil {
		return nil, e
	}
	seat := slices.Index(players, "me")
	link := bz.Site + "/match/" + mid
	fmt.Fprintf(progress, "Match created at %s. Local seat %d.\n", link, seat)
	player := engine.New(path, name, protocol)
	defer player.Close()
	r := localRelay{api, mid, progress, c.Sleep}
	result, e := r.relay(player, seat, len(seats))
	if c.Ctx.Err() != nil {
		return nil, bz.Invalid("Local match interrupted. Check the match on Botzone. Do not restart automatically.")
	}
	if e != nil {
		return nil, e
	}
	return info.With(bz.Object{"game": name, "match_id": mid, "url": link, "seat": seat, "players": seats, "protocol": protocol}).With(result), nil
}
