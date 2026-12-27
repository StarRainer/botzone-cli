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

var idPattern = regexp.MustCompile("^[a-f0-9]{24}$")

// ValidID recognizes Botzone IDs consisting of 24 lowercase hexadecimal digits.
func ValidID(s string) bool { return idPattern.MatchString(s) }

// Timestamp returns the current UTC time with second precision and an explicit
// numeric offset for the journal.
func Timestamp() string { return time.Now().UTC().Format("2006-01-02T15:04:05-07:00") }

// Problem carries only safe metadata. Never expose raw HTTP, OS or parser errors.
type Problem struct {
	Message string
	Details Object
}

// Error exposes the safe message alone. Report includes the structured details.
func (p *Problem) Error() string { return p.Message }

// Issue builds a structured error. Later details can override earlier fields,
// including the default error code and phase.
func Issue(code, phase, message string, details ...Object) *Problem {
	p := &Problem{message, Object{"error_code": code, "phase": phase}}
	for _, d := range details {
		p.Details.With(d)
	}
	return p
}

// Invalid classifies an input or precondition failure as a validation error.
func Invalid(message string) *Problem { return Issue("VALIDATION_FAILED", "validate", message) }

// InvalidResponse reports malformed data without exposing the response or record.
func InvalidResponse() *Problem {
	return Issue("INVALID_RESPONSE", "read", "Invalid response or record format. Verify the target.")
}

// AuthRequired identifies the failed phase and supplies the login
// command for restoring a session.
func AuthRequired(phase string) *Problem {
	return Issue(
		"AUTH_REQUIRED", phase,
		"AUTH_REQUIRED: Run botzone auth login in a trusted terminal or configure a local session.",
		Object{"next_command": []string{"botzone", "auth", "login"}},
	)
}

// Uncertain marks a write as pending when its outcome needs verification. Callers can
// supply a more specific status or recovery command.
func Uncertain(message string, extra ...Object) *Problem {
	p := Issue("WRITE_UNKNOWN", "submit", message, Object{"status": "pending"})
	for _, d := range extra {
		p.Details.With(d)
	}
	return p
}

// ErrorCode extracts the code from a possibly wrapped Problem, returning an empty
// string for unclassified errors.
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

// Report formats a command failure for JSON output. Unknown errors receive a generic
// message to avoid leaking local or network details.
func Report(err error) Object {
	var p *Problem
	if !errors.As(err, &p) {
		p = Issue("LOCAL_IO", "read", "Local file or network error. Verify the target.")
	}
	return Object{"ok": false, "message": p.Message}.With(p.Details)
}

// ParseObject accepts a single JSON object with an optional UTF-8 byte order mark
// and rejects a top-level null.
func ParseObject(data []byte) (Object, error) {
	var obj Object
	if json.Unmarshal([]byte(strings.TrimPrefix(string(data), "\ufeff")), &obj) != nil || obj == nil {
		return nil, InvalidResponse()
	}
	return obj, nil
}

// OneID requires exactly one distinct candidate and validates it as a Botzone ID.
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
