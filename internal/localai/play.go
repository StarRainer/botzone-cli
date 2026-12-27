// Package localai relays one live Botzone match to a trusted local engine.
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

// lineup validates the player count and resolves each distinct Bot to one version.
// Exactly one seat must belong to the local engine.
func lineup(c *bz.Client, game bz.Object, players []string) ([]bz.Object, error) {
	minimum, maximum := game.Int("min_players"), game.Int("max_players")
	if minimum < 1 || maximum < minimum {
		return nil, bz.Invalid("Could not verify the player count. No match was created.")
	}
	if len(players) < minimum || len(players) > maximum {
		count := strconv.Itoa(minimum)
		if maximum != minimum {
			count += " to " + strconv.Itoa(maximum)
		}
		return nil, bz.Invalid(fmt.Sprintf("%s requires %s players. Got %d.", game.String("game"), count, len(players)))
	}

	seats := []bz.Object{}
	bots := map[string]bz.Object{}
	localCount := 0
	for i, id := range players {
		seat := bz.Object{"seat": i, "player": id}
		if id == "me" {
			localCount++
		} else {
			if !bz.ValidID(id) {
				return nil, bz.Invalid("Invalid Bot ID.")
			}
			// Repeated seats for the same Bot must use the same version.
			bot := bots[id]
			if bot == nil {
				var err error
				bot, err = query.Public(c, id, false)
				if err != nil {
					return nil, err
				}
				bots[id] = bot
			}
			if bot["game_id"] != game["game_id"] || bot["disabled"] != false {
				return nil, bz.Invalid(fmt.Sprintf("Seat %d has a Bot for a different game or an unavailable version.", i))
			}
			seat.With(bz.Subset(bot, "version", "version_id"))
		}
		seats = append(seats, seat)
	}
	if localCount != 1 || len(players) < 2 {
		return nil, bz.Invalid("Specify exactly one me and at least one Bot ID.")
	}
	return seats, nil
}

// localResult checks the reported lineup and ranks players by their final scores.
// An aborted match has no rank, and only two-player matches report a win, loss or draw.
func localResult(seat, playerCount int, event localEvent) (bz.Object, error) {
	if len(event.scores) == 0 {
		return bz.Object{"result": "aborted", "scores": []float64{}, "rank": nil}, nil
	}
	if seat != event.seat || len(event.scores) != playerCount {
		return nil, bz.Invalid("The reported seat or player count differs from the initial lineup. Check the replay.")
	}

	// Equal scores share a rank. Only two-player results map to win, loss or draw.
	rank := 1
	for _, score := range event.scores {
		if score > event.scores[seat] {
			rank++
		}
	}
	result := "finished"
	if playerCount == 2 {
		switch {
		case event.scores[seat] > event.scores[1-seat]:
			result = "win"
		case rank == 2:
			result = "loss"
		default:
			result = "draw"
		}
	}
	return bz.Object{"result": result, "rank": rank, "scores": event.scores}, nil
}

// sameMove compares requests after an uncertain delivery.
// It ignores JSON formatting or simple I/O spacing to detect repeated turns.
func sameMove(previous, current string) bool {
	if previous == current {
		return true
	}
	s := strings.TrimSpace(previous)
	if len(s) > 0 && strings.ContainsRune("{[\"", rune(s[0])) {
		var a, b any
		if bz.DecodeGameJSON(previous, &a) && bz.DecodeGameJSON(current, &b) {
			return bz.EqualGameJSON(a, b)
		}
	}
	return slices.Equal(strings.Fields(previous), strings.Fields(current))
}

type localRelay struct {
	api      *localAPI
	matchID  string
	progress io.Writer
	sleep    func(time.Duration) error
}

