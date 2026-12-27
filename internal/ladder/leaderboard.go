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
)

const pageSize = 30

var ladderScoreRE = regexp.MustCompile(`^-?\d+(?:\.\d+)?$`)

// parseLadderScore reads a displayed ladder rating. A match's exact game
// scores are parsed separately when comparing a replay to its listing.
func parseLadderScore(text string) (float64, bool) {
	if !ladderScoreRE.MatchString(text) {
		return 0, false
	}
	rating, err := strconv.ParseFloat(text, 64)
	return rating, err == nil
}

var rankLocation = regexp.MustCompile("^(/game/ranklist/[a-f0-9]{24})(?:[?]page=([0-9]{1,7}))?#([a-f0-9]{24})$")

// rankPage extracts a zero-based page number only when the redirect points to the
// requested leaderboard and names the expected Bot in its fragment.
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

// rankPath builds the public leaderboard path, omitting the
// page parameter on the first page.
func rankPath(path string, n int) string {
	if n == 0 {
		return path
	}
	return fmt.Sprintf("%s?page=%d", path, n)
}

// leaders validates the column layout before treating any cell as a Bot field.
func leaders(rows []bz.Row, first int) ([]bz.Object, error) {
	entries := []bz.Object{}
	for _, row := range rows {
		if row.BotID == "" && row.CopyID == "" && !slices.Contains(row.Props, "version") {
			continue
		}
		cells := row.Cells
		if len(cells) < 6 ||
			row.Props[1] != "name" || row.Props[2] != "author" || row.Props[5] != "version" ||
			cells[1] == "" || cells[2] == "" ||
			!bz.ValidID(row.BotID) || !bz.ValidID(row.CopyID) {
			return nil, bz.Invalid("The leaderboard is missing columns or IDs. Stopped to avoid reporting incorrect results.")
		}
		score, ok := parseLadderScore(cells[3])
		if !ok {
			return nil, bz.Invalid("Invalid score on the leaderboard.")
		}
		rank, err := strconv.Atoi(cells[0])
		if err != nil || rank != first+len(entries) {
			return nil, bz.Invalid("Ranks are not consecutive. Check the original leaderboard.")
		}
		version, err := strconv.Atoi(cells[5])
		if err != nil {
			return nil, bz.Invalid("Invalid version on the leaderboard.")
		}
		entries = append(entries, bz.Object{
			"rank":        rank,
			"name":        cells[1],
			"author":      cells[2],
			"score":       score,
			"version":     version,
			"author_id":   row.AuthorID,
			"description": cells[4],
			"extension":   row.Extension,
			"open_source": row.Open,
			"bot_id":      row.BotID,
			"copy_id":     row.CopyID,
		})
	}
	return entries, nil
}

// Board reads the inclusive rank range and stops at the last available page.
func Board(c *bz.Client, game string, start, end int) (bz.Object, error) {
	limit := end - start + 1
	selected, err := games.Select(c, game)
	if err != nil {
		return nil, err
	}
	path := "/game/ranklist/" + selected.String("game_id")
	bots := []bz.Object{}
	sources := []string{}
	seen := map[string]bool{}
	for page := (start - 1) / pageSize; len(bots) < limit; page++ {
		pagePath := rankPath(path, page)
		html, err := c.Public(pagePath)
		if err != nil {
			return nil, err
		}
		rows, err := leaders(bz.Tables(html), 1+pageSize*page)
		if err != nil {
			return nil, err
		}
		sources = append(sources, bz.Site+pagePath)
		for _, bot := range rows {
			botID := bot.String("bot_id")
			if seen[botID] {
				return nil, bz.Invalid("Ranks changed between pages. Try again later.")
			}
			seen[botID] = true
			if bot.Int("rank") >= start && len(bots) < limit {
				bots = append(bots, bot)
			}
		}
		if len(rows) < pageSize {
			break
		}
	}
	if len(bots) == 0 {
		return nil, bz.Invalid("No rankings in this range. Check the board, range or page structure.")
	}
	return selected.With(bz.Object{
		"source":     sources[0],
		"pages":      sources,
		"start":      start,
		"end":        end,
		"requested":  limit,
		"returned":   len(bots),
		"fetched_at": bz.Timestamp(),
		"bots":       bots,
	}), nil
}

// Status checks which version is ranked against the Bot's version history.
func Status(c *bz.Client, botID string) (bz.Object, error) {
	info, history, err := query.PublicWithHistory(c, botID)
	if err != nil {
		return nil, err
	}
	info.With(bz.Object{
		"rank":              nil,
		"ranked_version":    nil,
		"ranked_version_id": nil,
		"rank_source":       nil,
	})
	if info["ranked"] == true {
		path := "/game/ranklist/" + info.String("game_id")
		rankURL := path + "/" + botID
		first := 1
		// The Bot-specific URL may redirect to a page and an anchor for this Bot.
		response, err := c.Exchange(bz.Request{Path: rankURL})
		if err != nil {
			page, ok := rankPage(path, botID, response.Header.Get("Location"))
			if !ok {
				return nil, err
			}
			first += page * pageSize
			rankURL = rankPath(path, page)
			response, err = c.Exchange(bz.Request{Path: rankURL})
			if err != nil {
				return nil, err
			}
		}
		html, err := bz.DecodePage(response.Body, false)
		if err != nil {
			return nil, err
		}
		entries, err := leaders(bz.Tables(html), first)
		if err != nil {
			return nil, err
		}
		row, err := query.SingleBot(entries, botID)
		if err != nil || row["author_id"] != info["author_id"] {
			return nil, bz.Invalid("Leaderboard pages changed or the owner does not match. Query again later.")
		}
		// The copy button carries the ranked version ID, not the Bot ID.
		version := row.Int("version")
		if version < 0 || version >= len(history) || history[version].ID != row["copy_id"] {
			return nil, bz.Invalid("The version IDs in the leaderboard and version history conflict. Query again.")
		}
		info.With(bz.Object{
			"rank":              row["rank"],
			"score":             row["score"],
			"ranked_version":    version,
			"ranked_version_id": row["copy_id"],
			"rank_source":       bz.Site + rankURL,
		})
	}
	return info.With(bz.Object{
		"latest_on_ladder": info["ranked"] == true && info["ranked_version_id"] == info["version_id"],
		"fetched_at":       bz.Timestamp(),
	}), nil
}
