package botzone

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	Site      = "https://www.botzone.org.cn"
	Wiki      = "https://wiki.botzone.org.cn"
	PageLimit = 12 << 20
)

// A Client belongs to one invocation. It sends authenticated requests only
// to the site origin and never follows a Location header.
type Client struct {
	Ctx    context.Context
	HTTP   *http.Client
	Home   string
	Cookie string
	Delay  time.Duration
	Wait   func(context.Context, time.Duration) error

	lastPublic  time.Time
	lastPrivate time.Time
}

func NewClient(ctx context.Context) *Client {
	return &Client{
		Ctx:  ctx,
		Home: stateRoot(),
		HTTP: &http.Client{
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		Delay: 500 * time.Millisecond,
		Wait:  waitForDelay,
	}
}

func waitForDelay(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (c *Client) Sleep(delay time.Duration) error {
	return c.Wait(c.Ctx, delay)
}

type Response struct {
	Body   []byte
	Header http.Header
}

type Request struct {
	Origin      string
	Path        string
	ContentType string
	Private     bool   // Attach the session cookie.
	Login       bool   // Apply private request rules without requiring an existing session.
	Data        []byte // A non-nil body selects POST, even for an empty form.
	Limit       int64
}

// RetryAfter accepts either seconds or an HTTP date. Round up so the client
// never advises resuming before the server's deadline.
func RetryAfter(header http.Header) any {
	value := strings.TrimSpace(header.Get("Retry-After"))
	if seconds, err := strconv.ParseUint(value, 10, 64); err == nil && len(value) <= 10 {
		return int(seconds)
	}
	if deadline, err := http.ParseTime(value); err == nil {
		return max(0, int(math.Ceil(time.Until(deadline).Seconds())))
	}
	return nil
}

func RateLimited(header http.Header, phase string, status int) *Problem {
	after := RetryAfter(header)
	message := fmt.Sprintf("Botzone rate limit reached (HTTP %d). Pause requests.", status)
	if after != nil {
		message += fmt.Sprintf(" Wait at least %d seconds.", after)
	}
	return Issue("RATE_LIMITED", phase, message, Object{"http_status": status, "retry_after": after})
}

// ReadBounded closes the response and rejects partial content even when the
// server successfully returned every byte of the requested range.
func ReadBounded(resp *http.Response, limit int64) ([]byte, error) {
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if int64(len(data)) > limit {
		return nil, Issue("RESPONSE_TOO_LARGE", "read", "Response exceeds the read limit")
	}
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}
	partial := resp.StatusCode == http.StatusPartialContent || resp.Header.Values("Content-Range") != nil
	if err != nil || partial || !matchesContentLength(resp, len(data)) {
		return nil, Issue("INCOMPLETE_RESPONSE", "read", "Incomplete response from Botzone")
	}
	return data, nil
}

func matchesContentLength(resp *http.Response, size int) bool {
	if resp.ContentLength > 0 && resp.ContentLength != int64(size) {
		return false
	}
	values := resp.Header.Values("Content-Length")
	switch len(values) {
	case 0:
		return true
	case 1:
		raw := strings.TrimSpace(values[0])
		declared, err := strconv.ParseUint(raw, 10, 64)
		return err == nil && len(raw) <= 20 && declared == uint64(size)
	default:
		return false
	}
}

func (r Request) isPrivate() bool { return r.Private || r.Login }

func (r Request) validTarget() bool {
	if !strings.HasPrefix(r.Path, "/") || strings.HasPrefix(r.Path, "//") || strings.ContainsAny(r.Path, "#\\\n\r") {
		return false
	}
	switch r.Origin {
	case Site:
		return r.Data == nil || r.isPrivate()
	case Wiki:
		return r.Data == nil && !r.isPrivate()
	default:
		return false
	}
}

// pace spaces public and private requests independently. Retries use their
// own backoff within the same exchange.
func (c *Client) pace(private bool) error {
	last := &c.lastPublic
	if private {
		last = &c.lastPrivate
	}
	if remaining := c.Delay - time.Since(*last); remaining > 0 {
		if err := c.Sleep(remaining); err != nil {
			return err
		}
	}
	*last = time.Now()
	return nil
}

// Exchange validates the destination before looking up credentials. Only
// reads can be retried, since a lost reply may follow a successful write.
func (c *Client) Exchange(request Request) (Response, error) {
	if request.Origin == "" {
		request.Origin = Site
	}
	if request.Limit <= 0 {
		request.Limit = PageLimit
	}
	if !request.validTarget() {
		return Response{}, Invalid("Invalid Botzone request path.")
	}

	var cookie string
	if request.Private {
		var err error
		cookie, err = c.Credentials()
		if err != nil {
			return Response{}, err
		}
	}
	if err := c.pace(request.isPrivate()); err != nil {
		return Response{}, err
	}

	const maxAttempts = 3
	for attempt := 1; ; attempt++ {
		if err := c.Ctx.Err(); err != nil {
			return Response{}, err
		}
		resp, err, retry := c.exchangeOnce(request, cookie, attempt)
		if !retry || request.Data != nil || attempt == maxAttempts || c.Ctx.Err() != nil {
			return resp, err
		}
		if err := c.Sleep(time.Duration(attempt) * 500 * time.Millisecond); err != nil {
			return Response{}, err
		}
	}
}

func (r Request) httpRequest(ctx context.Context, cookie string) (*http.Request, error) {
	method := http.MethodGet
	if r.Data != nil {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, r.Origin+r.Path, bytes.NewReader(r.Data))
	if err != nil {
		return nil, Invalid("Invalid Botzone request path.")
	}
	req.Header.Set("Accept-Language", "zh-CN")
	req.Header.Set("Accept-Encoding", "identity")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	if r.Data != nil {
		// Remove the body replay function that net/http creates for bytes.Reader.
		req.GetBody = nil
		if r.ContentType == "" {
			r.ContentType = "application/x-www-form-urlencoded"
		}
		req.Header.Set("Content-Type", r.ContentType)
		req.Header.Set("Origin", Site)
		req.Header.Set("Referer", Site+"/")
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
	}
	return req, nil
}

func (c *Client) exchangeOnce(request Request, cookie string, attempt int) (Response, error, bool) {
	timeout := 20 * time.Second
	if request.isPrivate() {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(c.Ctx, timeout)
	defer cancel()
	req, err := request.httpRequest(ctx, cookie)
	if err != nil {
		return Response{}, err, false
	}
	resp, err := c.HTTP.Do(req)
	if err == nil {
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			resp.Body.Close()
			return request.statusError(resp, attempt)
		}
		var body []byte
		body, err = ReadBounded(resp, request.Limit)
		if err == nil {
			return Response{Body: body, Header: resp.Header}, nil, false
		}
		if problem, ok := err.(*Problem); ok {
			if ErrorCode(problem) == "RESPONSE_TOO_LARGE" {
				if request.Data != nil {
					return Response{}, Uncertain("The response is too large. Verify the submission outcome."), false
				}
				return Response{}, problem, false
			}
			return Response{}, request.failure(ErrorCode(problem), problem.Message, nil, attempt), true
		}
	}

	code, message := "CONNECTION_FAILED", "Connection to Botzone failed or was interrupted"
	var network net.Error
	if errors.As(err, &network) && network.Timeout() {
		code, message = "READ_TIMEOUT", "Timed out waiting for Botzone"
	}
	return Response{}, request.failure(code, message, nil, attempt), true
}

func (r Request) statusError(resp *http.Response, attempt int) (Response, error, bool) {
	status := resp.StatusCode
	phase := "read"
	if r.Data != nil {
		phase = "submit"
	}
	if status == http.StatusTooManyRequests {
		return Response{}, RateLimited(resp.Header, phase, status), false
	}
	readRedirect := r.Data == nil && status >= 300 && status < 400
	if r.isPrivate() && (status == http.StatusUnauthorized || status == http.StatusForbidden || readRedirect) {
		return Response{}, AuthRequired(phase), false
	}

	info := Object{"http_status": status}
	message := fmt.Sprintf("Botzone HTTP %d", status)
	if !r.isPrivate() && r.Origin == Site && status == http.StatusFound && len(resp.Header.Values("Location")) == 1 {
		// Let the caller validate the destination. Never follow it automatically.
		return Response{Header: resp.Header}, r.failure("HTTP_ERROR", message, info, attempt), false
	}
	retry := status == http.StatusRequestTimeout || status == http.StatusBadGateway ||
		status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
	if after := RetryAfter(resp.Header); after != nil {
		info["retry_after"] = after
		retry = false
	}
	return Response{}, r.failure("HTTP_ERROR", message, info, attempt), retry
}

func (r Request) failure(code, message string, info Object, attempt int) *Problem {
	if r.Data != nil {
		return Uncertain(message+". The write outcome is unknown. Do not resubmit.", info, Object{"cause_code": code})
	}
	return Issue(code, "read", message, info, Object{"attempts": attempt})
}

func (c *Client) Get(path string, private bool) ([]byte, error) {
	resp, err := c.Exchange(Request{Path: path, Private: private})
	return resp.Body, err
}

func (c *Client) Page(path string, private bool) (string, error) {
	body, err := c.Get(path, private)
	if err != nil {
		return "", err
	}
	return DecodePage(body, private)
}

func DecodePage(body []byte, private bool) (string, error) {
	if !utf8.Valid(body) {
		return "", Invalid("Could not parse the Botzone page.")
	}
	html := strings.TrimPrefix(string(body), "\ufeff")
	if private && loginForm.MatchString(html) && !strings.Contains(html, "botlistitem") {
		return "", AuthRequired("authenticate")
	}
	return html, nil
}

func (c *Client) Public(path string) (string, error) { return c.Page(path, false) }

func (c *Client) Private(path string) (string, error) { return c.Page(path, true) }

func (c *Client) Post(path string, data url.Values) ([]byte, error) {
	resp, err := c.Exchange(Request{Path: path, Private: true, Data: []byte(data.Encode())})
	return resp.Body, err
}
