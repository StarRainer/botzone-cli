// Package botzone provides the shared HTTP client, session and wire format.
package botzone

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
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

func (o Object) String(key string) string {
	value, _ := o[key].(string)
	return value
}

func (o Object) Map(key string) Object { return AsObject(o[key]) }

func AsObject(x any) Object {
	switch m := x.(type) {
	case Object:
		return m
	case map[string]any:
		return Object(m)
	}
	return nil
}

func (o Object) Int(key string) int {
	n, ok := Number(o[key])
	if !ok {
		return 0
	}
	return n
}

func (o Object) List(key string) []any {
	items, _ := o[key].([]any)
	return items
}

// Clone makes a shallow copy. Nested objects and lists remain shared.
func (o Object) Clone() Object { return Object{}.With(o) }

func (o Object) Without(keys ...string) Object {
	m := o.Clone()
	for _, k := range keys {
		delete(m, k)
	}
	return m
}

func (o Object) Equal(other Object) bool {
	left, err := json.Marshal(o)
	if err != nil {
		return false
	}
	right, err := json.Marshal(other)
	return err == nil && string(left) == string(right)
}

var idPattern = regexp.MustCompile("^[a-f0-9]{24}$")

func ValidID(s string) bool { return idPattern.MatchString(s) }

func Timestamp() string { return time.Now().UTC().Format("2006-01-02T15:04:05-07:00") }

// Problem carries only safe metadata. Never expose raw HTTP, OS or parser errors.
type Problem struct {
	Message string
	Details Object
}

func (p *Problem) Error() string { return p.Message }

func Issue(code, phase, message string, details ...Object) *Problem {
	p := &Problem{message, Object{"error_code": code, "phase": phase}}
	for _, d := range details {
		p.Details.With(d)
	}
	return p
}

func Invalid(message string) *Problem { return Issue("VALIDATION_FAILED", "validate", message) }

func InvalidResponse() *Problem {
	return Issue("INVALID_RESPONSE", "read", "Invalid response or record format. Verify the target.")
}

func AuthRequired(phase string) *Problem {
	return Issue(
		"AUTH_REQUIRED", phase,
		"AUTH_REQUIRED: Run botzone auth login in a trusted terminal or configure a local session.",
		Object{"next_command": []string{"botzone", "auth", "login"}},
	)
}

func Uncertain(message string, extra ...Object) *Problem {
	p := Issue("WRITE_UNKNOWN", "submit", message, Object{"status": "pending"})
	for _, d := range extra {
		p.Details.With(d)
	}
	return p
}

func ErrorCode(err error) string {
	var p *Problem
	if errors.As(err, &p) {
		return p.Details.String("error_code")
	}
	return ""
}

// ErrorInfo limits saved write failures to fields useful for recovery.
func ErrorInfo(err error) Object {
	var p *Problem
	// A plain validation failure after submission cannot establish delivery.
	if !errors.As(err, &p) || p.Details["error_code"] == "VALIDATION_FAILED" {
		return Object{"error_code": "WRITE_UNKNOWN"}
	}
	return Subset(p.Details, "error_code", "cause_code", "http_status", "retry_after", "attempts")
}

func Report(err error) Object {
	var p *Problem
	if !errors.As(err, &p) {
		p = Issue("LOCAL_IO", "read", "Local file or network error. Verify the target.")
	}
	return Object{"ok": false, "message": p.Message}.With(p.Details)
}

func ParseObject(data []byte) (Object, error) {
	var obj Object
	if json.Unmarshal([]byte(strings.TrimPrefix(string(data), "\ufeff")), &obj) != nil || obj == nil {
		return nil, InvalidResponse()
	}
	return obj, nil
}

func OneID(ids map[string]bool) (string, error) {
	if len(ids) == 1 {
		for id := range ids {
			if ValidID(id) {
				return id, nil
			}
		}
	}
	return "", Invalid(fmt.Sprintf("Expected one ID, found %d.", len(ids)))
}
