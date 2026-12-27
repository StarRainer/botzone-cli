package profile

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

var levelRE = regexp.MustCompile(`^\s*(\d+)\s*级\s*$`)

var nickRE = regexp.MustCompile(`^[_A-Za-z一-龥][_A-Za-z0-9一-龥]{2,17}$`)

func Info(c *bz.Client, id string) (bz.Object, error) {
	if id == "" {
		_, owner, e := c.Listing("")
		if e != nil {
			return nil, e
		}
		id = owner
	}
	path := "/account/" + id
	src, e := c.Public(path)
	if e != nil {
		return nil, e
	}
	depth, cards, images, names := 0, 0, 0, 0
	var level, created any
	var href, field, link, nick, image string
	bz.Tokens(src, func(tag string, a bz.Attrs, s string) {
		switch tag {
		case "div":
			if depth > 0 {
				depth++
			} else if a["itemtype"] == "http://schema.org/Person" || a["itemtype"] == "https://schema.org/Person" {
				cards++
				depth = 1
			}
		case "/div":
			if depth > 0 {
				depth--
			}
		case "/a":
			href = ""
		case "/span":
			field = ""
		}
		if depth == 0 {
			return
		}
		switch {
		case tag == "img" && strings.HasPrefix(a["src"], "/avatar/"):
			images++
			image = a["src"]
		case tag == "a":
			href = a["href"]
		case tag == "span" && a["itemprop"] == "name":
			field = "name"
			link = href
			names++
		case tag == "span" && a.Class("label"):
			field = "level"
		case a["itemprop"] == "birthDate":
			created = bz.OrNull(a["datetime"])
		case tag == "" && field == "name":
			nick += s
		case tag == "" && field == "level":
			if v := bz.Capture(levelRE, s); v != "" {
				level, _ = strconv.Atoi(v)
			}
		}
	})
	want := "/avatar/" + id + ".png"
	nick = strings.TrimSpace(nick)
	if depth != 0 || cards != 1 || names != 1 || images != 1 || link != path || nick == "" || image != want && image != want+"?large=true" {
		return nil, bz.Invalid("Could not verify a unique account, nickname and avatar. Check the account ID and page structure.")
	}
	return bz.Object{"account_id": id, "nickname": nick, "avatar": bz.Site + image, "level": level, "created_at": created, "source": bz.Site + path}, nil
}

func imageSize(data []byte) (string, int, int, error) {
	be := binary.BigEndian
	if bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")) {
		pixels := false
		for pos := 8; pos+12 <= len(data); {
			length := int(be.Uint32(data[pos:]))
			end := pos + 8 + length
			if length < 0 || end+4 > len(data) || end < pos+8 || crc32.ChecksumIEEE(data[pos+4:end]) != be.Uint32(data[end:]) {
				break
			}
			kind := string(data[pos+4 : pos+8])
			if kind == "IEND" {
				if length == 0 && end+4 == len(data) && pixels {
					return "png", int(be.Uint32(data[16:])), int(be.Uint32(data[20:])), nil
				}
				break
			}
			if kind == "IDAT" && length > 0 {
				pixels = true
			}
			pos = end + 4
		}
	}
	if bytes.HasPrefix(data, []byte{255, 216}) && bytes.HasSuffix(data, []byte{255, 217}) {
		width, height := -1, -1
		for i := 2; i+4 <= len(data) && data[i] == 255; {
			marker := data[i+1]
			if marker == 255 {
				i++
				continue
			}
			size := int(be.Uint16(data[i+2:]))
			if size < 2 || i+size+2 > len(data) {
				break
			}
			if marker >= 0xc0 && marker <= 0xc2 && size >= 11 {
				width = int(be.Uint16(data[i+7:]))
				height = int(be.Uint16(data[i+5:]))
			}
			if marker == 0xda {
				if width >= 0 && size >= 8 && i+2+size < len(data)-2 {
					return "jpg", width, height, nil
				}
				break
			}
			i += size + 2
		}
	}
	return "", 0, 0, bz.Invalid("Provide a square PNG or JPEG image.")
}

func picture(path string) (bz.Object, []byte, error) {
	b, e := fileio.ReadLocal(path, bz.PageLimit)
	if e != nil {
		return nil, nil, e
	}
	ext, w, h, e := imageSize(b)
	if e != nil {
		return nil, nil, e
	}
	if w <= 0 || w != h {
		return nil, nil, bz.Invalid("Use a square avatar.")
	}
	return bz.Object{"file": filepath.Base(path), "format": ext, "width": w, "height": h, "bytes": len(b), "sha256": fileio.Digest(b)}, b, nil
}

