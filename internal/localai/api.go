package localai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	scores []json.Number // nil means no result, an empty slice means aborted
}

var (
	notSent         = errors.New("could not connect before sending")
	deliveryUnknown = errors.New("LocalAI delivery is unknown")
	pollHeader      = regexp.MustCompile(`^([0-9]+) +([0-9]+)$`)
	pauseSeconds    = regexp.MustCompile(`(?i)wait (?:for )?(?:another )?([0-9]{1,10}) seconds?`)
)

// parsePoll validates the response and extracts events for one match.
// Moves use two lines each and results use one. Nil scores mean no result yet, while an
// empty slice means an aborted match.
func parsePoll(body, matchID string) (localEvent, error) {
	var event localEvent
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	header := pollHeader.FindStringSubmatch(lines[0])
	bad := bz.Invalid("Invalid LocalAI response. Check the account and connection.")
	if header == nil {
		return event, bad
	}
	moves, moveErr := strconv.Atoi(header[1])
	results, resultErr := strconv.Atoi(header[2])
	if moveErr != nil || resultErr != nil || moves > len(lines)/2 ||
		results >= len(lines) || 1+2*moves+results != len(lines) {
		return event, bad
	}

	seen := map[string]bool{}
	for i := 1; i <= 2*moves; i += 2 {
		id, move := lines[i], lines[i+1]
		if !bz.ValidID(id) || seen[id] || strings.TrimSpace(move) == "" {
			return event, bad
		}
		seen[id] = true
		if id == matchID {
			event.move = move
		}
	}

	// IDs must be unique within each section, independently.
	clear(seen)
	for _, line := range lines[1+2*moves:] {
		parts := strings.Fields(line)
		if len(parts) < 3 || !bz.ValidID(parts[0]) || seen[parts[0]] {
			return event, bad
		}
		seen[parts[0]] = true
		seat, seatErr := strconv.Atoi(parts[1])
		scoreCount, countErr := strconv.Atoi(parts[2])
		if seatErr != nil || countErr != nil || scoreCount != len(parts)-3 ||
			(scoreCount > 0 && (seat < 0 || seat >= scoreCount)) {
			return event, bad
		}
		scores := make([]json.Number, scoreCount)
		for j, v := range parts[3:] {
			value, ok := parseScore(v)
			if !ok {
				return event, bad
			}
			scores[j] = value
		}
		if parts[0] == matchID {
			event.seat = seat
			event.scores = scores
		}
	}
	return event, nil
}

// localAccess classifies access failures, rate limits and uncertain delivery.
// It uses the longer wait when a 403 or 429 supplies two different delays.
func localAccess(status int, body string, delay any, matchID string) error {
	info := bz.Object{"http_status": status}
	phase := "create"
	if matchID != "" {
		phase = "poll"
		info["match_id"] = matchID
	}

	// A 403 may also indicate throttling. Respect whichever wait is longer.
	if status == 403 || status == 429 {
		if seconds := bz.Capture(pauseSeconds, body); seconds != "" {
			bodyDelay, _ := strconv.Atoi(seconds)
			headerDelay, _ := delay.(int)
			delay = max(bodyDelay, headerDelay)
		}
		if status == 429 || delay != nil {
			return bz.Issue("RATE_LIMITED", phase, "Botzone is rate limiting requests. Pause requests.",
				info, bz.Object{"retry_after": delay})
		}
	}
	if status == 401 || status == 403 {
		return bz.Issue("LOCALAI_ACCESS_DENIED", phase,
			"LocalAI access denied. Check account permissions and key settings. Do not retry automatically.",
			info, bz.Object{"next_command": []string{"botzone", "localai", "key", "check"}})
	}
	if status >= 400 && status < 500 && status != 408 {
		return bz.Issue("REJECTED", phase, fmt.Sprintf("Botzone rejected the LocalAI request (HTTP %d).", status), info)
	}
	if status == 408 || status >= 500 {
		if delay == nil {
			return deliveryUnknown
		}
		code := "HTTP_ERROR"
		if matchID == "" {
			code = "WRITE_UNKNOWN"
		}
		return bz.Issue(code, phase,
			"Botzone is temporarily unavailable. Pause and check the original match later. Do not start another match.",
			info, bz.Object{"retry_after": delay, "status": "pending"})
	}
	return nil
}

