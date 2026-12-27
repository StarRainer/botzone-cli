// Package query reads Bot inventories, versions and sources without submitting changes.
package query

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/pmezard/go-difflib/difflib"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
	games "github.com/StarRainer/botzone-cli/internal/game"
)

func boolAttr(s string) any {
	if s == "true" {
		return true
	}
	if s == "false" {
		return false
	}
	return nil
}

func Inventory(src string) ([]bz.Object, error) {
	bots := []bz.Object{}
	var bot bz.Object
	var field, end string
	var version bool
	var err error
	bz.Tokens(src, func(tag string, a bz.Attrs, s string) {
		if err != nil {
			return
		}
		if tag == "a" && a.Class("botlistitem") {
			if !a.Has("data-gameid") && !a.Has("data-botid") && !a.Has("data-id") {
				return
			}
			if a.Has("data-opensrc") && boolAttr(a["data-opensrc"]) == nil {
				err = bz.Invalid("Could not determine source visibility.")
				return
			}
			id := a["data-botid"]
			if id == "" {
				id = a["data-id"]
			}
			bot = bz.Object{"bot_id": id, "game_id": a["data-gameid"], "name": "", "description": "", "version": "", "extension": nil, "simple_io": boolAttr(a["data-simpleio"]), "persistent": boolAttr(a["data-enablekeeprunning"]), "open_source": boolAttr(a["data-opensrc"])}
			if a.Has("data-ext") {
				bot["extension"] = a["data-ext"]
			}
		}
		if bot == nil {
			return
		}
		if tag == "p" && a.Class("botversion") {
			version = true
		}
		p := a["itemprop"]
		switch {
		case p == "name" || p == "description" || p == "version":
			field, end = p, "/"+tag
		case tag == "h4":
			field, end = "name", "/h4"
		case tag == "p" && a.Class("botdesc"):
			field, end = "description", "/p"
		case tag == "span" && version:
			field, end = "version", "/span"
		case tag == "":
			if field != "" {
				bot[field] = bot.String(field) + s
			}
		case tag == end:
			field = ""
		}
		if tag == "/p" || tag == "/a" {
			version = false
		}
		if tag == "/a" {
			bot["name"] = strings.TrimSpace(bot.String("name"))
			if !bz.ValidID(bot.String("bot_id")) || !bz.ValidID(bot.String("game_id")) || bot["name"] == "" {
				err = bz.Invalid("Could not parse the Bot list.")
				return
			}
			v := strings.TrimSpace(bot.String("version"))
			bot["version"] = nil
			if v != "" {
				n, e := strconv.Atoi(v)
				if e != nil {
					err = bz.Invalid("Invalid Bot version.")
					return
				}
				bot["version"] = n
			}
			bots = append(bots, bot)
			bot = nil
			field = ""
		}
	})
	if err != nil {
		return nil, err
	}
	if bot != nil || len(bots) == 0 && (!strings.Contains(src, `id="games"`) || strings.Contains(src, "data-botid=")) {
		return nil, bz.Invalid("Could not read your Bot list. Check the account, login and page structure.")
	}
	return bots, nil
}

func SingleBot(bots []bz.Object, id string) (bz.Object, error) {
	var found bz.Object
	for _, b := range bots {
		if b["bot_id"] == id {
			if found != nil {
				return nil, bz.Invalid("Duplicate Bot ID in your account.")
			}
			found = b
		}
	}
	if found == nil {
		return nil, bz.Invalid("Could not identify a unique Bot in your account.")
	}
	return found, nil
}

func CheckListing(bots []bz.Object, live bz.Object) error {
	b, e := SingleBot(bots, live.String("bot_id"))
	if e != nil {
		return e
	}
	for _, k := range []string{"name", "game_id", "version", "open_source", "extension", "simple_io", "persistent"} {
		key := k
		if k == "extension" {
			key = "latest_extension"
		}
		if b[k] != nil && b[k] != live[key] {
			return bz.Invalid("Your Bot list and version details disagree. Check again later.")
		}
	}
	return nil
}

