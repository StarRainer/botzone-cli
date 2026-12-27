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

// KeyPrompt requests a key for one account, either to save or for one match.
type KeyPrompt func(account string, save bool) (string, error)

// targetAccount reads the optional BOTZONE_USER_ID and rejects an invalid override.
func targetAccount() (string, error) {
	id, set := os.LookupEnv("BOTZONE_USER_ID")
	if set && !bz.ValidID(id) {
		return "", bz.Invalid("Check BOTZONE_USER_ID.")
	}
	return id, nil
}

// keyPath builds the platform-specific key file path for one account.
func keyPath(c *bz.Client, id string) string {
	return filepath.Join(c.Home, "localai-"+id+bz.KeySuffix)
}

// KeyStatus lists local key sources without reading key contents or signing in.
func KeyStatus(c *bz.Client) (bz.Object, error) {
	target, err := targetAccount()
	if err != nil {
		return nil, err
	}
	ids := []string{}
	files, err := os.ReadDir(c.Home)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, file := range files {
		id := strings.TrimSuffix(strings.TrimPrefix(file.Name(), "localai-"), bz.KeySuffix)
		if bz.ValidID(id) && filepath.Base(keyPath(c, id)) == file.Name() && file.Type().IsRegular() {
			ids = append(ids, id)
		}
	}
	_, external := os.LookupEnv(localKeyEnv)
	return bz.Object{
		"saved_accounts":   ids,
		"external":         external,
		"external_account": bz.OrNull(target),
		"can_save":         true,
		"authenticated":    nil,
	}, nil
}

// checkedKey validates a key of at most ten printable characters.
// It rejects blank keys and keys consisting of one or two dots.
func checkedKey(key string) (string, error) {
	if !utf8.ValidString(key) || utf8.RuneCountInString(key) > 10 ||
		strings.TrimSpace(key) == "" || key == "." || key == ".." ||
		strings.IndexFunc(key, func(c rune) bool { return !unicode.IsPrint(c) }) >= 0 {
		return "", bz.Invalid("Check the LocalAI key format.")
	}
	return key, nil
}

// ConfigureKey saves or removes one account's key without following file links.
// An environment override blocks saving but still allows removing the local file.
func ConfigureKey(c *bz.Client, accountID string, remove bool, prompt KeyPrompt) (bz.Object, error) {
	if err := c.CheckProfilePath(); err != nil {
		return nil, err
	}
	if accountID == "" {
		target, err := targetAccount()
		if err != nil {
			return nil, err
		}
		_, accountID, err = c.Listing(target)
		if bz.ErrorCode(err) == "AUTH_REQUIRED" {
			return nil, bz.Invalid("Specify an account ID or sign in with botzone auth login first.")
		}
		if err != nil {
			return nil, err
		}
	}
	if !bz.ValidID(accountID) {
		return nil, bz.Invalid("Invalid LocalAI account ID.")
	}

	path := keyPath(c, accountID)
	info, err := os.Lstat(path)
	if (err == nil && !info.Mode().IsRegular()) || (err != nil && !errors.Is(err, os.ErrNotExist)) {
		return nil, bz.Invalid("Cannot safely access the LocalAI credentials file.")
	}
	_, external := os.LookupEnv(localKeyEnv)
	if remove {
		if err := bz.RemoveFile(path); err != nil {
			return nil, err
		}
	} else {
		if external {
			return nil, bz.Invalid("BOTZONE_LOCALAI_KEY takes precedence. Unset it before saving.")
		}
		key, err := prompt(accountID, true)
		if err != nil {
			return nil, err
		}
		key, err = checkedKey(key)
		if err != nil {
			return nil, err
		}
		if err = bz.SaveProtected(path, []byte(accountID+"\n"+key)); err != nil {
			return nil, bz.Invalid("Could not safely save the LocalAI key on this machine.")
		}
	}
	return bz.Object{
		"account_id":    accountID,
		"saved":         !remove,
		"external":      external,
		"authenticated": nil,
	}, nil
}

