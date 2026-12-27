package botzone

import (
	"encoding/json"
	"strconv"
	"strings"
)

func Subset(o Object, keys ...string) Object {
	r := Object{}
	for _, k := range keys {
		if v, ok := o[k]; ok {
			r[k] = v
		}
	}
	return r
}

func Differences(expected, actual Object) Object {
	out := Object{}
	for k, v := range expected {
		if !Same(v, actual[k]) {
			out[k] = Object{"expected": v, "actual": actual[k]}
		}
	}
	return out
}

func Same(a, b any) bool { return Object{"v": a}.Equal(Object{"v": b}) }

func OrNull(s string) any {
	if s == "" {
		return nil
	}
	return s
}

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

func Number(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case float64:
		return int(n), float64(int(n)) == n
	case json.Number:
		i, e := strconv.Atoi(string(n))
		return i, e == nil
	}
	return 0, false
}
