package localai

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
)

// parseScore preserves decimal digits until ranking. ParseFloat checks the
// accepted range only. LocalAI also permits spellings such as +2 and 02.5
// that cannot be emitted directly as JSON numbers.
func parseScore(token string) (json.Number, bool) {
	value, err := strconv.ParseFloat(token, 64)
	if err != nil || math.IsInf(value, 0) || math.IsNaN(value) {
		return "", false
	}

	if json.Valid([]byte(token)) {
		return json.Number(token), true
	}

	// Keep every decimal digit when removing a leading sign or redundant
	// zeroes. Only non-decimal Go number literals require a base conversion.
	digits := strings.TrimPrefix(strings.TrimPrefix(token, "+"), "-")
	if strings.HasPrefix(digits, "0x") || strings.HasPrefix(digits, "0X") {
		return json.Number(strconv.FormatFloat(value, 'g', -1, 64)), true
	}
	digits = strings.ReplaceAll(digits, "_", "")
	exponent := ""
	if index := strings.IndexAny(digits, "eE"); index >= 0 {
		digits, exponent = digits[:index], digits[index:]
	}
	digits = strings.TrimLeft(digits, "0")
	if digits == "" || digits[0] == '.' {
		digits = "0" + digits
	}
	digits = strings.TrimSuffix(digits, ".")
	if token[0] == '-' {
		digits = "-" + digits
	}
	number := digits + exponent
	return json.Number(number), json.Valid([]byte(number))
}

// localResult checks the reported lineup and ranks players by their final scores.
// An aborted match has no rank, and only two-player matches report a win, loss or draw.
func localResult(seat, playerCount int, event localEvent) (bz.Object, error) {
	if len(event.scores) == 0 {
		return bz.Object{"result": "aborted", "scores": []json.Number{}, "rank": nil}, nil
	}
	if seat != event.seat || seat < 0 || seat >= playerCount || len(event.scores) != playerCount {
		return nil, bz.Invalid("The reported seat or player count differs from the initial lineup. Check the replay.")
	}

	rank := 1
	if playerCount == 2 {
		result, ok := bz.TwoPlayerResult(event.scores[seat], event.scores[1-seat])
		if !ok {
			return nil, bz.InvalidResponse()
		}
		if result == "loss" {
			rank = 2
		}
		return bz.Object{"result": result, "rank": rank, "scores": event.scores}, nil
	}

	// In a multiplayer match tied seats share a rank. Only strictly higher
	// scores count toward the number of players ahead of this one.
	mine, ok := bz.GameNumber(event.scores[seat])
	if !ok {
		return nil, bz.InvalidResponse()
	}
	for i, score := range event.scores {
		if i == seat {
			continue
		}
		opponent, ok := bz.GameNumber(score)
		if !ok {
			return nil, bz.InvalidResponse()
		}
		if opponent.Cmp(mine) > 0 {
			rank++
		}
	}
	return bz.Object{"result": "finished", "rank": rank, "scores": event.scores}, nil
}
