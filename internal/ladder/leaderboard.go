package ladder

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/StarRainer/botzone-cli/internal/bot/query"
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	games "github.com/StarRainer/botzone-cli/internal/game"
	matchdata "github.com/StarRainer/botzone-cli/internal/matches"
)

const pageSize = 30

var rankLocation = regexp.MustCompile("^(/game/ranklist/[a-f0-9]{24})(?:[?]page=([0-9]{1,7}))?#([a-f0-9]{24})$")

func rankPage(path, id, location string) (int, bool) {
	m := rankLocation.FindStringSubmatch(strings.TrimPrefix(location, bz.Site))
	if m == nil || m[1] != path || m[3] != id {
		return 0, false
	}
	if m[2] == "" {
		return 0, true
	}
	n, err := strconv.Atoi(m[2])
	return n, err == nil
}

func rankPath(path string, n int) string {
	if n == 0 {
		return path
	}
	return fmt.Sprintf("%s?page=%d", path, n)
}

func leaders(rows []bz.Row, first int) ([]bz.Object, error) {
	entries := []bz.Object{}
	for _, r := range rows {
		if r.BotID == "" && r.CopyID == "" && !slices.Contains(r.Props, "version") {
			continue
		}
		v := r.Cells
		if len(v) < 6 || r.Props[1] != "name" || r.Props[2] != "author" || r.Props[5] != "version" || v[1] == "" || v[2] == "" || !bz.ValidID(r.BotID) || !bz.ValidID(r.CopyID) || matchdata.ParseScore(v[3]) == nil {
			return nil, bz.Invalid("The leaderboard is missing columns or IDs. Stopped to avoid reporting incorrect results.")
		}
		rank, e := strconv.Atoi(v[0])
		if e != nil || rank != first+len(entries) {
			return nil, bz.Invalid("Ranks are not consecutive. Check the original leaderboard.")
		}
		version, e := strconv.Atoi(v[5])
		if e != nil {
			return nil, bz.Invalid("Invalid version on the leaderboard.")
		}
		entries = append(entries, bz.Object{"rank": rank, "name": v[1], "author": v[2], "score": matchdata.ParseScore(v[3]), "version": version, "author_id": r.AuthorID, "description": v[4], "extension": r.Extension, "open_source": r.Open, "bot_id": r.BotID, "copy_id": r.CopyID})
	}
	return entries, nil
}

func Board(c *bz.Client, game string, start, end int) (bz.Object, error) {
	limit := end - start + 1
	selected, e := games.Select(c, game)
	if e != nil {
		return nil, e
	}
	path := "/game/ranklist/" + selected.String("game_id")
	bots := []bz.Object{}
	sources := []string{}
	seen := map[string]bool{}
	for n := (start - 1) / pageSize; len(bots) < limit; n++ {
		u := rankPath(path, n)
		src, e := c.Public(u)
		if e != nil {
			return nil, e
		}
		rows, e := leaders(bz.Tables(src), 1+pageSize*n)
		if e != nil {
			return nil, e
		}
		sources = append(sources, bz.Site+u)
		for _, b := range rows {
			id := b.String("bot_id")
			if seen[id] {
				return nil, bz.Invalid("Ranks changed between pages. Try again later.")
			}
			seen[id] = true
			if b.Int("rank") >= start && len(bots) < limit {
				bots = append(bots, b)
			}
		}
		if len(rows) < pageSize {
			break
		}
	}
	if len(bots) == 0 {
		return nil, bz.Invalid("No rankings in this range. Check the board, range or page structure.")
	}
	return selected.With(bz.Object{"source": sources[0], "pages": sources, "start": start, "end": end, "requested": limit, "returned": len(bots), "fetched_at": bz.Timestamp(), "bots": bots}), nil
}

func Status(c *bz.Client, id string) (bz.Object, error) {
	info, e := query.Public(c, id, true)
	if e != nil {
		return nil, e
	}
	history := info["history"].([][]any)
	delete(info, "history")
	info.With(bz.Object{"rank": nil, "ranked_version": nil, "ranked_version_id": nil, "rank_source": nil})
	if info["ranked"] == true {
		path := "/game/ranklist/" + info.String("game_id")
		u := path + "/" + id
		first := 1
		resp, e := c.Exchange(bz.Request{Path: u})
		if e != nil {
			n, ok := rankPage(path, id, resp.Header.Get("Location"))
			if !ok {
				return nil, e
			}
			first += n * pageSize
			u = rankPath(path, n)
			resp, e = c.Exchange(bz.Request{Path: u})
			if e != nil {
				return nil, e
			}
		}
		src, e := bz.DecodePage(resp.Body, false)
		if e != nil {
			return nil, e
		}
		entries, e := leaders(bz.Tables(src), first)
		if e != nil {
			return nil, e
		}
		row, e := query.SingleBot(entries, id)
		if e != nil || row["author_id"] != info["author_id"] {
			return nil, bz.Invalid("Leaderboard pages changed or the owner does not match. Query again later.")
		}
		version := row.Int("version")
		if version < 0 || version >= len(history) || history[version][0] != row["copy_id"] {
			return nil, bz.Invalid("The version IDs in the leaderboard and version history conflict. Query again.")
		}
		info.With(bz.Object{"rank": row["rank"], "score": row["score"], "ranked_version": version, "ranked_version_id": row["copy_id"], "rank_source": bz.Site + u})
	}
	return info.With(bz.Object{"latest_on_ladder": info["ranked"] == true && info["ranked_version_id"] == info["version_id"], "fetched_at": bz.Timestamp()}), nil
}