// newAPI binds the match API to an account and its URL-escaped key.
// The default transport avoids reusing connections for requests with side effects.
func newAPI(c *bz.Client, accountID, key string) *localAPI {
	// The API uses GET for side effects. A fresh HTTP/1 connection prevents
	// automatic retries on a reused connection. RoundTrip never follows redirects.
	transport := c.HTTP.Transport
	if transport == nil {
		transport = &http.Transport{
			DialContext:         (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
			TLSHandshakeTimeout: 10 * time.Second,
			DisableKeepAlives:   true,
			DisableCompression:  true,
		}
	}
	encoded := strings.ReplaceAll(url.QueryEscape(key), "+", "%20")
	return &localAPI{
		ctx:       c.Ctx,
		transport: transport,
		prefix:    bz.Site + "/api/" + accountID + "/" + encoded + "/",
	}
}

// printable checks for a nonempty value containing only printable ASCII.
func printable(s string) bool {
	return s != "" && strings.IndexFunc(s, func(r rune) bool { return r < 32 || r > 126 }) < 0
}

// request performs one LocalAI exchange without following redirects.
// It distinguishes a known failure before sending from an unknown delivery outcome.
func (api *localAPI) request(matchID string, headers http.Header) (string, error) {
	action, timeout := "localai", 15*time.Second
	if matchID == "" {
		action, timeout = "runmatch", 55*time.Second
	}
	if api.ctx.Err() != nil {
		return "", api.ctx.Err()
	}
	ctx, cancel := context.WithTimeout(api.ctx, timeout)
	defer cancel()

	// After a connection is acquired, a transport error cannot tell us whether
	// the server processed the move. Only a known pre-send failure allows a retry.
	var connected atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api.prefix+action, nil)
	if err != nil {
		return "", bz.Invalid("Invalid LocalAI request.")
	}
	req.Header = headers
	headers.Set("Cache-Control", "no-cache")
	resp, err := api.transport.RoundTrip(req)
	if err != nil {
		_, realTransport := api.transport.(*http.Transport)
		if err == notSent || (realTransport && !connected.Load()) {
			return "", notSent
		}
		return "", deliveryUnknown
	}

	raw, err := bz.ReadBounded(resp, 1<<20)
	body := ""
	if err == nil && utf8.Valid(raw) {
		body = strings.TrimSpace(string(raw))
	} else if resp.StatusCode < 400 {
		return "", deliveryUnknown
	}
	if err := localAccess(resp.StatusCode, body, bz.RetryAfter(resp.Header), matchID); err != nil {
		return "", err
	}
	if resp.StatusCode != 200 {
		if matchID == "" {
			return "", deliveryUnknown
		}
		return "", bz.Invalid("The LocalAI endpoint rejected the request.")
	}
	return body, nil
}

// create starts one match using the selected Bot versions and exactly one local seat.
// An invalid or missing receipt after sending leaves creation unconfirmed.
func (api *localAPI) create(game string, seats []bz.Object) (string, error) {
	if !printable(game) || len(seats) < 2 {
		return "", bz.Invalid("Invalid game or player count.")
	}
	headers := http.Header{}
	headers.Set("X-Game", game)
	localCount := 0
	for i, seat := range seats {
		id := seat.String("version_id")
		if seat["player"] == "me" {
			id = "me"
			localCount++
		} else if !bz.ValidID(id) {
			return "", bz.Invalid("Invalid player version.")
		}
		headers.Set("X-Player-"+strconv.Itoa(i), id)
	}
	if localCount != 1 {
		return "", bz.Invalid("Specify exactly one local player.")
	}
	matchID, err := api.request("", headers)
	switch {
	case err == notSent:
		return "", bz.Issue("CONNECTION_FAILED", "create", "The match creation request was not sent.")
	case err == deliveryUnknown || (err == nil && !bz.ValidID(matchID)):
		return "", bz.Uncertain("Match creation is unconfirmed. Check your Botzone history. Do not start another match.",
			bz.Object{"phase": "create"})
	case err != nil:
		return "", err
	}
	return matchID, nil
}

// poll requests the next event without sending a move. It is safe after a
// previous reply may already have reached the server.
func (api *localAPI) poll(matchID string) (localEvent, error) {
	return api.fetchEvent(matchID, http.Header{})
}

// sendReplyAndPoll submits a move as part of the event request. Retrying the
// same reply is allowed only after a confirmed pre-send failure.
func (api *localAPI) sendReplyAndPoll(matchID, reply string) (localEvent, error) {
	if !printable(reply) {
		return localEvent{}, bz.Invalid("Invalid LocalAI request.")
	}
	headers := http.Header{}
	headers.Set("X-Match-"+matchID, reply)
	return api.fetchEvent(matchID, headers)
}

// fetchEvent validates the match ID before using the transport and extracts
// just this match from the batch returned by the server.
func (api *localAPI) fetchEvent(matchID string, headers http.Header) (localEvent, error) {
	if !bz.ValidID(matchID) {
		return localEvent{}, bz.Invalid("Invalid LocalAI request.")
	}
	body, err := api.request(matchID, headers)
	if err != nil {
		return localEvent{}, err
	}
	return parsePoll(body, matchID)
}
