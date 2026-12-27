package botzone

import (
	"fmt"
	"slices"
	"strconv"
)

const pageSize = 30

func leaders(rows []row, first int) ([]Object, error) {
	entries := []Object{}
	for _, r := range rows {
		if r.botID == "" && r.copyID == "" && !slices.Contains(r.props, "version") {
			continue
		}
		v := r.cells
		if len(v) < 6 || r.props[1] != "name" || r.props[2] != "author" || r.props[5] != "version" || v[1] == "" || v[2] == "" || !ValidID(r.botID) || !ValidID(r.copyID) || parseScore(v[3]) == nil {
			return nil, Invalid("The leaderboard is missing columns or IDs. Stopped to avoid reporting incorrect results.")
		}
		rank, e := strconv.Atoi(v[0])
		if e != nil || rank != first+len(entries) {
			return nil, Invalid("Ranks are not consecutive. Check the original leaderboard.")
		}
		version, e := strconv.Atoi(v[5])
		if e != nil {
			return nil, Invalid("Invalid version on the leaderboard.")
		}
		entries = append(entries, Object{"rank": rank, "name": v[1], "author": v[2], "score": parseScore(v[3]), "version": version, "author_id": r.authorID, "description": v[4], "extension": r.extension, "open_source": r.open, "bot_id": r.botID, "copy_id": r.copyID})
	}
	return entries, nil
}
func (c *Client) Board(game string, start, end int) (Object, error) {
	limit := end - start + 1
	selected, e := c.selectGame(game)
	if e != nil {
		return nil, e
	}
	path := "/game/ranklist/" + selected.String("game_id")
	bots := []Object{}
	sources := []string{}
	seen := map[string]bool{}
	for n := (start - 1) / pageSize; len(bots) < limit; n++ {
		u := path
		if n != 0 {
			u += fmt.Sprintf("?page=%d", n)
		}
		src, e := c.public(u)
		if e != nil {
			return nil, e
		}
		rows, e := leaders(tables(src), 1+pageSize*n)
		if e != nil {
			return nil, e
		}
		sources = append(sources, Site+u)
		for _, b := range rows {
			id := b.String("bot_id")
			if seen[id] {
				return nil, Invalid("Ranks changed between pages. Try again later.")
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
		return nil, Invalid("No rankings in this range. Check the board, range or page structure.")
	}
	return selected.With(Object{"source": sources[0], "pages": sources, "start": start, "end": end, "requested": limit, "returned": len(bots), "fetched_at": Timestamp(), "bots": bots}), nil
}
func (c *Client) LadderStatus(id string) (Object, error) {
	info, e := c.publicBot(id, true)
	if e != nil {
		return nil, e
	}
	history := info["history"].([][]any)
	delete(info, "history")
	info.With(Object{"rank": nil, "ranked_version": nil, "ranked_version_id": nil, "rank_source": nil})
	if info["ranked"] == true {
		path := "/game/ranklist/" + info.String("game_id")
		u := path + "/" + id
		first := 1
		src, e := c.public(u)
		if ErrorCode(e) == "RANKING_PAGE" {
			n := Report(e).Int("page")
			first += n * pageSize
			u = fmt.Sprintf("%s?page=%d", path, n)
			src, e = c.public(u)
		}
		if e != nil {
			return nil, e
		}
		entries, e := leaders(tables(src), first)
		if e != nil {
			return nil, e
		}
		row, e := singleBot(entries, id)
		if e != nil || row["author_id"] != info["author_id"] {
			return nil, Invalid("Leaderboard pages changed or the owner does not match. Query again later.")
		}
		version := row.Int("version")
		if version < 0 || version >= len(history) || history[version][0] != row["copy_id"] {
			return nil, Invalid("The version IDs in the leaderboard and version history conflict. Query again.")
		}
		info.With(Object{"rank": row["rank"], "score": row["score"], "ranked_version": version, "ranked_version_id": row["copy_id"], "rank_source": Site + u})
	}
	return info.With(Object{"latest_on_ladder": info["ranked"] == true && info["ranked_version_id"] == info["version_id"], "fetched_at": Timestamp()}), nil
}