func List(c *bz.Client, accountID, game, name string) (bz.Object, error) {
	path := "/mybots"
	if accountID != "" {
		path = "/account/" + accountID
	}
	html, e := c.Page(path, accountID == "")
	if e != nil {
		return nil, e
	}
	entries, e := Inventory(html)
	if e != nil {
		return nil, e
	}
	gameID := ""
	if game != "" {
		g, e := games.Select(c, game)
		if e != nil {
			return nil, e
		}
		gameID = g.String("game_id")
	}
	filtered := []bz.Object{}
	for _, b := range entries {
		if (gameID == "" || b["game_id"] == gameID) && (name == "" || bz.Key(b.String("name")) == bz.Key(name)) {
			filtered = append(filtered, b)
		}
	}
	return bz.Object{"source": bz.Site + path, "fetched_at": bz.Timestamp(), "bots": filtered}, nil
}

func parseVersions(id string, doc bz.Object) (bz.Object, error) {
	b := doc.Map("bot")
	if doc["success"] != true || b["_id"] != id {
		return nil, bz.Invalid("Bot not found, inaccessible or session expired.")
	}
	if _, ok := b["name"].(string); !ok {
		return nil, bz.Invalid("Invalid Bot name or description format.")
	}
	if v, ok := b["desc"]; ok {
		if _, ok = v.(string); !ok {
			return nil, bz.Invalid("Invalid Bot name or description format.")
		}
	}
	items := b.List("versions")
	if items == nil || b.Map("game") == nil || b.Map("user") == nil {
		return nil, bz.InvalidResponse()
	}
	versions := []bz.Object{}
	seen := map[string]bool{id: true}
	for i, raw := range items {
		v := bz.AsObject(raw)
		vid := v.String("_id")
		if order, ok := v["ver"]; !bz.ValidID(vid) || seen[vid] || ok && order != float64(i) && order != i {
			return nil, bz.Invalid("Invalid version IDs or version order.")
		}
		seen[vid] = true
		updated := v["updated_at"]
		if (updated == nil || updated == "") && i == len(items)-1 {
			updated = b["last_version_update_at"]
		}
		desc, ok := v["desc"]
		if !ok {
			desc = ""
		}
		versions = append(versions, bz.Object{"version": i, "version_id": vid, "description": desc, "disabled": v["disabled"], "extension": v["extension"], "updated_at": updated})
	}
	var open any
	if val, ok := b["opensource"].(bool); ok {
		open = val
	}
	return bz.Object{"bot_id": id, "author_id": b.Map("user")["_id"], "description": b["desc"], "ranked": b["ranked"], "score": b["score"], "deleted": b["deleted"], "rankplaycount": b["rankplaycount"], "realrankplaycount": b["realrankplaycount"], "simple_io": b["simpleio"], "persistent": b["enable_keep_running"], "name": b["name"], "author": b.Map("user")["name"], "game_id": b.Map("game")["_id"], "game": b.Map("game")["name"], "open_source": open, "latest_extension": b["extension"], "versions": versions, "source": bz.Site + "/mybots/detail/" + id, "fetched_at": bz.Timestamp()}, nil
}

func Versions(info bz.Object) []bz.Object { v, _ := info["versions"].([]bz.Object); return v }

func findVersion(info bz.Object, query string) (bz.Object, error) {
	rows := Versions(info)
	if query == "latest" && len(rows) > 0 {
		return rows[len(rows)-1], nil
	}
	for i, v := range rows {
		if query == strconv.Itoa(i) || query == v["version_id"] {
			return v, nil
		}
	}
	return nil, bz.Invalid("Version not found.")
}

