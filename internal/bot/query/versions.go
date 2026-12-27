package query

import (
	"strconv"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
)

// parseVersions assigns zero-based version numbers from the order of the platform's
// array. Rejecting duplicate IDs and conflicting numbers prevents
// selecting the wrong source file.
func parseVersions(botID string, doc bz.Object) (bz.Object, error) {
	bot := doc.Map("bot")
	if doc["success"] != true || bot["_id"] != botID {
		return nil, bz.Invalid("Bot not found, inaccessible or session expired.")
	}
	if _, ok := bot["name"].(string); !ok {
		return nil, bz.Invalid("Invalid Bot name or description format.")
	}
	if description, ok := bot["desc"]; ok {
		if _, ok = description.(string); !ok {
			return nil, bz.Invalid("Invalid Bot name or description format.")
		}
	}
	items := bot.List("versions")
	if items == nil || bot.Map("game") == nil || bot.Map("user") == nil {
		return nil, bz.InvalidResponse()
	}
	versions := []bz.Object{}
	ids := make([]string, len(items))
	for i, raw := range items {
		version := bz.AsObject(raw)
		ids[i] = version.String("_id")
		order, hasOrder := version["ver"]
		if hasOrder && order != float64(i) && order != i {
			return nil, bz.Invalid("Invalid version IDs or version order.")
		}
		updated := version["updated_at"]
		if (updated == nil || updated == "") && i == len(items)-1 {
			updated = bot["last_version_update_at"]
		}
		desc, ok := version["desc"]
		if !ok {
			desc = ""
		}
		versions = append(versions, bz.Object{
			"version":     i,
			"version_id":  ids[i],
			"description": desc,
			"disabled":    version["disabled"],
			"extension":   version["extension"],
			"updated_at":  updated,
		})
	}
	if len(ids) > 0 && !bz.ValidVersionIDs(botID, ids) {
		return nil, bz.Invalid("Invalid version IDs or version order.")
	}
	var openSource any
	if val, ok := bot["opensource"].(bool); ok {
		openSource = val
	}
	return bz.Object{
		"bot_id":            botID,
		"author_id":         bot.Map("user")["_id"],
		"description":       bot["desc"],
		"ranked":            bot["ranked"],
		"score":             bot["score"],
		"deleted":           bot["deleted"],
		"rankplaycount":     bot["rankplaycount"],
		"realrankplaycount": bot["realrankplaycount"],
		"simple_io":         bot["simpleio"],
		"persistent":        bot["enable_keep_running"],
		"name":              bot["name"],
		"author":            bot.Map("user")["name"],
		"game_id":           bot.Map("game")["_id"],
		"game":              bot.Map("game")["name"],
		"open_source":       openSource,
		"latest_extension":  bot["extension"],
		"versions":          versions,
		"source":            bz.Site + "/mybots/detail/" + botID,
		"fetched_at":        bz.Timestamp(),
	}, nil
}

// VersionRows reads a Bot's version array in publication order without a request.
func VersionRows(info bz.Object) []bz.Object {
	return info.Objects("versions")
}

// findVersion selects a version by its zero-based number, full version ID or the
// literal latest. An empty history has no latest version.
func findVersion(rows []bz.Object, selector string) (bz.Object, error) {
	if selector == "latest" && len(rows) > 0 {
		return rows[len(rows)-1], nil
	}
	// Preserve canonical zero-based selectors. A 24-digit ID can consist
	// entirely of digits, so an out-of-range number still needs an ID lookup.
	if n, err := strconv.Atoi(selector); err == nil && n >= 0 && n < len(rows) && strconv.Itoa(n) == selector {
		return rows[n], nil
	}
	for _, version := range rows {
		if selector == version["version_id"] {
			return version, nil
		}
	}
	return nil, bz.Invalid("Version not found.")
}

// DetailsForBot loads version history. Private reads also check ownership
// and compare the current version with the signed-in user's listing.
func DetailsForBot(client *bz.Client, id string, private bool) (bz.Object, error) {
	if !bz.ValidID(id) {
		return nil, bz.Invalid("A full Bot ID is required.")
	}
	var owner string
	var row bz.Object
	if private {
		src, accountID, err := client.Listing("")
		if err != nil {
			return nil, err
		}
		owner = accountID
		entries, err := Inventory(src)
		if err != nil {
			return nil, err
		}
		row, err = SingleBot(entries, id)
		if err != nil {
			return nil, err
		}
	}
	data, err := client.Get("/mybots/detail/"+id, private)
	if err != nil {
		return nil, err
	}
	doc, err := bz.ParseObject(data)
	if err != nil {
		return nil, err
	}
	info, err := parseVersions(id, doc)
	if err != nil {
		return nil, err
	}
	if private && !matchesPrivateListing(info, row, owner) {
		return nil, bz.Invalid("The listing, owner or version does not match. Export stopped.")
	}
	return info, nil
}

// matchesPrivateListing checks ownership, visibility and the latest version against
// the signed-in user's listing before allowing a private read.
func matchesPrivateListing(info, row bz.Object, owner string) bool {
	versionCount := len(VersionRows(info))
	return info["author_id"] == owner &&
		info["deleted"] == false &&
		versionCount > 0 &&
		info["name"] == row["name"] &&
		info["game_id"] == row["game_id"] &&
		info["open_source"] == row["open_source"] &&
		versionCount-1 == row["version"]
}

// latest projects the newest version onto the Bot summary and omits
// the full history from the result.
func latest(info bz.Object) (bz.Object, error) {
	version, err := findVersion(VersionRows(info), "latest")
	if err != nil {
		return nil, err
	}
	return info.Without("versions").With(bz.Object{
		"version":    version["version"],
		"version_id": version["version_id"],
		"disabled":   version["disabled"],
	}), nil
}

// Info returns the newest version of a Bot for the info command.
func Info(client *bz.Client, id string) (bz.Object, error) {
	info, err := DetailsForBot(client, id, false)
	if err != nil {
		return nil, err
	}
	return latest(info)
}

// FetchVersionHistory returns all versions unless a selector limits the result to one.
func FetchVersionHistory(client *bz.Client, id, selector string) (bz.Object, error) {
	info, err := DetailsForBot(client, id, false)
	if err != nil {
		return nil, err
	}
	if selector != "" {
		v, err := findVersion(VersionRows(info), selector)
		if err != nil {
			return nil, err
		}
		info["versions"] = []bz.Object{v}
	}
	return info, nil
}
