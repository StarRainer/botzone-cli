// Package game resolves the Botzone catalog and reads game details, rules and judge source.
package game

import (
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/cases"

	"github.com/StarRainer/botzone-cli/internal/auth"
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
)

var playerCountRE = regexp.MustCompile(`^(\d+)(?:\s*-\s*(\d+))?$`)

// catalog reads public game names, IDs and available player counts from Botzone.
func catalog(client *bz.Client) ([]bz.Object, error) {
	src, err := client.Public("/games")
	if err != nil {
		return nil, err
	}
	games := []bz.Object{}
	for _, row := range bz.Tables(src) {
		if row.GameID == "" || len(row.Props) == 0 || row.Props[0] != "name" {
			continue
		}
		name, label, _ := strings.Cut(row.Cells[0], "(")
		game := bz.Object{
			"game":    strings.TrimSpace(name),
			"label":   strings.TrimSpace(strings.TrimRight(label, ")")),
			"game_id": row.GameID,
		}
		if bounds := playerCountRE.FindStringSubmatch(row.Prop("numberOfPlayers")); len(bounds) > 0 {
			minimum, _ := strconv.Atoi(bounds[1])
			maximum := minimum
			if bounds[2] != "" {
				maximum, _ = strconv.Atoi(bounds[2])
			}
			game["min_players"] = minimum
			game["max_players"] = maximum
		}
		games = append(games, game)
	}
	if len(games) == 0 {
		return nil, bz.Invalid("Could not find the game catalog. Check site availability and page structure.")
	}
	return games, nil
}

