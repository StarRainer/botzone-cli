package botzone

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var levelRE = regexp.MustCompile(`^\s*(\d+)\s*级\s*$`)
var nickRE = regexp.MustCompile(`^[_A-Za-z一-龥][_A-Za-z0-9一-龥]{2,17}$`)

func (c *Client) Profile(id string) (Object, error) {
	if id == "" {
		_, owner, e := c.listing("")
		if e != nil {
			return nil, e
		}
		id = owner
	}
	path := "/account/" + id
	src, e := c.public(path)
	if e != nil {
		return nil, e
	}
	depth, cards, images, names := 0, 0, 0, 0
	var level, created any
	var href, field, link, nick, image string
	tokens(src, func(tag string, a attrs, s string) {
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
		case tag == "span" && a.class("label"):
			field = "level"
		case a["itemprop"] == "birthDate":
			created = orNull(a["datetime"])
		case tag == "" && field == "name":
			nick += s
		case tag == "" && field == "level":
			if v := capture(levelRE, s); v != "" {
				level, _ = strconv.Atoi(v)
			}
		}
	})
	want := "/avatar/" + id + ".png"
	nick = strings.TrimSpace(nick)
	if depth != 0 || cards != 1 || names != 1 || images != 1 || link != path || nick == "" || image != want && image != want+"?large=true" {
		return nil, Invalid("Could not verify a unique account, nickname and avatar. Check the account ID and page structure.")
	}
	return Object{"account_id": id, "nickname": nick, "avatar": Site + image, "level": level, "created_at": created, "source": Site + path}, nil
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
	return "", 0, 0, Invalid("Provide a square PNG or JPEG image.")
}
func readLocal(path string, limit int64) ([]byte, error) {
	st, e := os.Stat(path)
	if e != nil || !st.Mode().IsRegular() {
		return nil, Invalid("Choose a regular local file.")
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil {
		return nil, e
	}
	if int64(len(b)) > limit {
		return nil, Invalid("File exceeds the read limit.")
	}
	return b, nil
}
func picture(path string) (Object, []byte, error) {
	b, e := readLocal(path, PageLimit)
	if e != nil {
		return nil, nil, e
	}
	ext, w, h, e := imageSize(b)
	if e != nil {
		return nil, nil, e
	}
	if w <= 0 || w != h {
		return nil, nil, Invalid("Use a square avatar.")
	}
	return Object{"file": filepath.Base(path), "format": ext, "width": w, "height": h, "bytes": len(b), "sha256": digest(b)}, b, nil
}
func (c *Client) avatarHash(uid string) (string, error) {
	b, e := c.get(fmt.Sprintf("/avatar/%s.png?large=true&v=%d", uid, time.Now().UnixNano()), false)
	if e != nil {
		return "", e
	}
	if _, _, _, e = imageSize(b); e != nil {
		return "", Invalid("Could not verify the remote avatar. Check it manually.")
	}
	return digest(b), nil
}
func (c *Client) EditProfile(field, value, apply string) (Object, error) {
	var target any = value
	var data []byte
	var e error
	requestValue := value
	switch field {
	case "nickname":
		if !nickRE.MatchString(value) {
			return nil, Invalid("Use 3 to 18 Chinese characters, letters, digits or underscores. A nickname cannot start with a digit.")
		}
	case "avatar":
		target, data, e = picture(value)
		if e != nil {
			return nil, e
		}
		requestValue = localPath(value)
	default:
		return nil, Invalid("Unsupported profile field.")
	}
	uid := apply
	if uid == "" {
		_, uid, e = c.listing("")
		if e != nil {
			return nil, e
		}
	}
	folder, e := c.accountDirectory("profile", uid)
	if e != nil {
		return nil, e
	}
	lock, e := exclusive(folder)
	if e != nil {
		return nil, e
	}
	defer lock.Close()
	if apply != "" {
		if _, _, e = c.listing(uid); e != nil {
			return nil, e
		}
	}
	path := filepath.Join(folder, "preview")
	slot, e := newPreview(path, uid, "profile", field, requestValue)
	if e != nil {
		return nil, e
	}
	var saved Object
	if apply != "" {
		saved, e = slot.take("")
	} else {
		e = slot.begin(true)
	}
	if e != nil {
		return nil, e
	}
	profile, e := c.Profile(uid)
	if e != nil {
		return nil, e
	}
	before, after := profile.String("nickname"), value
	if field == "avatar" {
		before, e = c.avatarHash(uid)
		if e != nil {
			return nil, e
		}
		after = AsObject(target).String("sha256")
	}
	changed := before != after
	plan := Object{"account_id": uid, "nickname": profile["nickname"], "avatar": profile["avatar"], "field": field, "before": before, "after": target, "change_required": changed}
	if apply == "" {
		if e = slot.save(plan, nil); e != nil {
			return nil, e
		}
		return plan.With(Object{"dry_run": true}), nil
	}
	if !saved.Equal(plan) {
		return nil, Invalid("The profile or input has changed. Preview again.")
	}
	if !changed {
		return plan.With(Object{"dry_run": false, "changed": false}), nil
	}
	if e = invalidate(path); e != nil {
		return nil, e
	}
	if _, _, e = c.listing(uid); e != nil {
		return nil, e
	}
	if field == "nickname" {
		_, e = c.submit("/config/changenick", url.Values{"nick": {value}})
	} else {
		ext := AsObject(target).String("format")
		kind := "image/jpeg"
		if ext == "png" {
			kind = "image/png"
		}
		_, e = c.submitFile("/config/changeavatar", nil, "avatar", "avatar."+ext, data, kind)
	}
	ack := e == nil
	failure := Object{}
	if !ack {
		if ErrorCode(e) != "WRITE_UNKNOWN" {
			return nil, e
		}
		failure = ErrorInfo(e)
	}
	receipt := plan.With(Object{"dry_run": false, "changed": true, "acknowledged": ack})
	if field == "nickname" {
		var result Object
		result, e = c.Profile(uid)
		if e == nil && result["nickname"] == target {
			return receipt.With(Object{"nickname": target, "verification": "nickname"}), nil
		}
	} else {
		var current string
		current, e = c.avatarHash(uid)
		if e == nil {
			if current == after {
				return receipt.With(Object{"verification": "exact_bytes", "remote_sha256": current}), nil
			}
			if ack && current != before {
				return receipt.With(Object{"verification": "avatar_changed", "remote_sha256": current}), nil
			}
		}
	}
	if e != nil {
		failure.With(ErrorInfo(e))
	}
	return nil, Uncertain("The update is unconfirmed. Check the profile and avatar. Do not retry automatically.", failure, Object{"action": "edit", "account_id": uid, "phase": "verify", "acknowledged": ack, "next_command": []string{"botzone", "profile", "info", uid}})
}
