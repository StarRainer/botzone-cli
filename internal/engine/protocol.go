// Package engine runs a trusted local Botzone engine without access to the
// relay's Botzone environment variables, HTTP client or account settings.
package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
)

type conversation struct {
	keys                []string
	asJSON, wireJSON    bool
	requests, responses []any
	saved               map[string]any
}

func newConversation(game, protocol string) *conversation {
	c := &conversation{asJSON: protocol == "json", responses: []any{}}
	switch game {
	case "Amazons":
		c.keys = []string{"x0", "y0", "x1", "y1", "x2", "y2"}
	case "Ataxx":
		c.keys = []string{"x0", "y0", "x1", "y1"}
	}
	return c
}
func compact(value any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(value) != nil {
		return ""
	}
	var out strings.Builder
	for _, r := range strings.TrimSuffix(buf.String(), "\n") {
		if r > 126 {
			for _, v := range utf16.Encode([]rune{r}) {
				fmt.Fprintf(&out, "\\u%04x", v)
			}
		} else {
			out.WriteRune(r)
		}
	}
	return out.String()
}
func decode(raw string) (any, bool) {
	if !json.Valid([]byte(raw)) {
		return nil, false
	}
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	var v any
	err := d.Decode(&v)
	return v, err == nil
}
func (c *conversation) coordinates(v any, toJSON bool) (any, error) {
	bad := fmt.Errorf("Expected %d integer coordinates.", len(c.keys))
	if toJSON {
		s, ok := v.(string)
		if !ok {
			return v, nil
		}
		parts := strings.Fields(s)
		if len(parts) != len(c.keys) {
			return nil, bad
		}
		obj := map[string]int{}
		for i, k := range c.keys {
			n, e := strconv.Atoi(parts[i])
			if e != nil {
				return nil, bad
			}
			obj[k] = n
		}
		return obj, nil
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, bad
	}
	values := []string{}
	for _, k := range c.keys {
		n, ok := obj[k].(json.Number)
		if !ok {
			return nil, bad
		}
		v, e := n.Int64()
		if e != nil {
			return nil, bad
		}
		values = append(values, strconv.FormatInt(v, 10))
	}
	return strings.Join(values, " "), nil
}

func (c *conversation) receive(raw string, continuing bool) (string, error) {
	var req any = raw
	c.wireJSON = false
	trim := strings.TrimSpace(raw)
	if c.asJSON || len(trim) > 0 && strings.ContainsRune("{[\"", rune(trim[0])) {
		if obj, ok := decode(raw); ok {
			req = obj
			c.wireJSON = true
		}
	}
	if c.keys != nil {
		if obj, ok := req.(map[string]any); ok && len(obj) == 1 {
			if val, ok := obj["request"]; ok {
				req = val
			}
		}
		_, obj := req.(map[string]any)
		if c.asJSON || obj {
			var e error
			req, e = c.coordinates(req, c.asJSON)
			if e != nil {
				return "", e
			}
		}
	}
	text, ok := req.(string)
	if !c.asJSON && (!ok || strings.TrimSpace(text) == "" || strings.ContainsAny(text, "\r\n")) {
		return "", errors.New("Cannot convert this request to simple I/O. Check the game and protocol.")
	}
	c.requests = append(c.requests, req)
	if c.asJSON {
		if continuing {
			return compact(req) + "\n", nil
		}
		state := map[string]any{"requests": c.requests, "responses": c.responses}
		for k, v := range c.saved {
			state[k] = v
		}
		return compact(state) + "\n", nil
	}
	if continuing {
		return text + "\n", nil
	}
	lines := []string{strconv.Itoa(len(c.requests))}
	for i, response := range c.responses {
		lines = append(lines, c.requests[i].(string), response.(string))
	}
	data, _ := c.saved["data"].(string)
	global, _ := c.saved["globaldata"].(string)
	return strings.Join(append(lines, text, data, global, ""), "\n"), nil
}
func (c *conversation) reply(lines []string, persistent bool) (string, error) {
	if len(lines) == 0 || strings.TrimSpace(lines[0]) == "" {
		return "", errors.New("The local engine returned no response.")
	}
	var response any = lines[0]
	c.saved = map[string]any{}
	if c.asJSON {
		if len(lines) != 1 {
			return "", errors.New("A JSON response must occupy exactly one line.")
		}
		v, _ := decode(lines[0])
		obj, _ := v.(map[string]any)
		var ok bool
		response, ok = obj["response"]
		if !ok {
			return "", errors.New("The JSON reply is missing the response field.")
		}
		for _, k := range []string{"data", "globaldata"} {
			if a, ok := obj[k]; ok {
				c.saved[k] = a
			}
		}
	} else if len(lines) > 2 {
		c.saved["data"] = lines[2]
		c.saved["globaldata"] = strings.Join(lines[3:], "\n")
	}
	if persistent {
		c.saved = nil
	}
	c.responses = append(c.responses, response)
	if c.keys != nil && c.wireJSON != c.asJSON {
		var e error
		response, e = c.coordinates(response, c.wireJSON)
		if e != nil {
			return "", e
		}
	}
	out, ok := response.(string)
	if c.wireJSON {
		out = compact(response)
	} else if !ok {
		return "", errors.New("Botzone expects simple I/O. No JSON adapter is available for this game.")
	}
	if strings.TrimSpace(out) == "" || len(out) > 8192 || strings.IndexFunc(out, func(r rune) bool { return r < 32 || r > 126 }) >= 0 {
		return "", errors.New("Use a nonempty response of at most 8192 printable ASCII characters.")
	}
	return out, nil
}