// resolve requires one exact match. Partial matches are suggestions only,
// even when just one game contains the query.
func resolve(games []bz.Object, query string) (bz.Object, error) {
	term := bz.Key(query)
	if term == "" {
		return nil, bz.Invalid("Specify a game name.")
	}
	var matches, partial []bz.Object
	for _, game := range games {
		name, label := bz.Key(game.String("game")), bz.Key(game.String("label"))
		if term == name || term == label || term == game["game_id"] {
			matches = append(matches, game)
		} else if strings.Contains(name, term) || strings.Contains(label, term) {
			partial = append(partial, game)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) == 0 {
		matches = partial
	}
	if len(matches) == 0 {
		return nil, bz.Invalid("No matching game. Check the full Chinese or English name or game ID.")
	}
	var choices []string
	for _, game := range matches {
		choices = append(choices, game.String("game")+" ("+game.String("label")+")")
	}
	return nil, bz.Invalid("Enter the full game name. Possible matches include " + strings.Join(choices, ", "))
}

// Select resolves a catalog name, localized label or game ID.
func Select(client *bz.Client, query string) (bz.Object, error) {
	games, err := catalog(client)
	if err != nil {
		return nil, err
	}
	return resolve(games, query)
}

// Query lists the catalog or retrieves details, rules or judge source for one game.
func Query(client *bz.Client, action, query string) (bz.Object, error) {
	games, err := catalog(client)
	if err != nil {
		return nil, err
	}
	if action == "list" {
		return bz.Object{"games": games, "source": bz.Site + "/games"}, nil
	}
	game, err := resolve(games, query)
	if err != nil {
		return nil, err
	}
	if action == "judge" {
		return judgeSource(client, game)
	}
	return details(client, game, action == "rules")
}

// judgeSource verifies the session before reading the program that evaluates
// moves. Botzone requires authentication even when the game page is public.
func judgeSource(client *bz.Client, game bz.Object) (bz.Object, error) {
	if _, err := auth.Identity(client); err != nil {
		return nil, err
	}
	path := "/game/viewsrc/?game=" + game.String("game_id") + "&typ=judge"
	data, err := client.Get(path, true)
	if err != nil {
		return nil, err
	}
	doc, err := bz.ParseObject(data)
	if err != nil {
		return nil, bz.Invalid("Could not read the judge source response.")
	}
	if doc["success"] != true {
		return nil, bz.Invalid("Judge source unavailable. Check your login, game and access permissions.")
	}
	binary := doc["binary"]
	hasBinarySource := binary != nil && binary != false && binary != float64(0)
	if hasBinarySource || strings.TrimSpace(doc.String("message")) == "" {
		return nil, bz.Invalid("No text version of the judge source is available.")
	}
	return game.With(bz.Object{"source": bz.Site + path, "code": doc["message"]}), nil
}

// details verifies the game page and chooses rules from the wiki or the page itself.
func details(client *bz.Client, game bz.Object, rules bool) (bz.Object, error) {
	path := "/game/" + strings.ReplaceAll(url.QueryEscape(game.String("game")), "+", "%20")
	html, err := client.Public(path)
	if err != nil {
		return nil, err
	}
	article, err := readArticle(html, false)
	if err != nil {
		return nil, err
	}
	if len(article.games) != 1 || !article.games[game.String("game_id")] {
		return nil, bz.Invalid("The game details do not match the catalog. Check the game.")
	}
	result := game.Clone().With(bz.Object{"source": bz.Site + path, "wiki": nil})
	// Try only the first matching link on the verified details page. An
	// unverified wiki response falls back to that page's own rules.
	names := wikiTitles(game)
	reason := "No verifiable rules are available for this game"
	for _, name := range names {
		title := article.titles[name]
		if title == "" {
			continue
		}
		wikiURL, text, err := readWiki(client, title, names, rules)
		if bz.ErrorCode(err) == "RATE_LIMITED" {
			return nil, err
		}
		if err != nil {
			result["warning"] = "Could not verify the wiki entry. Refer to the game details page."
			reason = "Could not verify the wiki entry or rules"
			break
		}
		result["wiki"] = wikiURL
		if rules {
			result["text"] = text
			result["source"] = wikiURL
		}
		return result, nil
	}
	if rules {
		if strings.Contains(article.text, "ENOENT") || !article.hasRules(game) {
			return nil, bz.Invalid(reason + ". See " + bz.Site + path)
		}
		result["text"] = article.text
	}
	return result, nil
}

// wikiTitles orders acceptable titles by locale preference, starting with
// the catalog name and label without a language suffix.
func wikiTitles(game bz.Object) []string {
	var names []string
	for _, suffix := range []string{"", "/zh-cn", "/zh-hans", "/zh", "/zh-tw", "/zh-hant", "/en"} {
		for _, name := range []string{game.String("game"), game.String("label")} {
			if name != "" {
				names = append(names, cases.Fold().String(name)+suffix)
			}
		}
	}
	return names
}

// readWiki checks the final title after redirects before returning a link or rules.
func readWiki(client *bz.Client, title string, allowedTitles []string, rules bool) (string, string, error) {
	property := "displaytitle"
	if rules {
		property = "text"
	}
	params := url.Values{
		"action":    {"parse"},
		"format":    {"json"},
		"page":      {title},
		"prop":      {property},
		"redirects": {"1"},
	}
	resp, err := client.Exchange(bz.Request{Origin: bz.Wiki, Path: "/api.php?" + params.Encode()})
	if err != nil {
		return "", "", err
	}
	doc, err := bz.ParseObject(resp.Body)
	if err != nil {
		return "", "", err
	}
	// The wiki API follows redirects internally. Verify the resolved title
	// before attributing any rules to the selected game.
	page := doc.Map("parse")
	finalTitle := page.String("title")
	if !slices.Contains(allowedTitles, cases.Fold().String(finalTitle)) {
		return "", "", bz.InvalidResponse()
	}
	wikiURL := bz.Wiki + "/index.php?title=" + url.QueryEscape(finalTitle)
	if !rules {
		return wikiURL, "", nil
	}
	body, err := readArticle(page.Map("text").String("*"), true)
	if err != nil || strings.TrimSpace(body.text) == "" {
		return "", "", bz.InvalidResponse()
	}
	return wikiURL, body.text, nil
}