func DetailsForBot(c *bz.Client, id string, private bool) (bz.Object, error) {
	if !bz.ValidID(id) {
		return nil, bz.Invalid("A full Bot ID is required.")
	}
	var owner string
	var row bz.Object
	if private {
		src, uid, e := c.Listing("")
		if e != nil {
			return nil, e
		}
		owner = uid
		entries, e := Inventory(src)
		if e != nil {
			return nil, e
		}
		row, e = SingleBot(entries, id)
		if e != nil {
			return nil, e
		}
	}
	data, e := c.Get("/mybots/detail/"+id, private)
	if e != nil {
		return nil, e
	}
	doc, e := bz.ParseObject(data)
	if e != nil {
		return nil, e
	}
	info, e := parseVersions(id, doc)
	if e != nil {
		return nil, e
	}
	if private && (info["author_id"] != owner || info["deleted"] != false || len(Versions(info)) == 0 || info["name"] != row["name"] || info["game_id"] != row["game_id"] || info["open_source"] != row["open_source"] || len(Versions(info))-1 != row["version"]) {
		return nil, bz.Invalid("The listing, owner or version does not match. Export stopped.")
	}
	return info, nil
}

func latest(info bz.Object) (bz.Object, error) {
	v, e := findVersion(info, "latest")
	if e != nil {
		return nil, e
	}
	return info.Without("versions").With(bz.Object{"version": v["version"], "version_id": v["version_id"], "disabled": v["disabled"]}), nil
}

func Public(c *bz.Client, id string, history bool) (bz.Object, error) {
	info, e := DetailsForBot(c, id, false)
	if e != nil {
		return nil, e
	}
	_, scoreOK := info["score"].(float64)
	valid := bz.ValidID(info.String("game_id")) && bz.ValidID(info.String("author_id")) && scoreOK && info["deleted"] == false && len(Versions(info)) > 0
	for _, k := range []string{"ranked", "simple_io", "persistent", "open_source"} {
		if _, ok := info[k].(bool); !ok {
			valid = false
		}
	}
	if !valid {
		return nil, bz.Invalid("The Bot metadata is incomplete or the Bot was deleted. Cannot verify online status.")
	}
	if history {
		items := [][]any{}
		for _, v := range Versions(info) {
			items = append(items, []any{v["version_id"], v["disabled"]})
		}
		info["history"] = items
	}
	return latest(info)
}

func Info(c *bz.Client, id, version string, all bool) (bz.Object, error) {
	info, e := DetailsForBot(c, id, false)
	if e != nil {
		return nil, e
	}
	if !all {
		return latest(info)
	}
	if version != "" {
		v, e := findVersion(info, version)
		if e != nil {
			return nil, e
		}
		info["versions"] = []bz.Object{v}
	}
	return info, nil
}

var sourceFile = regexp.MustCompile(`^([a-f0-9]{24})\.([A-Za-z0-9_+-]{1,16})$`)

func DownloadSource(c *bz.Client, info, item bz.Object, private bool) ([]byte, bz.Object, error) {
	if info["open_source"] != true && !private {
		return nil, nil, bz.Invalid("This Bot's source is private. Use --private for a Bot you own.")
	}
	path := fmt.Sprintf("/mybots/viewsrc/%s/%d?download=true", info.String("bot_id"), item.Int("version"))
	r, e := c.Exchange(bz.Request{Path: path, Private: private})
	if e != nil {
		return nil, nil, e
	}
	_, params, _ := mime.ParseMediaType(r.Header.Get("Content-Disposition"))
	suffix := sourceFile.FindStringSubmatch(params["filename"])
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if len(suffix) == 0 || suffix[1] != item["version_id"] || len(r.Body) == 0 || kind == "text/html" || kind == "application/json" {
		return nil, nil, bz.Invalid("The download does not match the expected version. Check visibility and login status.")
	}
	return r.Body, item.Clone().With(bz.Object{"bytes": len(r.Body), "extension": suffix[2], "sha256": fileio.Digest(r.Body), "source": bz.Site + path}), nil
}

