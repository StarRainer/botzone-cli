// Package query reads Bot inventories, versions and sources without submitting changes.
package query

import (
	"strconv"
	"strings"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	games "github.com/StarRainer/botzone-cli/internal/game"
)

// boolAttr decodes a literal boolean from an HTML attribute.
// A missing or unfamiliar value stays unknown so it cannot be
// mistaken for a disabled setting.
func boolAttr(s string) any {
	if s == "true" {
		return true
	}
	if s == "false" {
		return false
	}
	return nil
}

// Inventory parses the Bot rows from an account or My Bots page.
func Inventory(src string) ([]bz.Object, error) {
	bots := []bz.Object{}
	var bot bz.Object
	var field, end string
	var inVersion bool
	var err error
	bz.Tokens(src, func(tag string, attrs bz.Attrs, s string) {
		if err != nil {
			return
		}
		if tag == "a" && attrs.Class("botlistitem") {
			if !attrs.Has("data-gameid") && !attrs.Has("data-botid") && !attrs.Has("data-id") {
				return
			}
			if attrs.Has("data-opensrc") && boolAttr(attrs["data-opensrc"]) == nil {
				err = bz.Invalid("Could not determine source visibility.")
				return
			}
			id := attrs["data-botid"]
			if id == "" {
				id = attrs["data-id"]
			}
			bot = bz.Object{
				"bot_id":      id,
				"game_id":     attrs["data-gameid"],
				"name":        "",
				"description": "",
				"version":     "",
				"extension":   nil,
				"simple_io":   boolAttr(attrs["data-simpleio"]),
				"persistent":  boolAttr(attrs["data-enablekeeprunning"]),
				"open_source": boolAttr(attrs["data-opensrc"]),
			}
			if attrs.Has("data-ext") {
				bot["extension"] = attrs["data-ext"]
			}
		}
		if bot == nil {
			return
		}
		if tag == "p" && attrs.Class("botversion") {
			inVersion = true
		}
		property := attrs["itemprop"]
		switch {
		case property == "name" || property == "description" || property == "version":
			field, end = property, "/"+tag
		case tag == "h4":
			field, end = "name", "/h4"
		case tag == "p" && attrs.Class("botdesc"):
			field, end = "description", "/p"
		case tag == "span" && inVersion:
			field, end = "version", "/span"
		case tag == "":
			if field != "" {
				bot[field] = bot.String(field) + s
			}
		case tag == end:
			field = ""
		}
		if tag == "/p" || tag == "/a" {
			inVersion = false
		}
		if tag == "/a" {
			bot["name"] = strings.TrimSpace(bot.String("name"))
			if !bz.ValidID(bot.String("bot_id")) || !bz.ValidID(bot.String("game_id")) || bot["name"] == "" {
				err = bz.Invalid("Could not parse the Bot list.")
				return
			}
			versionText := strings.TrimSpace(bot.String("version"))
			bot["version"] = nil
			if versionText != "" {
				number, parseErr := strconv.Atoi(versionText)
				if parseErr != nil {
					err = bz.Invalid("Invalid Bot version.")
					return
				}
				bot["version"] = number
			}
			bots = append(bots, bot)
			bot = nil
			field = ""
		}
	})
	if err != nil {
		return nil, err
	}
	if bot != nil ||
		len(bots) == 0 && (!strings.Contains(src, `id="games"`) || strings.Contains(src, "data-botid=")) {
		return nil, bz.Invalid("Could not read your Bot list. Check the account, login and page structure.")
	}
	return bots, nil
}

// SingleBot requires exactly one listing for the requested Bot ID.
func SingleBot(bots []bz.Object, id string) (bz.Object, error) {
	var found bz.Object
	for _, bot := range bots {
		if bot["bot_id"] == id {
			if found != nil {
				return nil, bz.Invalid("Duplicate Bot ID in your account.")
			}
			found = bot
		}
	}
	if found == nil {
		return nil, bz.Invalid("Could not identify a unique Bot in your account.")
	}
	return found, nil
}

// CheckListing compares the Bot details with the account's listing.
func CheckListing(bots []bz.Object, live bz.Object) error {
	listed, err := SingleBot(bots, live.String("bot_id"))
	if err != nil {
		return err
	}
	for _, field := range []string{
		"name",
		"game_id",
		"version",
		"open_source",
		"extension",
		"simple_io",
		"persistent",
	} {
		detailField := field
		if field == "extension" {
			detailField = "latest_extension"
		}
		if listed[field] != nil && listed[field] != live[detailField] {
			return bz.Invalid("Your Bot list and version details disagree. Check again later.")
		}
	}
	return nil
}

// List filters the signed-in user's Bots or a specified account's public list.
func List(client *bz.Client, accountID, game, name string) (bz.Object, error) {
	path := "/mybots"
	if accountID != "" {
		path = "/account/" + accountID
	}
	html, err := client.Page(path, accountID == "")
	if err != nil {
		return nil, err
	}
	entries, err := Inventory(html)
	if err != nil {
		return nil, err
	}
	gameID := ""
	if game != "" {
		selected, err := games.Select(client, game)
		if err != nil {
			return nil, err
		}
		gameID = selected.String("game_id")
	}
	filtered := []bz.Object{}
	for _, bot := range entries {
		if (gameID == "" || bot["game_id"] == gameID) &&
			(name == "" || bz.Key(bot.String("name")) == bz.Key(name)) {
			filtered = append(filtered, bot)
		}
	}
	return bz.Object{
		"source":     bz.Site + path,
		"fetched_at": bz.Timestamp(),
		"bots":       filtered,
	}, nil
}
