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

const Site = "https://www.botzone.org.cn"

const Wiki = "https://wiki.botzone.org.cn"

const PageLimit = 12 << 20

// A Client belongs to one invocation. It sends authenticated requests only
// to the site origin and never follows a Location header.
type Client struct {
	Ctx    context.Context
	HTTP   *http.Client
	Home   string
	Cookie string
	last   [2]time.Time
	Delay  time.Duration
	Wait   func(context.Context, time.Duration) error
}

func NewClient(ctx context.Context) *Client {
	c := &Client{Ctx: ctx, Home: stateRoot(), HTTP: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, Delay: 500 * time.Millisecond}
	c.Wait = func(ctx context.Context, d time.Duration) error {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			return nil
		}
	}
	return c
}

func (c *Client) Sleep(d time.Duration) error {
	return c.Wait(c.Ctx, d)
}

type Response struct {
	Body   []byte
	Header http.Header
}

type Request struct {
	Origin, Path, ContentType string
	Private, Login            bool
	Data                      []byte
	Limit                     int64
}

func RetryAfter(h http.Header) any {
	s := strings.TrimSpace(h.Get("Retry-After"))
	if n, err := strconv.ParseUint(s, 10, 64); err == nil && len(s) <= 10 {
		return int(n)
	}
	if t, e := http.ParseTime(s); e == nil {
		return max(0, int(math.Ceil(time.Until(t).Seconds())))
	}
	return nil
}

func RateLimited(h http.Header, phase string, status int) *Problem {
	after := RetryAfter(h)
	msg := fmt.Sprintf("Botzone rate limit reached (HTTP %d). Pause requests.", status)
	if after != nil {
		msg += fmt.Sprintf(" Wait at least %d seconds.", after)
	}
	return Issue("RATE_LIMITED", phase, msg, Object{"http_status": status, "retry_after": after})
}

func ReadBounded(r *http.Response, limit int64) ([]byte, error) {
	defer r.Body.Close()
	data, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if int64(len(data)) > limit {
		return nil, Issue("RESPONSE_TOO_LARGE", "read", "Response exceeds the read limit")
	}
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}
	values := r.Header.Values("Content-Length")
	incomplete := err != nil || r.StatusCode == 206 || r.Header.Values("Content-Range") != nil || len(values) > 1
	if len(values) == 1 {
		raw := strings.TrimSpace(values[0])
		size, e := strconv.ParseUint(raw, 10, 64)
		incomplete = incomplete || e != nil || len(raw) > 20 || size != uint64(len(data))
	}
	if incomplete || r.ContentLength > 0 && r.ContentLength != int64(len(data)) {
		return nil, Issue("INCOMPLETE_RESPONSE", "read", "Incomplete response from Botzone")
	}
	return data, nil
}

func (c *Client) Exchange(q Request) (Response, error) {
	var zero Response
	if q.Origin == "" {
		q.Origin = Site
	}
	if q.Limit <= 0 {
		q.Limit = PageLimit
	}
	write := q.Data != nil
	private := q.Private || q.Login
	if !strings.HasPrefix(q.Path, "/") || strings.HasPrefix(q.Path, "//") || strings.ContainsAny(q.Path, "#\\\n\r") || q.Origin != Site && (q.Origin != Wiki || private || write) || write && !private {
		return zero, Invalid("Invalid Botzone request path.")
	}
	method, phase := http.MethodGet, "read"
	timeout := 20 * time.Second
	bucket := 0
	if private {
		timeout = 30 * time.Second
		bucket = 1
	}
	if write {
		method, phase = http.MethodPost, "submit"
	}
	var cookie string
	if q.Private {
		var err error
		cookie, err = c.Credentials()
		if err != nil {
			return zero, err
		}
	}
	if remaining := c.Delay - time.Since(c.last[bucket]); remaining > 0 {
		if err := c.Sleep(remaining); err != nil {
			return zero, err
		}
	}
	c.last[bucket] = time.Now()
	for attempt := 1; attempt <= 3; attempt++ {
		if err := c.Ctx.Err(); err != nil {
			return zero, err
		}
		ctx, cancel := context.WithTimeout(c.Ctx, timeout)
		req, err := http.NewRequestWithContext(ctx, method, q.Origin+q.Path, bytes.NewReader(q.Data))
		if err != nil {
			cancel()
			return zero, Invalid("Invalid Botzone request path.")
		}
		req.Header.Set("Accept-Language", "zh-CN")
		req.Header.Set("Accept-Encoding", "identity")
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		if write {
			req.GetBody = nil
			if q.ContentType == "" {
				q.ContentType = "application/x-www-form-urlencoded"
			}
			req.Header.Set("Content-Type", q.ContentType)
			req.Header.Set("Origin", Site)
			req.Header.Set("Referer", Site+"/")
			req.Header.Set("X-Requested-With", "XMLHttpRequest")
		}
		resp, err := c.HTTP.Do(req)
		info := Object{}
		code, message, retry := "CONNECTION_FAILED", "Connection to Botzone failed or was interrupted", true
		if err == nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
			var body []byte
			body, err = ReadBounded(resp, q.Limit)
			cancel()
			if err == nil {
				return Response{body, resp.Header}, nil
			}
			if p, ok := err.(*Problem); ok {
				if ErrorCode(p) == "RESPONSE_TOO_LARGE" {
					if write {
						return zero, Uncertain("The response is too large. Verify the submission outcome.")
					}
					return zero, p
				}
				code, message = ErrorCode(p), p.Message
			}
		} else if err == nil {
			resp.Body.Close()
			cancel()
			status := resp.StatusCode
			if status == 429 {
				return zero, RateLimited(resp.Header, phase, status)
			}
			if private && (status == 401 || status == 403 || !write && status >= 300 && status < 400) {
				return zero, AuthRequired(phase)
			}
			info["http_status"] = status
			if !private && q.Origin == Site && status == http.StatusFound && len(resp.Header.Values("Location")) == 1 {
				// Let the caller validate the destination. Never follow it automatically.
				return Response{Header: resp.Header}, Issue("HTTP_ERROR", phase, "Botzone HTTP 302", info, Object{"attempts": attempt})
			}
			retry = status == 408 || status == 502 || status == 503 || status == 504
			if after := RetryAfter(resp.Header); after != nil {
				info["retry_after"] = after
				retry = false
			}
			code, message = "HTTP_ERROR", fmt.Sprintf("Botzone HTTP %d", status)
		} else {
			cancel()
		}
		var network net.Error
		if errors.As(err, &network) && network.Timeout() {
			code, message = "READ_TIMEOUT", "Timed out waiting for Botzone"
		}
		if write {
			return zero, Uncertain(message+". The write outcome is unknown. Do not resubmit.", info, Object{"cause_code": code})
		}
		if !retry || attempt == 3 || c.Ctx.Err() != nil {
			return zero, Issue(code, phase, message, info, Object{"attempts": attempt})
		}
		if err := c.Sleep(time.Duration(attempt) * 500 * time.Millisecond); err != nil {
			return zero, err
		}
	}
	return zero, InvalidResponse()
}

func (c *Client) Get(path string, private bool) ([]byte, error) {
	r, e := c.Exchange(Request{Path: path, Private: private})
	return r.Body, e
}

func (c *Client) Page(path string, private bool) (string, error) {
	b, e := c.Get(path, private)
	if e != nil {
		return "", e
	}
	return DecodePage(b, private)
}

func DecodePage(b []byte, private bool) (string, error) {
	if !utf8.Valid(b) {
		return "", Invalid("Could not parse the Botzone page.")
	}
	html := strings.TrimPrefix(string(b), "\ufeff")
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
