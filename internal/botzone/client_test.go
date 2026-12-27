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

// TestRetryAndPrivacy checks cookie scope, retry counts and the effect of a
// server-specified delay on reads.
func TestRetryAndPrivacy(t *testing.T) {
	for _, private := range []bool{false, true} {
		calls := 0
		client := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
			calls++
			if sentCookie := r.Header.Get("Cookie") != ""; sentCookie != private {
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
		data, err := client.Page("/test", private)
		if err != nil || data != "ok" || calls != 3 {
			t.Fatal(calls, data, err)
		}
	}
	for _, tc := range []struct {
		status   int
		code     string
		attempts int
	}{
		{401, "AUTH_REQUIRED", 1},
		{403, "AUTH_REQUIRED", 1},
		{302, "AUTH_REQUIRED", 1},
		{429, "RATE_LIMITED", 1},
		{404, "HTTP_ERROR", 1},
		{502, "HTTP_ERROR", 3},
		{206, "INCOMPLETE_RESPONSE", 3},
		{503, "HTTP_ERROR", 1},
	} {
		calls := 0
		client := testsite.Offline(t, func(*http.Request) (*http.Response, error) {
			calls++
			r := testsite.Response(tc.status, "secret")
			if tc.status == 503 || tc.status == 429 {
				r.Header.Set("Retry-After", "12")
			}
			return r, nil
		})
		_, err := client.Private("/mybots")
		if calls != tc.attempts || bz.ErrorCode(err) != tc.code {
			t.Fatal(tc, calls, err)
		}
		if tc.status == 429 && bz.ErrorInfo(err)["retry_after"] != 12 {
			t.Fatal(err)
		}
	}
}

// TestWriteOnce checks that transport failures and incomplete replies never cause a
// second submission or expose response content.
func TestWriteOnce(t *testing.T) {
	for _, scenario := range []string{"eof", "status", "short", "partial", "large", "range", "429"} {
		calls := 0
		client := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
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
		_, err := client.Exchange(bz.Request{
			Path:    "/mybots/create",
			Data:    []byte("secret"),
			Private: true,
			Limit:   10,
		})
		expected := "WRITE_UNKNOWN"
		if scenario == "429" {
			expected = "RATE_LIMITED"
		}
		if calls != 1 || bz.ErrorCode(err) != expected || strings.Contains(err.Error(), "secret") {
			t.Fatal(scenario, calls, err)
		}
	}
}

// TestRequestScope checks that invalid paths, foreign origins and unauthorized writes
// fail before reaching the transport.
func TestRequestScope(t *testing.T) {
	client := testsite.Offline(t, nil)
	for _, request := range []bz.Request{
		{Path: "//other.example", Private: true},
		{Path: "/path#fragment"},
		{Path: "/path\\other"},
		{Path: "/path\r\n"},
		{Origin: "https://other.example", Path: "/"},
		{Origin: bz.Wiki, Path: "/", Private: true},
		{Origin: bz.Wiki, Path: "/", Login: true},
		{Origin: bz.Wiki, Path: "/", Data: []byte{}},
		{Path: "/", Data: []byte{}},
	} {
		if _, err := client.Exchange(request); bz.ErrorCode(err) != "VALIDATION_FAILED" {
			t.Fatalf("unexpected result for %+v: %v", request, err)
		}
	}
}

// TestLoginAndWikiOmitSession checks that login and wiki requests omit the saved
// cookie even when the client has one.
func TestLoginAndWikiOmitSession(t *testing.T) {
	client := testsite.Offline(t, func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Cookie") != "" {
			t.Fatal("sent a session cookie")
		}
		if req.URL.Path == "/login" && req.Method != http.MethodPost {
			t.Fatal("empty login form must use POST")
		}
		return testsite.Response(http.StatusOK, "ok"), nil
	})
	for _, request := range []bz.Request{
		{Path: "/login", Login: true, Data: []byte{}},
		{Origin: bz.Wiki, Path: "/api.php"},
	} {
		if _, err := client.Exchange(request); err != nil {
			t.Fatal(err)
		}
	}
}
