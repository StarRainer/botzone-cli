package localai

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
)

type localAPI struct {
	ctx       context.Context
	transport http.RoundTripper
	prefix    string
}

type localEvent struct {
	move   string
	seat   int
	scores []float64 // nil means no result, an empty slice means aborted
}

var (
	notSent         = errors.New("could not connect before sending")
	deliveryUnknown = errors.New("LocalAI delivery is unknown")
	pollHeader      = regexp.MustCompile(`^([0-9]+) +([0-9]+)$`)
	pauseSeconds    = regexp.MustCompile(`(?i)wait (?:for )?(?:another )?([0-9]{1,10}) seconds?`)
)

func parsePoll(body, mid string) (localEvent, error) {
	var ev localEvent
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	header := pollHeader.FindStringSubmatch(lines[0])
	bad := bz.Invalid("Invalid LocalAI response. Check the account and connection.")
	if header == nil {
		return ev, bad
	}
	moves, e := strconv.Atoi(header[1])
	results, f := strconv.Atoi(header[2])
	if e != nil || f != nil || moves > len(lines)/2 || results >= len(lines) || 1+2*moves+results != len(lines) {
		return ev, bad
	}
	seen := map[string]bool{}
	for i := 1; i <= 2*moves; i += 2 {
		id, move := lines[i], lines[i+1]
		if !bz.ValidID(id) || seen[id] || strings.TrimSpace(move) == "" {
			return ev, bad
		}
		seen[id] = true
		if id == mid {
			ev.move = move
		}
	}
	clear(seen)
	for _, line := range lines[1+2*moves:] {
		parts := strings.Fields(line)
		if len(parts) < 3 || !bz.ValidID(parts[0]) || seen[parts[0]] {
			return ev, bad
		}
		seen[parts[0]] = true
		seat, e := strconv.Atoi(parts[1])
		n, f := strconv.Atoi(parts[2])
		if e != nil || f != nil || n != len(parts)-3 || n > 0 && (seat < 0 || seat >= n) {
			return ev, bad
		}
		scores := make([]float64, n)
		for j, v := range parts[3:] {
			value, e := strconv.ParseFloat(v, 64)
			if e != nil || math.IsInf(value, 0) || math.IsNaN(value) {
				return ev, bad
			}
			scores[j] = value
		}
		if parts[0] == mid {
			ev.seat = seat
			ev.scores = scores
		}
	}
	return ev, nil
}

func localAccess(status int, body string, delay any, mid string) error {
	info := bz.Object{"http_status": status}
	phase := "create"
	if mid != "" {
		phase = "poll"
		info["match_id"] = mid
	}
	if status == 403 || status == 429 {
		if s := bz.Capture(pauseSeconds, body); s != "" {
			v, _ := strconv.Atoi(s)
			h, _ := delay.(int)
			delay = max(v, h)
		}
		if status == 429 || delay != nil {
			return bz.Issue("RATE_LIMITED", phase, "Botzone is rate limiting requests. Pause requests.", info, bz.Object{"retry_after": delay})
		}
	}
	if status == 401 || status == 403 {
		return bz.Issue("LOCALAI_ACCESS_DENIED", phase, "LocalAI access denied. Check account permissions and key settings. Do not retry automatically.", info, bz.Object{"next_command": []string{"botzone", "localai", "key", "check"}})
	}
	if status >= 400 && status < 500 && status != 408 {
		return bz.Issue("REJECTED", phase, fmt.Sprintf("Botzone rejected the LocalAI request (HTTP %d).", status), info)
	}
	if status == 408 || status >= 500 {
		if delay == nil {
			return deliveryUnknown
		}
		code := "HTTP_ERROR"
		if mid == "" {
			code = "WRITE_UNKNOWN"
		}
		return bz.Issue(code, phase, "Botzone is temporarily unavailable. Pause and check the original match later. Do not start another match.", info, bz.Object{"retry_after": delay, "status": "pending"})
	}
	return nil
}

