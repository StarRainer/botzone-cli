package botzone

import (
	"encoding/json"
	"strconv"
	"strings"
)

// Object represents the existing JSON protocol. Field names and nulls are
// significant to callers, including when a command only partially succeeds.
type Object map[string]any

// With updates the receiver in place. Clone first to keep the original fields.
func (o Object) With(extra Object) Object {
	for k, v := range extra {
		o[k] = v
	}
	return o
}

// String returns a string field or the empty string when absent or of another type.
func (o Object) String(key string) string {
	value, _ := o[key].(string)
	return value
}

// Map returns a nested object by reference or nil for a non-object field.
func (o Object) Map(key string) Object { return AsObject(o[key]) }

// AsObject accepts both Object and the maps produced by JSON decoding. The returned
// view shares the original map.
func AsObject(x any) Object {
	switch m := x.(type) {
	case Object:
		return m
	case map[string]any:
		return Object(m)
	}
	return nil
}

// Int returns zero for missing or invalid fields. Use Number when a genuine zero must
// be distinguished from an invalid value.
func (o Object) Int(key string) int {
	n, ok := Number(o[key])
	if !ok {
		return 0
	}
	return n
}

// List reads a decoded array or a list of objects built by a command.
// Use Objects for rows so malformed elements cannot disappear during conversion.
func (o Object) List(key string) []any {
	switch items := o[key].(type) {
	case []any:
		return items
	case []Object:
		if items == nil {
			return nil
		}
		values := make([]any, len(items))
		for i, item := range items {
			values[i] = item
		}
		return values
	}
	return nil
}

// Objects returns ordered rows from an in-memory result or its JSON round trip.
// A valid empty list stays empty. A missing list or any invalid row returns nil.
// Callers may edit the returned maps, which still belong to the source object.
func (o Object) Objects(key string) []Object {
	switch items := o[key].(type) {
	case []Object:
		for _, item := range items {
			if item == nil {
				return nil
			}
		}
		return items
	case []any:
		if items == nil {
			return nil
		}
		rows := make([]Object, len(items))
		for i, item := range items {
			rows[i] = AsObject(item)
			if rows[i] == nil {
				return nil
			}
		}
		return rows
	}
	return nil
}

// Clone makes a shallow copy. Nested objects and lists remain shared.
func (o Object) Clone() Object { return Object{}.With(o) }

// Without makes a shallow copy that omits the requested keys.
func (o Object) Without(keys ...string) Object {
	m := o.Clone()
	for _, k := range keys {
		delete(m, k)
	}
	return m
}

// Equal compares the JSON representations of two objects. It reports false if
// either object cannot be encoded.
func (o Object) Equal(other Object) bool {
	left, err := json.Marshal(o)
	if err != nil {
		return false
	}
	right, err := json.Marshal(other)
	return err == nil && string(left) == string(right)
}

// ValidVersionIDs checks a nonempty history of distinct versions. A Bot and
// its versions have separate IDs, even when a receipt lacks a version number.
func ValidVersionIDs(botID string, ids []string) bool {
	seen := map[string]bool{botID: true}
	for _, id := range ids {
		if !ValidID(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return len(ids) > 0
}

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
