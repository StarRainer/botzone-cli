package localai

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
)

const localKeyEnv = "BOTZONE_LOCALAI_KEY"

type KeyPrompt func(account string, save bool) (string, error)

func targetAccount() (string, error) {
	id, set := os.LookupEnv("BOTZONE_USER_ID")
	if set && !bz.ValidID(id) {
		return "", bz.Invalid("Check BOTZONE_USER_ID.")
	}
	return id, nil
}

func keyPath(c *bz.Client, id string) string {
	return filepath.Join(c.Home, "localai-"+id+bz.KeySuffix)
}

func KeyStatus(c *bz.Client) (bz.Object, error) {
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
		id := strings.TrimSuffix(strings.TrimPrefix(file.Name(), "localai-"), bz.KeySuffix)
		if bz.ValidID(id) && filepath.Base(keyPath(c, id)) == file.Name() && file.Type().IsRegular() {
			ids = append(ids, id)
		}
	}
	_, external := os.LookupEnv(localKeyEnv)
	return bz.Object{"saved_accounts": ids, "external": external, "external_account": bz.OrNull(target), "can_save": true, "authenticated": nil}, nil
}

func checkedKey(key string) (string, error) {
	if !utf8.ValidString(key) || utf8.RuneCountInString(key) > 10 || strings.TrimSpace(key) == "" || key == "." || key == ".." || strings.IndexFunc(key, func(c rune) bool { return !unicode.IsPrint(c) }) >= 0 {
		return "", bz.Invalid("Check the LocalAI key format.")
	}
	return key, nil
}

func ConfigureKey(c *bz.Client, uid string, remove bool, prompt KeyPrompt) (bz.Object, error) {
	if e := c.Persistent(); e != nil {
		return nil, e
	}
	if uid == "" {
		target, e := targetAccount()
		if e != nil {
			return nil, e
		}
		_, uid, e = c.Listing(target)
		if bz.ErrorCode(e) == "AUTH_REQUIRED" {
			return nil, bz.Invalid("Specify an account ID or sign in with botzone auth login first.")
		}
		if e != nil {
			return nil, e
		}
	}
	if !bz.ValidID(uid) {
		return nil, bz.Invalid("Invalid LocalAI account ID.")
	}
	path := keyPath(c, uid)
	if st, e := os.Lstat(path); e == nil && !st.Mode().IsRegular() || e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, bz.Invalid("Cannot safely access the LocalAI credentials file.")
	}
	_, external := os.LookupEnv(localKeyEnv)
	if remove {
		if e := bz.RemoveFile(path); e != nil {
			return nil, e
		}
	} else {
		if external {
			return nil, bz.Invalid("BOTZONE_LOCALAI_KEY takes precedence. Unset it before saving.")
		}
		v, e := prompt(uid, true)
		if e != nil {
			return nil, e
		}
		v, e = checkedKey(v)
		if e != nil {
			return nil, e
		}
		if e = bz.SaveProtected(path, []byte(uid+"\n"+v)); e != nil {
			return nil, bz.Invalid("Could not safely save the LocalAI key on this machine.")
		}
	}
	return bz.Object{"account_id": uid, "saved": !remove, "external": external, "authenticated": nil}, nil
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
		return "", bz.Invalid("No LocalAI connection URL found. Check the LocalAI settings in My Bots.")
	}
	invalid := bz.Invalid("The LocalAI URL does not match the expected site, account or format.")
	if len(links) != 1 {
		return "", invalid
	}
	link, ok := strings.CutPrefix(strings.TrimPrefix(links[0], bz.Site), "/api/"+uid+"/")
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

func resolveLocalAI(c *bz.Client) (bz.Object, string, error) {
	uid, e := targetAccount()
	if e != nil {
		return nil, "", e
	}
	_, cookie := os.LookupEnv("BOTZONE_COOKIE")
	_, external := os.LookupEnv(localKeyEnv)
	var login any
	var page string
	if c.Cookie != "" || cookie || existsOrUnsafe(c.SessionFile()) {
		page, uid, e = c.Listing(uid)
		if e != nil {
			return nil, "", e
		}
		login = uid
	} else if uid == "" || !external {
		if e := c.Persistent(); e != nil {
			return nil, "", e
		}
		if uid == "" {
			config, e := KeyStatus(c)
			if e != nil {
				return nil, "", e
			}
			ids := config["saved_accounts"].([]string)
			if external || len(ids) != 1 {
				return nil, "", bz.Invalid("Cannot determine the match account. Run botzone auth login or set BOTZONE_USER_ID.")
			}
			uid = ids[0]
		}
	}
	source := "prompt"
	switch {
	case external:
		source = "environment"
	case existsOrUnsafe(keyPath(c, uid)):
		source = "saved"
	case login != nil:
		source = "online"
	}
	return bz.Object{"account_id": uid, "login_account": login, "key_source": source}, page, nil
}

func CheckKey(c *bz.Client) (bz.Object, error) {
	info, page, e := resolveLocalAI(c)
	if e != nil {
		return nil, e
	}
	if page != "" {
		if _, e := onlineKey(info.String("account_id"), page); e != nil {
			return nil, e
		}
	}
	return info.With(bz.Object{"available": page != "", "authenticated": nil}), nil
}

func localCredential(c *bz.Client, info bz.Object, page string, prompt KeyPrompt) (string, error) {
	uid := info.String("account_id")
	if !bz.ValidID(uid) {
		return "", bz.Invalid("Invalid account.")
	}
	switch info["key_source"] {
	case "environment":
		return checkedKey(os.Getenv(localKeyEnv))
	case "online":
		return onlineKey(uid, page)
	case "saved":
		data, err := bz.ReadSecret(keyPath(c, uid))
		owner, key, ok := strings.Cut(string(data), "\n")
		v, e := checkedKey(key)
		if err != nil || !ok || owner != uid || e != nil {
			return "", bz.Invalid("Invalid saved LocalAI credentials. Check the file and run botzone localai key " + uid + ".")
		}
		return v, nil
	}
	v, e := prompt(uid, false)
	if e != nil {
		return "", e
	}
	return checkedKey(v)
}
