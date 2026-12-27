package botzone

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
)

const localKeyEnv = "BOTZONE_LOCALAI_KEY"

type KeyPrompt func(account string, save bool) (string, error)

func targetAccount() (string, error) {
	id, set := os.LookupEnv("BOTZONE_USER_ID")
	if set && !ValidID(id) {
		return "", Invalid("Check BOTZONE_USER_ID.")
	}
	return id, nil
}
func (c *Client) keyPath(id string) string { return filepath.Join(c.Home, "localai-"+id+KeySuffix) }
func (c *Client) KeyStatus() (Object, error) {
	target, e := targetAccount()
	if e != nil {
		return nil, e
	}
	ids := []string{}
	files, e := os.ReadDir(c.Home)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	for _, file := range files {
		id := strings.TrimSuffix(strings.TrimPrefix(file.Name(), "localai-"), KeySuffix)
		if ValidID(id) && filepath.Base(c.keyPath(id)) == file.Name() && file.Type().IsRegular() {
			ids = append(ids, id)
		}
	}
	_, external := os.LookupEnv(localKeyEnv)
	return Object{"saved_accounts": ids, "external": external, "external_account": orNull(target), "can_save": true, "authenticated": nil}, nil
}
func checkedKey(key string) (string, error) {
	if !utf8.ValidString(key) || utf8.RuneCountInString(key) > 10 || strings.TrimSpace(key) == "" || key == "." || key == ".." || strings.IndexFunc(key, func(c rune) bool { return !unicode.IsPrint(c) }) >= 0 {
		return "", Invalid("Check the LocalAI key format.")
	}
	return key, nil
}
func (c *Client) ConfigureKey(uid string, remove bool, prompt KeyPrompt) (Object, error) {
	if e := c.Persistent(); e != nil {
		return nil, e
	}
	if uid == "" {
		target, e := targetAccount()
		if e != nil {
			return nil, e
		}
		_, uid, e = c.listing(target)
		if ErrorCode(e) == "AUTH_REQUIRED" {
			return nil, Invalid("Specify an account ID or sign in with botzone auth login first.")
		}
		if e != nil {
			return nil, e
		}
	}
	if !ValidID(uid) {
		return nil, Invalid("Invalid LocalAI account ID.")
	}
	path := c.keyPath(uid)
	if st, e := os.Lstat(path); e == nil && !st.Mode().IsRegular() || e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, Invalid("Cannot safely access the LocalAI credentials file.")
	}
	_, external := os.LookupEnv(localKeyEnv)
	if remove {
		if e := RemoveFile(path); e != nil {
			return nil, e
		}
	} else {
		if external {
			return nil, Invalid("BOTZONE_LOCALAI_KEY takes precedence. Unset it before saving.")
		}
		v, e := prompt(uid, true)
		if e != nil {
			return nil, e
		}
		v, e = checkedKey(v)
		if e != nil {
			return nil, e
		}
		if e = SaveProtected(path, []byte(uid+"\n"+v)); e != nil {
			return nil, Invalid("Could not safely save the LocalAI key on this machine.")
		}
	}
	return Object{"account_id": uid, "saved": !remove, "external": external, "authenticated": nil}, nil
}

// Inspect the official form only. Never navigate to or display the connection URL.
func onlineKey(uid, src string) (string, error) {
	z := html.NewTokenizer(strings.NewReader(src))
	var links []string
	active := false
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			break
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken && kind != html.EndTagToken {
			continue
		}
		tok := z.Token()
		id := ""
		for _, a := range tok.Attr {
			if a.Key == "id" {
				id = a.Val
			}
		}
		if tok.Data == "form" {
			active = kind == html.StartTagToken && id == "frmLocalAIConfig"
		}
		if active && tok.Data == "a" && id == "aConnectURL_localai" {
			for _, a := range tok.Attr {
				if a.Key == "href" {
					links = append(links, a.Val)
				}
			}
		}
	}
	if len(links) == 0 || len(links) == 1 && links[0] == "" {
		return "", Invalid("No LocalAI connection URL found. Check the LocalAI settings in My Bots.")
	}
	invalid := Invalid("The LocalAI URL does not match the expected site, account or format.")
	if len(links) != 1 {
		return "", invalid
	}
	link, ok := strings.CutPrefix(strings.TrimPrefix(links[0], Site), "/api/"+uid+"/")
	part, end := strings.CutSuffix(strings.TrimSuffix(link, "/"), "/localai")
	if !ok || !end || strings.ContainsAny(part, "/?#\\") || strings.IndexFunc(part, unicode.IsSpace) >= 0 {
		return "", invalid
	}
	v, e := url.PathUnescape(part)
	if e != nil {
		return "", invalid
	}
	return checkedKey(v)
}
func existsOrUnsafe(path string) bool { _, e := os.Lstat(path); return !errors.Is(e, os.ErrNotExist) }
func (c *Client) resolveLocalAI() (Object, string, error) {
	uid, e := targetAccount()
	if e != nil {
		return nil, "", e
	}
	_, cookie := os.LookupEnv("BOTZONE_COOKIE")
	_, external := os.LookupEnv(localKeyEnv)
	var login any
	var page string
	if c.Cookie != "" || cookie || existsOrUnsafe(c.SessionFile()) {
		page, uid, e = c.listing(uid)
		if e != nil {
			return nil, "", e
		}
		login = uid
	} else if uid == "" || !external {
		if e := c.Persistent(); e != nil {
			return nil, "", e
		}
		if uid == "" {
			config, e := c.KeyStatus()
			if e != nil {
				return nil, "", e
			}
			ids := config["saved_accounts"].([]string)
			if external || len(ids) != 1 {
				return nil, "", Invalid("Cannot determine the match account. Run botzone auth login or set BOTZONE_USER_ID.")
			}
			uid = ids[0]
		}
	}
	source := "prompt"
	switch {
	case external:
		source = "environment"
	case existsOrUnsafe(c.keyPath(uid)):
		source = "saved"
	case login != nil:
		source = "online"
	}
	return Object{"account_id": uid, "login_account": login, "key_source": source}, page, nil
}
func (c *Client) CheckKey() (Object, error) {
	info, page, e := c.resolveLocalAI()
	if e != nil {
		return nil, e
	}
	if page != "" {
		if _, e := onlineKey(info.String("account_id"), page); e != nil {
			return nil, e
		}
	}
	return info.With(Object{"available": page != "", "authenticated": nil}), nil
}
func (c *Client) localCredential(info Object, page string, prompt KeyPrompt) (string, error) {
	uid := info.String("account_id")
	if !ValidID(uid) {
		return "", Invalid("Invalid account.")
	}
	switch info["key_source"] {
	case "environment":
		return checkedKey(os.Getenv(localKeyEnv))
	case "online":
		return onlineKey(uid, page)
	case "saved":
		data, err := ReadSecret(c.keyPath(uid))
		owner, key, ok := strings.Cut(string(data), "\n")
		v, e := checkedKey(key)
		if err != nil || !ok || owner != uid || e != nil {
			return "", Invalid("Invalid saved LocalAI credentials. Check the file and run botzone localai key " + uid + ".")
		}
		return v, nil
	}
	v, e := prompt(uid, false)
	if e != nil {
		return "", e
	}
	return checkedKey(v)
}