func sourceText(raw []byte) (string, error) {
	if bytes.IndexByte(raw, 0) >= 0 || !utf8.Valid(raw) {
		return "", bz.Invalid("Specify an output path for binary or compressed source. Files are not unpacked automatically.")
	}
	return strings.TrimPrefix(string(raw), "\ufeff"), nil
}

func sourceLines(text string) []string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	if text == "" {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for i := range lines {
		lines[i] += "\n"
	}
	return lines
}

func Source(c *bz.Client, id, old, newer, out string, private bool) (bz.Object, error) {
	if private && out == "" {
		return nil, bz.Invalid("With --private, specify a new local output file to keep private content out of logs.")
	}
	info, e := DetailsForBot(c, id, private)
	if e != nil {
		return nil, e
	}
	v, e := findVersion(info, old)
	if e != nil {
		return nil, e
	}
	data, meta, e := DownloadSource(c, info, v, private)
	if e != nil {
		return nil, e
	}
	if newer == "" {
		meta["bot_id"] = id
		if out == "" {
			meta["code"], e = sourceText(data)
		} else {
			meta["path"], e = fileio.SaveNew(out, data)
		}
		return meta, e
	}
	w, e := findVersion(info, newer)
	if e != nil {
		return nil, e
	}
	data2, meta2, e := DownloadSource(c, info, w, private)
	if e != nil {
		return nil, e
	}
	a, e := sourceText(data)
	if e != nil {
		return nil, e
	}
	b, e := sourceText(data2)
	if e != nil {
		return nil, e
	}
	delta, e := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{A: sourceLines(a), B: sourceLines(b), FromFile: fmt.Sprintf("v%d", v["version"]), ToFile: fmt.Sprintf("v%d", w["version"]), Context: 3})
	if e != nil {
		return nil, e
	}
	delta = strings.TrimSuffix(delta, "\n")
	result := bz.Object{"bot_id": id, "old": meta, "new": meta2, "identical_bytes": bytes.Equal(data, data2)}
	if out != "" {
		result["path"], e = fileio.SaveNew(out, []byte(delta))
	} else {
		runes := []rune(delta)
		result["diff"] = string(runes[:min(len(runes), 30000)])
		result["truncated"] = len(runes) > 30000
	}
	return result, e
}

func Export(c *bz.Client, id, dir string, queries []string, private bool) (bz.Object, error) {
	info, e := DetailsForBot(c, id, private)
	if e != nil {
		return nil, e
	}
	if info["open_source"] != true && !private {
		return nil, bz.Invalid("This Bot's source is private. Use --private for a Bot you own.")
	}
	items := Versions(info)
	if len(queries) != 1 || queries[0] != "all" {
		items = nil
		seen := map[string]bool{}
		for _, q := range queries {
			v, e := findVersion(info, q)
			if e != nil {
				return nil, e
			}
			vid := v.String("version_id")
			if !seen[vid] {
				items = append(items, v)
				seen[vid] = true
			}
		}
	}
	if e = os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	base := filepath.Join(dir, id)
	if e = os.Mkdir(base, 0700); e != nil {
		return nil, e
	}
	files := []bz.Object{}
	for _, v := range items {
		raw, meta, e := DownloadSource(c, info, v, private)
		if e != nil {
			return nil, e
		}
		prefix := filepath.Join(base, fmt.Sprintf("v%d.", v["version"]))
		meta["path"], e = fileio.SaveNew(prefix+meta.String("extension"), raw)
		if e != nil {
			return nil, e
		}
		encoded, e := json.MarshalIndent(meta, "", "  ")
		if e != nil {
			return nil, e
		}
		if _, e = fileio.SaveNew(prefix+"json", encoded); e != nil {
			return nil, e
		}
		files = append(files, meta)
	}
	return bz.Object{"bot_id": id, "files": files}, nil
}
