// Package profile reads public account details and previews, applies and
// verifies changes to the signed-in user's nickname or avatar.
package profile

import (
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
)

var levelRE = regexp.MustCompile(`^\s*(\d+)\s*级\s*$`)

var nickRE = regexp.MustCompile(`^[_A-Za-z一-龥][_A-Za-z0-9一-龥]{2,17}$`)

// Info reads a public profile. With no account ID, find the signed-in
// account first, then fetch its profile without the session cookie.
func Info(client *bz.Client, accountID string) (bz.Object, error) {
	if accountID == "" {
		_, owner, err := client.Listing("")
		if err != nil {
			return nil, err
		}
		accountID = owner
	}
	path := "/account/" + accountID
	src, err := client.Public(path)
	if err != nil {
		return nil, err
	}
	return parseProfile(src, accountID, path)
}

// parseProfile requires one complete card matching the account link and avatar.
func parseProfile(src, accountID, path string) (bz.Object, error) {
	var depth, cardCount, avatarCount, nameCount int
	var level, created any
	var currentLink, spanField, nameLink, nickname, avatar string
	bz.Tokens(src, func(tag string, attrs bz.Attrs, text string) {
		switch tag {
		case "div":
			if depth > 0 {
				depth++
			} else if attrs["itemtype"] == "http://schema.org/Person" || attrs["itemtype"] == "https://schema.org/Person" {
				cardCount++
				depth = 1
			}
		case "/div":
			if depth > 0 {
				depth--
			}
		case "/a":
			currentLink = ""
		case "/span":
			spanField = ""
		}
		if depth == 0 {
			return
		}
		switch {
		case tag == "img" && strings.HasPrefix(attrs["src"], "/avatar/"):
			avatarCount++
			avatar = attrs["src"]
		case tag == "a":
			currentLink = attrs["href"]
		case tag == "span" && attrs["itemprop"] == "name":
			spanField = "name"
			nameLink = currentLink
			nameCount++
		case tag == "span" && attrs.Class("label"):
			spanField = "level"
		case attrs["itemprop"] == "birthDate":
			created = bz.OrNull(attrs["datetime"])
		case tag == "" && spanField == "name":
			nickname += text
		case tag == "" && spanField == "level":
			if number := bz.Capture(levelRE, text); number != "" {
				level, _ = strconv.Atoi(number)
			}
		}
	})

	// Bind the nickname and avatar to one complete Person card. Other users
	// may also appear elsewhere on the same page.
	expectedAvatar := "/avatar/" + accountID + ".png"
	nickname = strings.TrimSpace(nickname)
	uniqueCard := depth == 0 && cardCount == 1 && nameCount == 1 && avatarCount == 1
	validAvatar := avatar == expectedAvatar || avatar == expectedAvatar+"?large=true"
	if !uniqueCard || nameLink != path || nickname == "" || !validAvatar {
		return nil, bz.Invalid(
			"Could not verify a unique account, nickname and avatar. Check the account ID and page structure.",
		)
	}
	return bz.Object{
		"account_id": accountID,
		"nickname":   nickname,
		"avatar":     bz.Site + avatar,
		"level":      level,
		"created_at": created,
		"source":     bz.Site + path,
	}, nil
}