// next waits for a new turn or final scores, sending the previous reply if present.
// Only a confirmed pre-send failure permits another attempt with the same reply. After
// uncertain delivery it polls without a reply and ignores the previous turn.
func (r *localRelay) next(previous, reply string) (localEvent, error) {
	var empty localEvent
	uncertain := false
	for attempt := 0; attempt < 6; attempt++ {
		if attempt > 0 {
			if err := r.sleep(time.Second); err != nil {
				return empty, err
			}
		}
		if err := r.api.ctx.Err(); err != nil {
			return empty, err
		}
		event, err := r.api.poll(r.matchID, reply)
		switch err {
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
			if event.scores != nil {
				return event, nil
			}
			// Repeated moves are legitimate on confirmed turns. Suppress them
			// only while waiting for evidence that an uncertain move arrived.
			if event.move == "" || (uncertain && sameMove(previous, event.move)) {
				continue
			}
			return event, nil
		default:
			return empty, err
		}
	}

	link := bz.Site + "/match/" + r.matchID
	if uncertain {
		return empty, bz.Invalid("Could not confirm move delivery. Forwarding stopped. Check " + link + " and do not restart automatically.")
	}
	if reply != "" {
		return empty, bz.Invalid("Connection failed. The last move was not sent. Check " + link + ".")
	}
	return empty, bz.Invalid("No next turn or final result received. Check " + link + ".")
}

type localPlayer interface {
	// Decide handles one turn and returns the response to send to Botzone.
	Decide(context.Context, string) (string, error)

	// Persistent reports whether the player requested another turn in the same process.
	Persistent() bool
}

// relay forwards turns until the match ends or delivery can no longer be verified.
// It measures time spent in the local player separately from polling delays.
func (r *localRelay) relay(player localPlayer, seat, playerCount int) (bz.Object, error) {
	var elapsed time.Duration
	var previous, reply string
	var mode any
	for turns := 0; ; turns++ {
		event, err := r.next(previous, reply)
		if err != nil {
			return nil, err
		}
		if err = r.api.ctx.Err(); err != nil {
			return nil, err
		}
		if event.scores != nil {
			result, err := localResult(seat, playerCount, event)
			if err != nil {
				return nil, err
			}
			var average any
			if turns > 0 {
				average = math.RoundToEven(float64(elapsed)/float64(time.Millisecond)*10/float64(turns)) / 10
			}
			return result.With(bz.Object{"turns": turns, "average_ms": average, "running": mode}), nil
		}

		previous = event.move
		start := time.Now()
		reply, err = player.Decide(r.api.ctx, previous)
		if err != nil {
			return nil, bz.Invalid(err.Error())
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

// Play validates the engine, lineup and account before creating a real match.
// It never starts a replacement if creation or move delivery is uncertain.
func Play(c *bz.Client, gameName, path, protocol string, players []string, prompt KeyPrompt, progress io.Writer) (bz.Object, error) {
	path, err := engine.Executable(path)
	if err != nil {
		return nil, bz.Invalid(err.Error())
	}
	game, err := games.Select(c, gameName)
	if err != nil {
		return nil, err
	}
	seats, err := lineup(c, game, players)
	if err != nil {
		return nil, err
	}

	info, page, err := resolveLocalAI(c)
	if err != nil {
		return nil, err
	}
	secret, err := localCredential(c, info, page, prompt)
	if err != nil {
		return nil, err
	}
	accountID := info.String("account_id")
	fmt.Fprintf(progress, "Match account %s. Key source %s.\n", accountID, info["key_source"])

	api := newAPI(c, accountID, secret)
	name := game.String("game")
	matchID, err := api.create(name, seats)
	if err != nil {
		return nil, err
	}
	seat := slices.Index(players, "me")
	link := bz.Site + "/match/" + matchID
	fmt.Fprintf(progress, "Match created at %s. Local seat %d.\n", link, seat)

	player := engine.New(path, name, protocol)
	defer player.Close()
	relay := localRelay{api: api, matchID: matchID, progress: progress, sleep: c.Sleep}
	result, err := relay.relay(player, seat, len(seats))
	if c.Ctx.Err() != nil {
		return nil, bz.Invalid("Local match interrupted. Check the match on Botzone. Do not restart automatically.")
	}
	if err != nil {
		return nil, err
	}
	return info.With(bz.Object{
		"game":     name,
		"match_id": matchID,
		"url":      link,
		"seat":     seat,
		"players":  seats,
		"protocol": protocol,
	}).With(result), nil
}