func newAPI(c *bz.Client, uid, key string) *localAPI {
	// The API uses GET for side effects. A fresh HTTP/1 connection prevents
	// automatic retries on a reused connection. RoundTrip never follows redirects.
	transport := c.HTTP.Transport
	if transport == nil {
		transport = &http.Transport{DialContext: (&net.Dialer{Timeout: 10 * time.Second}).DialContext, TLSHandshakeTimeout: 10 * time.Second, DisableKeepAlives: true, DisableCompression: true}
	}
	encoded := strings.ReplaceAll(url.QueryEscape(key), "+", "%20")
	return &localAPI{c.Ctx, transport, bz.Site + "/api/" + uid + "/" + encoded + "/"}
}

func printable(s string) bool {
	return s != "" && strings.IndexFunc(s, func(r rune) bool { return r < 32 || r > 126 }) < 0
}

func (api *localAPI) request(mid string, h http.Header) (string, error) {
	action, timeout := "localai", 15*time.Second
	if mid == "" {
		action, timeout = "runmatch", 55*time.Second
	}
	if api.ctx.Err() != nil {
		return "", api.ctx.Err()
	}
	ctx, cancel := context.WithTimeout(api.ctx, timeout)
	defer cancel()
	var connected atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }})
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, api.prefix+action, nil)
	if e != nil {
		return "", bz.Invalid("Invalid LocalAI request.")
	}
	req.Header = h
	h.Set("Cache-Control", "no-cache")
	resp, e := api.transport.RoundTrip(req)
	if e != nil {
		_, realTransport := api.transport.(*http.Transport)
		if e == notSent || realTransport && !connected.Load() {
			return "", notSent
		}
		return "", deliveryUnknown
	}
	raw, e := bz.ReadBounded(resp, 1<<20)
	body := ""
	if e == nil && utf8.Valid(raw) {
		body = strings.TrimSpace(string(raw))
	} else if resp.StatusCode < 400 {
		return "", deliveryUnknown
	}
	if e := localAccess(resp.StatusCode, body, bz.RetryAfter(resp.Header), mid); e != nil {
		return "", e
	}
	if resp.StatusCode != 200 {
		if mid == "" {
			return "", deliveryUnknown
		}
		return "", bz.Invalid("The LocalAI endpoint rejected the request.")
	}
	return body, nil
}

func (api *localAPI) create(game string, seats []bz.Object) (string, error) {
	if !printable(game) || len(seats) < 2 {
		return "", bz.Invalid("Invalid game or player count.")
	}
	h := http.Header{}
	h.Set("X-Game", game)
	locals := 0
	for i, seat := range seats {
		id := seat.String("version_id")
		if seat["player"] == "me" {
			id = "me"
			locals++
		} else if !bz.ValidID(id) {
			return "", bz.Invalid("Invalid player version.")
		}
		h.Set("X-Player-"+strconv.Itoa(i), id)
	}
	if locals != 1 {
		return "", bz.Invalid("Specify exactly one local player.")
	}
	mid, e := api.request("", h)
	switch {
	case e == notSent:
		return "", bz.Issue("CONNECTION_FAILED", "create", "The match creation request was not sent.")
	case e == deliveryUnknown || e == nil && !bz.ValidID(mid):
		return "", bz.Uncertain("Match creation is unconfirmed. Check your Botzone history. Do not start another match.", bz.Object{"phase": "create"})
	case e != nil:
		return "", e
	}
	return mid, nil
}

func (api *localAPI) poll(mid, reply string) (localEvent, error) {
	if !bz.ValidID(mid) || reply != "" && !printable(reply) {
		return localEvent{}, bz.Invalid("Invalid LocalAI request.")
	}
	h := http.Header{}
	if reply != "" {
		h.Set("X-Match-"+mid, reply)
	}
	body, e := api.request(mid, h)
	if e != nil {
		return localEvent{}, e
	}
	return parsePoll(body, mid)
}