func avatarHash(c *bz.Client, uid string) (string, error) {
	b, e := c.Get(fmt.Sprintf("/avatar/%s.png?large=true&v=%d", uid, time.Now().UnixNano()), false)
	if e != nil {
		return "", e
	}
	if _, _, _, e = imageSize(b); e != nil {
		return "", bz.Invalid("Could not verify the remote avatar. Check it manually.")
	}
	return fileio.Digest(b), nil
}

func Edit(c *bz.Client, field, value, apply string) (bz.Object, error) {
	var target any = value
	var data []byte
	var e error
	requestValue := value
	switch field {
	case "nickname":
		if !nickRE.MatchString(value) {
			return nil, bz.Invalid("Use 3 to 18 Chinese characters, letters, digits or underscores. A nickname cannot start with a digit.")
		}
	case "avatar":
		target, data, e = picture(value)
		if e != nil {
			return nil, e
		}
		requestValue = opstate.LocalPath(value)
	default:
		return nil, bz.Invalid("Unsupported profile field.")
	}
	uid := apply
	if uid == "" {
		_, uid, e = c.Listing("")
		if e != nil {
			return nil, e
		}
	}
	folder, e := c.AccountDirectory("profile", uid)
	if e != nil {
		return nil, e
	}
	lock, e := opstate.Exclusive(folder)
	if e != nil {
		return nil, e
	}
	defer lock.Close()
	if apply != "" {
		if _, _, e = c.Listing(uid); e != nil {
			return nil, e
		}
	}
	path := filepath.Join(folder, "preview")
	slot, e := opstate.NewPreview(path, uid, "profile", field, requestValue)
	if e != nil {
		return nil, e
	}
	var saved bz.Object
	if apply != "" {
		saved, e = slot.Take("")
	} else {
		e = slot.Begin(true)
	}
	if e != nil {
		return nil, e
	}
	profile, e := Info(c, uid)
	if e != nil {
		return nil, e
	}
	before, after := profile.String("nickname"), value
	if field == "avatar" {
		before, e = avatarHash(c, uid)
		if e != nil {
			return nil, e
		}
		after = bz.AsObject(target).String("sha256")
	}
	changed := before != after
	plan := bz.Object{"account_id": uid, "nickname": profile["nickname"], "avatar": profile["avatar"], "field": field, "before": before, "after": target, "change_required": changed}
	if apply == "" {
		if e = slot.Save(plan, nil); e != nil {
			return nil, e
		}
		return plan.With(bz.Object{"dry_run": true}), nil
	}
	if !saved.Equal(plan) {
		return nil, bz.Invalid("The profile or input has changed. Preview again.")
	}
	if !changed {
		return plan.With(bz.Object{"dry_run": false, "changed": false}), nil
	}
	if e = opstate.Invalidate(path); e != nil {
		return nil, e
	}
	if _, _, e = c.Listing(uid); e != nil {
		return nil, e
	}
	if field == "nickname" {
		_, e = c.Submit("/config/changenick", url.Values{"nick": {value}})
	} else {
		ext := bz.AsObject(target).String("format")
		kind := "image/jpeg"
		if ext == "png" {
			kind = "image/png"
		}
		_, e = c.SubmitFile("/config/changeavatar", nil, "avatar", "avatar."+ext, data, kind)
	}
	ack := e == nil
	failure := bz.Object{}
	if !ack {
		if bz.ErrorCode(e) != "WRITE_UNKNOWN" {
			return nil, e
		}
		failure = bz.ErrorInfo(e)
	}
	receipt := plan.With(bz.Object{"dry_run": false, "changed": true, "acknowledged": ack})
	if field == "nickname" {
		var result bz.Object
		result, e = Info(c, uid)
		if e == nil && result["nickname"] == target {
			return receipt.With(bz.Object{"nickname": target, "verification": "nickname"}), nil
		}
	} else {
		var current string
		current, e = avatarHash(c, uid)
		if e == nil {
			if current == after {
				return receipt.With(bz.Object{"verification": "exact_bytes", "remote_sha256": current}), nil
			}
			if ack && current != before {
				return receipt.With(bz.Object{"verification": "avatar_changed", "remote_sha256": current}), nil
			}
		}
	}
	if e != nil {
		failure.With(bz.ErrorInfo(e))
	}
	return nil, bz.Uncertain("The update is unconfirmed. Check the profile and avatar. Do not retry automatically.", failure, bz.Object{"action": "edit", "account_id": uid, "phase": "verify", "acknowledged": ack, "next_command": []string{"botzone", "profile", "info", uid}})
}
