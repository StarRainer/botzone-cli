package botzone

import (
	"encoding/json"
	"strconv"
	"strings"
)

// Subset copies the requested fields that exist, preserving explicit
// nulls and omitting absent keys.
func Subset(o Object, keys ...string) Object {
	subset := Object{}
	for _, key := range keys {
		if value, ok := o[key]; ok {
			subset[key] = value
		}
	}
	return subset
}

// Differences reports expected and actual values for mismatches, ignoring keys that
// appear only in the actual object.
func Differences(expected, actual Object) Object {
	out := Object{}
	for key, value := range expected {
		if !Same(value, actual[key]) {
			out[key] = Object{"expected": value, "actual": actual[key]}
		}
	}
	return out
}

// Same compares field values by JSON encoding across Go types.
func Same(a, b any) bool { return Object{"v": a}.Equal(Object{"v": b}) }

// OrNull represents an empty optional string as JSON null.
func OrNull(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Truth interprets decoded JSON using the original CLI's truth rules. Null, false,
// zero and empty strings, arrays and objects count as false.
func Truth(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case json.Number:
		mantissa, _, _ := strings.Cut(strings.ToLower(x.String()), "e")
		return strings.Trim(mantissa, "-0.") != ""
	case float64:
		return x != 0
	case int:
		return x != 0
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return true
}

// Number accepts an int, a whole float64 or a decimal integer token. Callers must
// check the boolean before using the result.
func Number(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case float64:
		return int(n), float64(int(n)) == n
	case json.Number:
		value, err := strconv.Atoi(string(n))
		return value, err == nil
	}
	return 0, false
}