// Edit previews a change when apply is empty. Applying requires an account ID
// and an unchanged plan from a previous preview by the same caller.
func Edit(client *bz.Client, field, value, apply string) (bz.Object, error) {
	var target any = value
	var data []byte
	var err error
	requestValue := value
	switch field {
	case "nickname":
		if !nickRE.MatchString(value) {
			return nil, bz.Invalid(
				"Use 3 to 18 Chinese characters, letters, digits or underscores. A nickname cannot start with a digit.",
			)
		}
	case "avatar":
		target, data, err = picture(value)
		if err != nil {
			return nil, err
		}
		requestValue = opstate.LocalPath(value)
	default:
		return nil, bz.Invalid("Unsupported profile field.")
	}
	accountID := apply
	if accountID == "" {
		_, accountID, err = client.Listing("")
		if err != nil {
			return nil, err
		}
	}
	folder, err := client.AccountDirectory("profile", accountID)
	if err != nil {
		return nil, err
	}
	lock, err := opstate.Exclusive(folder)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	// Before consuming an approval, confirm that this is the reviewed account.
	if apply != "" {
		if _, _, err = client.Listing(accountID); err != nil {
			return nil, err
		}
	}
	path := filepath.Join(folder, "preview")
	preview, err := opstate.NewPreview(path, accountID, "profile", field, requestValue)
	if err != nil {
		return nil, err
	}
	var approved bz.Object
	if apply != "" {
		approved, err = preview.Take("")
	} else {
		err = preview.Begin(true)
	}
	if err != nil {
		return nil, err
	}
	plan, err := editPlan(client, accountID, field, target)
	if err != nil {
		return nil, err
	}
	if apply == "" {
		if err := preview.Save(plan, nil); err != nil {
			return nil, err
		}
		return plan.With(bz.Object{"dry_run": true}), nil
	}
	if !approved.Equal(plan) {
		return nil, bz.Invalid("The profile or input has changed. Preview again.")
	}
	if plan["change_required"] == false {
		return plan.With(bz.Object{"dry_run": false, "changed": false}), nil
	}
	if err := opstate.Invalidate(path); err != nil {
		return nil, err
	}

	// Recheck the active account immediately before the single write.
	if _, _, err := client.Listing(accountID); err != nil {
		return nil, err
	}
	if field == "nickname" {
		_, err = client.Submit("/config/changenick", url.Values{"nick": {value}})
	} else {
		format := bz.AsObject(target).String("format")
		contentType := "image/jpeg"
		if format == "png" {
			contentType = "image/png"
		}
		_, err = client.SubmitFile("/config/changeavatar", nil, "avatar", "avatar."+format, data, contentType)
	}
	return verifyEdit(client, plan, err)
}

// editPlan compares the requested nickname or avatar digest with the public profile.
func editPlan(client *bz.Client, accountID, field string, target any) (bz.Object, error) {
	profile, err := Info(client, accountID)
	if err != nil {
		return nil, err
	}
	before := profile.String("nickname")
	after := target
	if field == "avatar" {
		before, err = avatarHash(client, accountID)
		if err != nil {
			return nil, err
		}
		// Compare file contents while retaining the reviewed metadata in the plan.
		after = bz.AsObject(target).String("sha256")
	}
	return bz.Object{
		"account_id":      accountID,
		"nickname":        profile["nickname"],
		"avatar":          profile["avatar"],
		"field":           field,
		"before":          before,
		"after":           target,
		"change_required": before != after,
	}, nil
}

// verifyEdit checks the public profile even after a lost reply without resubmitting.
func verifyEdit(client *bz.Client, plan bz.Object, submitErr error) (bz.Object, error) {
	acknowledged := submitErr == nil
	failure := bz.Object{}
	if !acknowledged {
		if bz.ErrorCode(submitErr) != "WRITE_UNKNOWN" {
			return nil, submitErr
		}
		failure = bz.ErrorInfo(submitErr)
	}
	receipt := plan.With(bz.Object{"dry_run": false, "changed": true, "acknowledged": acknowledged})
	accountID := plan.String("account_id")
	var err error
	if plan["field"] == "nickname" {
		var current bz.Object
		current, err = Info(client, accountID)
		if err == nil && current["nickname"] == plan["after"] {
			return receipt.With(bz.Object{"nickname": plan["after"], "verification": "nickname"}), nil
		}
	} else {
		var current string
		current, err = avatarHash(client, accountID)
		if err == nil {
			if current == plan.Map("after").String("sha256") {
				return receipt.With(bz.Object{"verification": "exact_bytes", "remote_sha256": current}), nil
			}
			// Botzone may re-encode an image. A different digest alone suffices
			// only when the server also acknowledged the upload.
			if acknowledged && current != plan["before"] {
				return receipt.With(bz.Object{"verification": "avatar_changed", "remote_sha256": current}), nil
			}
		}
	}
	if err != nil {
		failure.With(bz.ErrorInfo(err))
	}
	return nil, bz.Uncertain(
		"The update is unconfirmed. Check the profile and avatar. Do not retry automatically.",
		failure,
		bz.Object{
			"action":       "edit",
			"account_id":   accountID,
			"phase":        "verify",
			"acknowledged": acknowledged,
			"next_command": []string{"botzone", "profile", "info", accountID},
		},
	)
}
