// Package botzone implements the platform operations shared by the CLI commands.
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

func (o Object) With(extra Object) Object {
	for k, v := range extra {
		o[k] = v
	}
	return o
}
func (o Object) String(key string) string { s, _ := o[key].(string); return s }
func (o Object) Map(key string) Object    { return AsObject(o[key]) }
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
	switch n := o[key].(type) {
	case int:
		return n
	case float64:
		if n == float64(int(n)) {
			return int(n)
		}
	}
	return 0
}
func (o Object) List(key string) []any { a, _ := o[key].([]any); return a }
func (o Object) Clone() Object         { return Object{}.With(o) }
func (o Object) Without(keys ...string) Object {
	m := o.Clone()
	for _, k := range keys {
		delete(m, k)
	}
	return m
}
func (o Object) Equal(other Object) bool {
	a, e := json.Marshal(o)
	b, f := json.Marshal(other)
	return e == nil && f == nil && string(a) == string(b)
}

var idPattern = regexp.MustCompile("^[a-f0-9]{24}$")

func ValidID(s string) bool { return idPattern.MatchString(s) }
func Timestamp() string     { return time.Now().UTC().Format("2006-01-02T15:04:05-07:00") }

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
	return Issue("AUTH_REQUIRED", phase, "AUTH_REQUIRED: Run botzone auth login in a trusted terminal or configure a local session.", Object{"next_command": []string{"botzone", "auth", "login"}})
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
func ErrorInfo(err error) Object {
	var p *Problem
	// A plain validation failure after submission cannot establish delivery.
	if !errors.As(err, &p) || p.Details["error_code"] == "VALIDATION_FAILED" {
		return Object{"error_code": "WRITE_UNKNOWN"}
	}
	o := Object{}
	for _, k := range []string{"error_code", "cause_code", "http_status", "retry_after", "attempts"} {
		if v, ok := p.Details[k]; ok {
			o[k] = v
		}
	}
	return o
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
