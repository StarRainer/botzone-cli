// Package testsite supplies synthetic responses for offline command tests.
package testsite

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
)

const (
	Account = "aaaaaaaaaaaaaaaaaaaaaaaa"
	Game    = "bbbbbbbbbbbbbbbbbbbbbbbb"
	Bot     = "cccccccccccccccccccccccc"
	Version = "dddddddddddddddddddddddd"
	Match   = "eeeeeeeeeeeeeeeeeeeeeeee"
	Other   = "ffffffffffffffffffffffff"
)

// Transport intercepts a request without creating a network connection.
type Transport func(*http.Request) (*http.Response, error)

// RoundTrip forwards HTTP requests to the handler provided by the test.
func (f Transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Offline builds a client with temporary storage and a synthetic HTTP transport.
func Offline(t *testing.T, f Transport) *bz.Client {
	t.Helper()
	t.Setenv("BOTZONE_COOKIE", "")
	os.Unsetenv("BOTZONE_COOKIE")
	t.Setenv("LOCALAPPDATA", t.TempDir())
	c := bz.NewClient(context.Background())
	c.Home = filepath.Join(t.TempDir(), "个人 目录", "crystaskills")
	c.Cookie = "sid=synthetic"
	c.Wait = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	c.Delay = 0
	if f == nil {
		f = func(r *http.Request) (*http.Response, error) {
			t.Fatalf("unexpected network request: %s", r.URL.Path)
			return nil, nil
		}
	}
	c.HTTP.Transport = f
	return c
}

// Response wraps text in a readable HTTP body with a matching content length.
func Response(status int, body string) *http.Response {
	return &http.Response{
		StatusCode:    status,
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
		Header:        make(http.Header),
	}
}

// ListingHTML identifies the test account on a minimal page with no Bots.
func ListingHTML() string {
	return "<div id='games'></div><a href='/user/" + Account + "'>test</a>"
}
