// Package engine runs a trusted local Bot and translates its standard I/O
// to and from the LocalAI protocol.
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

// The engine protocol stays fixed. Botzone's wire format is detected for
// each request so the reply can use the same representation.
type conversation struct {
	coordinateKeys       []string
	engineJSON, wireJSON bool
	requests, responses  []any
	saved                map[string]any
}

// newConversation selects the engine protocol and any game-specific coordinate keys.
func newConversation(game, protocol string) *conversation {
	c := &conversation{engineJSON: protocol == "json", responses: []any{}}
	switch game {
	case "Amazons":
		c.coordinateKeys = []string{"x0", "y0", "x1", "y1", "x2", "y2"}
	case "Ataxx":
		c.coordinateKeys = []string{"x0", "y0", "x1", "y1"}
	}
	return c
}

// compact encodes one line of JSON suitable for a LocalAI request header.
// It escapes non-ASCII runes, including both halves of UTF-16 surrogate pairs.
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

// decode accepts one complete JSON value and preserves number text for conversion.
func decode(raw string) (any, bool) {
	if !json.Valid([]byte(raw)) {
		return nil, false
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var value any
	err := decoder.Decode(&value)
	return value, err == nil
}

// coordinates converts moves between ordered integers and named JSON fields.
// The game determines the order and number of coordinates.
func (c *conversation) coordinates(v any, toJSON bool) (any, error) {
	bad := fmt.Errorf("Expected %d integer coordinates.", len(c.coordinateKeys))
	if toJSON {
		text, ok := v.(string)
		if !ok {
			return v, nil
		}
		parts := strings.Fields(text)
		if len(parts) != len(c.coordinateKeys) {
			return nil, bad
		}
		fields := map[string]int{}
		for i, key := range c.coordinateKeys {
			n, err := strconv.Atoi(parts[i])
			if err != nil {
				return nil, bad
			}
			fields[key] = n
		}
		return fields, nil
	}
	fields, ok := v.(map[string]any)
	if !ok {
		return nil, bad
	}
	values := []string{}
	for _, key := range c.coordinateKeys {
		n, ok := fields[key].(json.Number)
		if !ok {
			return nil, bad
		}
		coordinate, err := n.Int64()
		if err != nil {
			return nil, bad
		}
		values = append(values, strconv.FormatInt(coordinate, 10))
	}
	return strings.Join(values, " "), nil
}

// receive translates a Botzone request into input for the local engine.
// Only a fresh process gets the history and saved state with its request.
func (c *conversation) receive(raw string, continuing bool) (string, error) {
	var request any = raw
	c.wireJSON = false
	trimmed := strings.TrimSpace(raw)
	if c.engineJSON || (len(trimmed) > 0 && strings.ContainsRune("{[\"", rune(trimmed[0]))) {
		if obj, ok := decode(raw); ok {
			request = obj
			c.wireJSON = true
		}
	}

	if c.coordinateKeys != nil {
		// Only the coordinate adapters understand the single-field request wrapper.
		if obj, ok := request.(map[string]any); ok && len(obj) == 1 {
			if value, ok := obj["request"]; ok {
				request = value
			}
		}
		_, isObject := request.(map[string]any)
		if c.engineJSON || isObject {
			var err error
			request, err = c.coordinates(request, c.engineJSON)
			if err != nil {
				return "", err
			}
		}
	}
	text, ok := request.(string)
	if !c.engineJSON && (!ok || strings.TrimSpace(text) == "" || strings.ContainsAny(text, "\r\n")) {
		return "", errors.New("Cannot convert this request to simple I/O. Check the game and protocol.")
	}

	c.requests = append(c.requests, request)
	// A continuing process already has the history. A new process needs the
	// complete exchange and any state returned on its preceding turn.
	if continuing {
		if c.engineJSON {
			return compact(request) + "\n", nil
		}
		return text + "\n", nil
	}
	if c.engineJSON {
		state := map[string]any{"requests": c.requests, "responses": c.responses}
		for k, v := range c.saved {
			state[k] = v
		}
		return compact(state) + "\n", nil
	}

	lines := []string{strconv.Itoa(len(c.requests))}
	for i, response := range c.responses {
		lines = append(lines, c.requests[i].(string), response.(string))
	}
	data, _ := c.saved["data"].(string)
	globalData, _ := c.saved["globaldata"].(string)
	return strings.Join(append(lines, text, data, globalData, ""), "\n"), nil
}

// reply records the engine's response before converting it to Botzone's format.
// It saves state for restarts and enforces the printable ASCII header limit.
func (c *conversation) reply(lines []string, persistent bool) (string, error) {
	if len(lines) == 0 || strings.TrimSpace(lines[0]) == "" {
		return "", errors.New("The local engine returned no response.")
	}
	var response any = lines[0]
	c.saved = map[string]any{}
	if c.engineJSON {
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
		// Simple I/O reserves the second line for debug text.
		c.saved["data"] = lines[2]
		c.saved["globaldata"] = strings.Join(lines[3:], "\n")
	}
	if persistent {
		c.saved = nil
	}

	// Keep history in the engine's format before converting for transmission.
	c.responses = append(c.responses, response)
	if c.coordinateKeys != nil && c.wireJSON != c.engineJSON {
		var err error
		response, err = c.coordinates(response, c.wireJSON)
		if err != nil {
			return "", err
		}
	}
	out, ok := response.(string)
	if c.wireJSON {
		out = compact(response)
	} else if !ok {
		return "", errors.New("Botzone expects simple I/O. No JSON adapter is available for this game.")
	}
	if strings.TrimSpace(out) == "" || len(out) > 8192 ||
		strings.IndexFunc(out, func(r rune) bool { return r < 32 || r > 126 }) >= 0 {
		return "", errors.New("Use a nonempty response of at most 8192 printable ASCII characters.")
	}
	return out, nil
}
