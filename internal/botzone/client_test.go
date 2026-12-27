package botzone_test

import (
	"errors"
	"io"
	"net/http"

	"strings"
	"testing"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

func TestRetryAndPrivacy(t *testing.T) {
	for _, priv := range []bool{false, true} {
		calls := 0
		c := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
			calls++
			if (r.Header.Get("Cookie") != "") == (!priv) {
				t.Fatal("wrong credential scope")
			}
			switch calls {
			case 1:
				return nil, errors.New("secret")
			case 2:
				return testsite.Response(503, "secret"), nil
			}
			return testsite.Response(200, "ok"), nil
		})
		data, e := c.Page("/test", priv)
		if e != nil || data != "ok" || calls != 3 {
			t.Fatal(calls, data, e)
		}
	}
	for _, tc := range []struct {
		status   int
		code     string
		attempts int
	}{
		{401, "AUTH_REQUIRED", 1}, {403, "AUTH_REQUIRED", 1}, {302, "AUTH_REQUIRED", 1}, {429, "RATE_LIMITED", 1}, {404, "HTTP_ERROR", 1}, {502, "HTTP_ERROR", 3}, {206, "INCOMPLETE_RESPONSE", 3}, {503, "HTTP_ERROR", 1},
	} {
		calls := 0
		c := testsite.Offline(t, func(*http.Request) (*http.Response, error) {
			calls++
			r := testsite.Response(tc.status, "secret")
			if tc.status == 503 || tc.status == 429 {
				r.Header.Set("Retry-After", "12")
			}
			return r, nil
		})
		_, e := c.Private("/mybots")
		if calls != tc.attempts || bz.ErrorCode(e) != tc.code {
			t.Fatal(tc, calls, e)
		}
		if tc.status == 429 && bz.ErrorInfo(e)["retry_after"] != 12 {
			t.Fatal(e)
		}
	}
}

func TestWriteOnce(t *testing.T) {
	for _, scenario := range []string{"eof", "status", "short", "partial", "large", "range", "429"} {
		calls := 0
		c := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
			calls++
			if r.Method != "POST" || r.GetBody != nil || r.Header.Get("Origin") != bz.Site {
				t.Fatal("invalid write")
			}
			out := testsite.Response(200, "secret")
			switch scenario {
			case "eof":
				return nil, io.EOF
			case "status":
				out.StatusCode = 503
			case "short":
				out.Header.Set("Content-Length", "200")
			case "partial":
				out.StatusCode = 206
			case "large":
				return testsite.Response(200, strings.Repeat("a", 50)), nil
			case "range":
				out.Header.Set("Content-Range", "bytes 1-7/8")
			case "429":
				out.StatusCode = 429
			}
			return out, nil
		})
		_, e := c.Exchange(bz.Request{Path: "/mybots/create", Data: []byte("secret"), Private: true, Limit: 10})
		expected := "WRITE_UNKNOWN"
		if scenario == "429" {
			expected = "RATE_LIMITED"
		}
		if calls != 1 || bz.ErrorCode(e) != expected || strings.Contains(e.Error(), "secret") {
			t.Fatal(scenario, calls, e)
		}
	}
}