// onlineKey extracts one key from the expected account's LocalAI settings form.
// It never follows or displays the connection URL.
func onlineKey(accountID, src string) (string, error) {
	tokenizer := html.NewTokenizer(strings.NewReader(src))
	var links []string
	inConfigForm := false
	for {
		kind := tokenizer.Next()
		if kind == html.ErrorToken {
			break
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken && kind != html.EndTagToken {
			continue
		}
		token := tokenizer.Token()
		id := ""
		for _, attr := range token.Attr {
			if attr.Key == "id" {
				id = attr.Val
			}
		}
		if token.Data == "form" {
			inConfigForm = kind == html.StartTagToken && id == "frmLocalAIConfig"
		}
		if inConfigForm && token.Data == "a" && id == "aConnectURL_localai" {
			for _, attr := range token.Attr {
				if attr.Key == "href" {
					links = append(links, attr.Val)
				}
			}
		}
	}

	if len(links) == 0 || (len(links) == 1 && links[0] == "") {
		return "", bz.Invalid("No LocalAI connection URL found. Check the LocalAI settings in My Bots.")
	}
	invalid := bz.Invalid("The LocalAI URL does not match the expected site, account or format.")
	if len(links) != 1 {
		return "", invalid
	}
	link, ok := strings.CutPrefix(strings.TrimPrefix(links[0], bz.Site), "/api/"+accountID+"/")
	part, end := strings.CutSuffix(strings.TrimSuffix(link, "/"), "/localai")
	if !ok || !end || strings.ContainsAny(part, "/?#\\") || strings.IndexFunc(part, unicode.IsSpace) >= 0 {
		return "", invalid
	}
	key, err := url.PathUnescape(part)
	if err != nil {
		return "", invalid
	}
	return checkedKey(key)
}

// existsOrUnsafe reports whether a file exists or its absence cannot be confirmed.
// An inaccessible file must not cause a fallback to a different account or key.
func existsOrUnsafe(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, os.ErrNotExist)
}

// resolveLocalAI checks the match account against any login and selects a key source.
// With no login or explicit account, exactly one saved key must identify the user.
func resolveLocalAI(c *bz.Client) (bz.Object, string, error) {
	accountID, err := targetAccount()
	if err != nil {
		return nil, "", err
	}
	_, cookieSet := os.LookupEnv("BOTZONE_COOKIE")
	_, external := os.LookupEnv(localKeyEnv)
	var login any
	var page string
	// Validate an existing login against the requested account even when the
	// environment supplies its own LocalAI key.
	if c.Cookie != "" || cookieSet || existsOrUnsafe(c.SessionFile()) {
		page, accountID, err = c.Listing(accountID)
		if err != nil {
			return nil, "", err
		}
		login = accountID
	} else if accountID == "" || !external {
		if err := c.CheckProfilePath(); err != nil {
			return nil, "", err
		}
		if accountID == "" {
			config, err := KeyStatus(c)
			if err != nil {
				return nil, "", err
			}
			ids := config["saved_accounts"].([]string)
			if external || len(ids) != 1 {
				return nil, "", bz.Invalid("Cannot determine the match account. Run botzone auth login or set BOTZONE_USER_ID.")
			}
			accountID = ids[0]
		}
	}

	source := "prompt"
	switch {
	case external:
		source = "environment"
	case existsOrUnsafe(keyPath(c, accountID)):
		source = "saved"
	case login != nil:
		source = "online"
	}
	return bz.Object{"account_id": accountID, "login_account": login, "key_source": source}, page, nil
}

// CheckKey reports the account and key source without creating a match.
// It checks the settings form when signed in, without sending the key to the match API.
func CheckKey(c *bz.Client) (bz.Object, error) {
	info, page, err := resolveLocalAI(c)
	if err != nil {
		return nil, err
	}
	if page != "" {
		if _, err := onlineKey(info.String("account_id"), page); err != nil {
			return nil, err
		}
	}
	return info.With(bz.Object{"available": page != "", "authenticated": nil}), nil
}

// localCredential reads the selected key or prompts for one match without saving.
// A saved key must name the same account as the requested match.
func localCredential(c *bz.Client, info bz.Object, page string, prompt KeyPrompt) (string, error) {
	accountID := info.String("account_id")
	if !bz.ValidID(accountID) {
		return "", bz.Invalid("Invalid account.")
	}
	switch info["key_source"] {
	case "environment":
		return checkedKey(os.Getenv(localKeyEnv))
	case "online":
		return onlineKey(accountID, page)
	case "saved":
		data, readErr := bz.ReadSecret(keyPath(c, accountID))
		owner, rawKey, ok := strings.Cut(string(data), "\n")
		key, keyErr := checkedKey(rawKey)
		if readErr != nil || !ok || owner != accountID || keyErr != nil {
			return "", bz.Invalid("Invalid saved LocalAI credentials. Check the file and run botzone localai key " + accountID + ".")
		}
		return key, nil
	}
	key, err := prompt(accountID, false)
	if err != nil {
		return "", err
	}
	return checkedKey(key)
}
