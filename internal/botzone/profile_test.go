package botzone

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func card(uid, name string) string {
	return fmt.Sprintf(`<div itemtype="https://schema.org/Person"><div><img src="/avatar/%s.png"><a href="/account/%s"><span itemprop="name">%s</span></a><span class="label">4 级</span><small itemprop="birthDate" datetime="2025"></small></div></div><span itemprop="name">other</span>`, uid, uid, name)
}
func TestProfile(t *testing.T) {
	src := card(testAccount, "原账号")
	c := offline(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/mybots" {
			return responseFor(200, listingHTML()), nil
		}
		if r.Header.Get("Cookie") != "" {
			t.Fatal("public profile received a session")
		}
		return responseFor(200, src), nil
	})
	if v, e := c.Profile(""); e != nil || v["level"] != 4 || v["created_at"] != "2025" || v["nickname"] != "原账号" {
		t.Fatal(v, e)
	}
	for _, s := range []string{"", src + src, card(testOther, "Other"), strings.Replace(src, "/avatar/", "/bad/", 1), strings.TrimSuffix(src, "</div></div><span itemprop=\"name\">other</span>")} {
		src = s
		if _, e := c.Profile(testAccount); e == nil {
			t.Fatal("unbound identity", s)
		}
	}
}
func TestProfileUpdate(t *testing.T) {
	for _, scenario := range []string{"normal", "nochange", "rejected", "changed", "timeout", "lost", "limited"} {
		t.Run(scenario, func(t *testing.T) {
			name := "original"
			posts := 0
			if scenario == "nochange" {
				name = "updated"
			}
			c := offline(t, func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/mybots":
					return responseFor(200, listingHTML()), nil
				case "/account/" + testAccount:
					if posts > 0 && scenario == "limited" {
						return responseFor(429, ""), nil
					}
					return responseFor(200, card(testAccount, name)), nil
				case "/config/changenick":
					posts++
					if r.Method != "POST" || r.FormValue("nick") != "updated" || len(r.PostForm) != 1 {
						t.Fatal("wrong form")
					}
					if scenario == "rejected" {
						return responseFor(200, `{"success":false}`), nil
					}
					if scenario == "lost" {
						return nil, io.EOF
					}
					name = "updated"
					if scenario == "timeout" {
						return nil, io.EOF
					}
					return responseFor(200, `{"success":true}`), nil
				}
				t.Fatal("unknown endpoint")
				return nil, nil
			})
			edit := func(uid string) (Object, error) { return c.EditProfile("nickname", "updated", uid) }
			if _, e := edit(testAccount); ErrorCode(e) != "PREVIEW_REQUIRED" {
				t.Fatal(e)
			}
			if v, e := edit(""); v["dry_run"] != true || e != nil || posts != 0 {
				t.Fatal(v, e)
			}
			if scenario == "changed" {
				name = "different"
			}
			v, e := edit(testAccount)
			switch scenario {
			case "rejected":
				if ErrorCode(e) != "REJECTED" {
					t.Fatal(e)
				}
			case "lost":
				if ErrorCode(e) != "WRITE_UNKNOWN" {
					t.Fatal(e)
				}
			case "changed":
				if e == nil || posts > 0 {
					t.Fatal("changed state")
				}
			case "limited":
				if ErrorCode(e) != "RATE_LIMITED" || Report(e)["phase"] != "verify" {
					t.Fatal(e)
				}
			case "nochange":
				if e != nil || posts != 0 || v["changed"] != false {
					t.Fatal(v, e)
				}
			default:
				if e != nil || posts != 1 || v["verification"] != "nickname" || v["acknowledged"] != (scenario == "normal") {
					t.Fatal(v, e)
				}
			}
			if posts > 1 {
				t.Fatal("repeated write")
			}
		})
	}
}
func TestPicture(t *testing.T) {
	for _, ext := range []string{"png", "jpg"} {
		var buf bytes.Buffer
		img := image.NewRGBA(image.Rect(0, 0, 5, 5))
		if ext == "png" {
			png.Encode(&buf, img)
		} else {
			jpeg.Encode(&buf, img, nil)
		}
		p := filepath.Join(t.TempDir(), "input")
		os.WriteFile(p, buf.Bytes(), 0600)
		if v, _, e := picture(p); e != nil || v["format"] != ext || v["width"] != 5 {
			t.Fatal(v, e)
		}
		if _, _, _, e := imageSize(buf.Bytes()[:buf.Len()-1]); e == nil {
			t.Fatal("accepted truncated image")
		}
	}
	if _, e := offline(t, nil).EditProfile("nickname", "1bad", ""); e == nil {
		t.Fatal("invalid nickname")
	}
}
