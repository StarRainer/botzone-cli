package botzone

import (
	"encoding/json"
	"io"
	"maps"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

// DecodeGameJSON accepts one JSON value and preserves number tokens so large adjacent
// integers such as turn IDs and random seeds remain distinct.
func DecodeGameJSON(raw string, dst any) bool {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	return decoder.Decode(dst) == nil && decoder.Decode(new(any)) == io.EOF
}

// GameNumber converts supported numeric values to rationals for exact comparisons.
// For float64 it uses the shortest round-tripping decimal.
func GameNumber(v any) (*big.Rat, bool) {
	switch n := v.(type) {
	case json.Number:
		return new(big.Rat).SetString(n.String())
	case int:
		return big.NewRat(int64(n), 1), true
	case float64:
		return new(big.Rat).SetString(strconv.FormatFloat(n, 'g', -1, 64))
	}
	return nil, false
}

// TwoPlayerResult compares the unrounded scores from one seat's perspective.
// Both recorded and live matches use the same win, loss and draw rules.
func TwoPlayerResult(score, opponent any) (string, bool) {
	mine, ok := GameNumber(score)
	if !ok {
		return "", false
	}
	theirs, ok := GameNumber(opponent)
	if !ok {
		return "", false
	}
	switch mine.Cmp(theirs) {
	case 1:
		return "win", true
	case -1:
		return "loss", true
	default:
		return "draw", true
	}
}

// EqualGameJSON compares numeric values exactly while allowing different JSON spellings
// of the same number (for example, 1 and 1.0).
func EqualGameJSON(a, b any) bool {
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		return ok && maps.EqualFunc(x, y, EqualGameJSON)
	case []any:
		y, ok := b.([]any)
		return ok && slices.EqualFunc(x, y, EqualGameJSON)
	case json.Number, int, float64:
		if a == b {
			return true
		}
		left, ok := GameNumber(a)
		right, valid := GameNumber(b)
		return ok && valid && left.Cmp(right) == 0
	default:
		return a == b
	}
}
