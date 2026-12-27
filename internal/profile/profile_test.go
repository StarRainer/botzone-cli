package profile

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

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
	"github.com/StarRainer/botzone-cli/internal/testsite"
)

// card builds a profile with a second name outside the account card.
func card(accountID, name string) string {
	return fmt.Sprintf(
		`<div itemtype="https://schema.org/Person"><div>`+
			`<img src="/avatar/%s.png"><a href="/account/%s"><span itemprop="name">%s</span></a>`+
			`<span class="label">4 级</span><small itemprop="birthDate" datetime="2025"></small>`+
			`</div></div><span itemprop="name">other</span>`,
		accountID, accountID, name,
	)
}

// TestProfile checks cookie-free reads and rejects ambiguous profile cards.
func TestProfile(t *testing.T) {
	src := card(testsite.Account, "原账号")
	client := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/mybots" {
			return testsite.Response(200, testsite.ListingHTML()), nil
		}
		if r.Header.Get("Cookie") != "" {
			t.Fatal("public profile received a session")
		}
		return testsite.Response(200, src), nil
	})
	if v, err := Info(client, ""); err != nil || v["level"] != 4 || v["created_at"] != "2025" || v["nickname"] != "原账号" {
		t.Fatal(v, err)
	}
	for _, s := range []string{
		"",
		src + src,
		card(testsite.Other, "Other"),
		strings.Replace(src, "/avatar/", "/bad/", 1),
		strings.TrimSuffix(src, `</div></div><span itemprop="name">other</span>`),
	} {
		src = s
		if _, err := Info(client, testsite.Account); err == nil {
			t.Fatal("unbound identity", s)
		}
	}
}

// TestProfileUpdate checks stale previews and limits each change to one submission.
func TestProfileUpdate(t *testing.T) {
	for _, scenario := range []string{"normal", "nochange", "rejected", "changed", "timeout", "lost", "limited"} {
		t.Run(scenario, func(t *testing.T) {
			name := "original"
			posts := 0
			if scenario == "nochange" {
				name = "updated"
			}
			client := testsite.Offline(t, func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/mybots":
					return testsite.Response(200, testsite.ListingHTML()), nil
				case "/account/" + testsite.Account:
					if posts > 0 && scenario == "limited" {
						return testsite.Response(429, ""), nil
					}
					return testsite.Response(200, card(testsite.Account, name)), nil
				case "/config/changenick":
					posts++
					if r.Method != "POST" || r.FormValue("nick") != "updated" || len(r.PostForm) != 1 {
						t.Fatal("wrong form")
					}
					if scenario == "rejected" {
						return testsite.Response(200, `{"success":false}`), nil
					}
					if scenario == "lost" {
						return nil, io.EOF
					}
					name = "updated"
					if scenario == "timeout" {
						return nil, io.EOF
					}
					return testsite.Response(200, `{"success":true}`), nil
				}
				t.Fatal("unknown endpoint")
				return nil, nil
			})
			edit := func(accountID string) (bz.Object, error) {
				return Edit(client, "nickname", "updated", accountID)
			}
			if _, err := edit(testsite.Account); bz.ErrorCode(err) != "PREVIEW_REQUIRED" {
				t.Fatal(err)
			}
			if v, err := edit(""); v["dry_run"] != true || err != nil || posts != 0 {
				t.Fatal(v, err)
			}
			if scenario == "changed" {
				name = "different"
			}
			v, err := edit(testsite.Account)
			switch scenario {
			case "rejected":
				if bz.ErrorCode(err) != "REJECTED" {
					t.Fatal(err)
				}
			case "lost":
				if bz.ErrorCode(err) != "WRITE_UNKNOWN" {
					t.Fatal(err)
				}
			case "changed":
				if err == nil || posts > 0 {
					t.Fatal("changed state")
				}
			case "limited":
				if bz.ErrorCode(err) != "RATE_LIMITED" || bz.Report(err)["phase"] != "verify" {
					t.Fatal(err)
				}
			case "nochange":
				if err != nil || posts != 0 || v["changed"] != false {
					t.Fatal(v, err)
				}
			default:
				if err != nil || posts != 1 || v["verification"] != "nickname" || v["acknowledged"] != (scenario == "normal") {
					t.Fatal(v, err)
				}
			}
			if posts > 1 {
				t.Fatal("repeated write")
			}
		})
	}
}

// TestPicture checks PNG and JPEG dimensions and rejects truncated avatars.
func TestPicture(t *testing.T) {
	for _, ext := range []string{"png", "jpg"} {
		var buf bytes.Buffer
		img := image.NewRGBA(image.Rect(0, 0, 5, 5))
		if ext == "png" {
			png.Encode(&buf, img)
		} else {
			jpeg.Encode(&buf, img, nil)
		}
		path := filepath.Join(t.TempDir(), "input")
		os.WriteFile(path, buf.Bytes(), 0600)
		if v, _, err := picture(path); err != nil || v["format"] != ext || v["width"] != 5 {
			t.Fatal(v, err)
		}
		if _, _, _, err := imageSize(buf.Bytes()[:buf.Len()-1]); err == nil {
			t.Fatal("accepted truncated image")
		}
	}
	if _, err := Edit(testsite.Offline(t, nil), "nickname", "1bad", ""); err == nil {
		t.Fatal("invalid nickname")
	}
}

// TestAvatarVerificationAfterLostReply requires exact image bytes without a receipt.
func TestAvatarVerificationAfterLostReply(t *testing.T) {
	var imageData bytes.Buffer
	if err := png.Encode(&imageData, image.NewRGBA(image.Rect(0, 0, 5, 5))); err != nil {
		t.Fatal(err)
	}
	client := testsite.Offline(t, func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodGet || req.URL.Path != "/avatar/"+testsite.Account+".png" {
			t.Fatal("verification should only read the public avatar")
		}
		return testsite.Response(http.StatusOK, imageData.String()), nil
	})
	plan := bz.Object{
		"account_id": testsite.Account,
		"field":      "avatar",
		"before":     fileio.Digest([]byte("old")),
		"after":      fileio.Metadata([]byte("different upload")),
	}

	lost := bz.Uncertain("missing response")
	if _, err := verifyEdit(client, plan.Clone(), lost); bz.ErrorCode(err) != "WRITE_UNKNOWN" {
		t.Fatalf("different bytes without acknowledgement: %v", err)
	}
	if result, err := verifyEdit(client, plan.Clone(), nil); err != nil || result["verification"] != "avatar_changed" {
		t.Fatalf("acknowledged change: %v, %v", result, err)
	}
	plan["after"] = fileio.Metadata(imageData.Bytes())
	if result, err := verifyEdit(client, plan.Clone(), lost); err != nil || result["verification"] != "exact_bytes" {
		t.Fatalf("matching bytes: %v, %v", result, err)
	}
}
