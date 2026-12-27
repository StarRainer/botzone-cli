package botzone

import (
	"golang.org/x/text/cases"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var boundsRE = regexp.MustCompile(`^(\d+)(?:\s*-\s*(\d+))?$`)

func (c *Client) catalog() ([]Object, error) {
	src, e := c.public("/games")
	if e != nil {
		return nil, e
	}
	games := []Object{}
	for _, r := range tables(src) {
		if r.gameID == "" || len(r.props) == 0 || r.props[0] != "name" {
			continue
		}
		name, label, _ := strings.Cut(r.cells[0], "(")
		game := Object{"game": strings.TrimSpace(name), "label": strings.TrimSpace(strings.TrimRight(label, ")")), "game_id": r.gameID}
		if m := boundsRE.FindStringSubmatch(r.prop("numberOfPlayers")); len(m) > 0 {
			lo, _ := strconv.Atoi(m[1])
			hi := lo
			if m[2] != "" {
				hi, _ = strconv.Atoi(m[2])
			}
			game["min_players"] = lo
			game["max_players"] = hi
		}
		games = append(games, game)
	}
	if len(games) == 0 {
		return nil, Invalid("Could not find the game catalog. Check site availability and page structure.")
	}
	return games, nil
}
func resolve(games []Object, query string) (Object, error) {
	term := key(query)
	if term == "" {
		return nil, Invalid("Specify a game name.")
	}
	var matches, partial []Object
	for _, g := range games {
		n, l := key(g.String("game")), key(g.String("label"))
		if term == n || term == l || term == g["game_id"] {
			matches = append(matches, g)
		} else if strings.Contains(n, term) || strings.Contains(l, term) {
			partial = append(partial, g)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) == 0 {
		matches = partial
	}
	if len(matches) == 0 {
		return nil, Invalid("No matching game. Check the full Chinese or English name or game ID.")
	}
	var choices []string
	for _, g := range matches {
		choices = append(choices, g.String("game")+" ("+g.String("label")+")")
	}
	return nil, Invalid("Enter the full game name. Possible matches include " + strings.Join(choices, ", "))
}
func (c *Client) selectGame(query string) (Object, error) {
	games, e := c.catalog()
	if e != nil {
		return nil, e
	}
	return resolve(games, query)
}
func (c *Client) Game(action, query string) (Object, error) {
	games, e := c.catalog()
	if e != nil {
		return nil, e
	}
	if action == "list" {
		return Object{"games": games, "source": Site + "/games"}, nil
	}
	game, e := resolve(games, query)
	if e != nil {
		return nil, e
	}
	if action == "judge" {
		if _, e = c.Identity(); e != nil {
			return nil, e
		}
		path := "/game/viewsrc/?game=" + game.String("game_id") + "&typ=judge"
		data, e := c.get(path, true)
		if e != nil {
			return nil, e
		}
		doc, e := ParseObject(data)
		if e != nil {
			return nil, Invalid("Could not read the judge source response.")
		}
		if doc["success"] != true {
			return nil, Invalid("Judge source unavailable. Check your login, game and access permissions.")
		}
		if doc["binary"] != nil && doc["binary"] != false && doc["binary"] != float64(0) || strings.TrimSpace(doc.String("message")) == "" {
			return nil, Invalid("No text version of the judge source is available.")
		}
		return game.With(Object{"source": Site + path, "code": doc["message"]}), nil
	}
	return c.details(game, action == "rules")
}

type article struct {
	games  map[string]bool
	titles map[string]string
	text   string
	prose  []string
}

var heightRE = regexp.MustCompile(`min-height\s*:\s*400px\b`)
var wikiLink = regexp.MustCompile(`^(?:https?:)?//wiki\.botzone\.org\.cn/index\.php\?`)
var articleSpace = regexp.MustCompile(`[ \r\n]+`)

func readArticle(src string, wiki bool) (article, error) {
	ar := article{games: map[string]bool{}, titles: map[string]string{}}
	var depth, skip int
	var skipTag, link string
	var pre, content, heading bool
	var line strings.Builder
	var lines []string
	flush := func() {
		s := line.String()
		line.Reset()
		if pre {
			s = strings.ReplaceAll(s, "\r\n", "\n")
		} else {
			s = strings.TrimSpace(articleSpace.ReplaceAllString(s, " "))
		}
		if s != "" && (pre || content) {
			lines = append(lines, s)
		}
		content = false
	}
	err := tokens(src, func(tag string, a attrs, s string) {
		if skip > 0 {
			if tag == skipTag {
				skip++
			} else if tag == "/"+skipTag {
				skip--
			}
			return
		}
		if tag == "script" || tag == "style" || tag == "noscript" || tag == "iframe" || tag == "div" && a["id"] == "toc" || tag == "span" && a.class("mw-editsection") {
			skipTag = tag
			skip = 1
			return
		}
		name := strings.TrimPrefix(tag, "/")
		isHeading := len(name) == 2 && name[0] == 'h' && name[1] >= '1' && name[1] <= '6'
		if !wiki {
			if tag == "a" {
				if g := idAt(a["href"], "/game/ranklist/"); g != "" {
					ar.games[g] = true
				}
			}
			if tag == "div" && (depth != 0 || heightRE.MatchString(a["style"])) {
				depth++
			}
			if depth == 0 {
				return
			}
			if tag == "/div" {
				depth--
			}
			if isHeading {
				heading = tag == name
			}
			if tag == "a" {
				link = "other"
				if href := a["href"]; wikiLink.MatchString(href) {
					link = "wiki"
					if u, e := url.Parse(href); e == nil {
						if titles := u.Query()["title"]; len(titles) == 1 && strings.TrimSpace(titles[0]) != "" {
							ar.titles[cases.Fold().String(titles[0])] = titles[0]
						}
					}
				}
			} else if tag == "/a" {
				link = ""
			}
		}
		switch tag {
		case "":
			line.WriteString(s)
			if link != "wiki" && strings.TrimSpace(s) != "" {
				content = true
			}
			if !wiki && link == "" && !heading {
				ar.prose = append(ar.prose, strings.Split(s, "\n")...)
			}
		case "pre":
			flush()
			pre = true
		case "/pre":
			flush()
			pre = false
		case "br":
			if pre {
				line.WriteByte('\n')
			} else {
				flush()
			}
		case "th", "td":
			line.WriteByte('\t')
		default:
			if !pre && (isHeading || name == "p" || name == "li" || name == "tr" || name == "blockquote") {
				flush()
			}
		}
	})
	if err != nil || depth != 0 || skip != 0 || pre {
		return ar, Invalid("Game information is incomplete. Check the original page.")
	}
	flush()
	ar.text = strings.Join(lines, "\n")
	return ar, nil
}

var pointer = regexp.MustCompile(`(?i)^(?:游戏)?(?:规则|说明|资料|样例)?(?:请)?(?:前往|参见|另见|详见|参考|查看|点击|见|访问)(?:Botzone|维基|Wiki|页面|规则|查看|链接|这里|下方|词条|详情|说明|资料)*$`)
var boilerplate = regexp.MustCompile(`^(?:Botzone.*游戏|提示[：:]该游戏支持.*对战|(?:游戏)?规则(?:与样例程序)?)$`)

func (ar article) hasRules(game Object) bool {
	for _, line := range ar.prose {
		s := strings.Trim(strings.Join(strings.Fields(line), ""), "：:。.,，")
		if s != "" && key(s) != key(game.String("game")) && key(s) != key(game.String("label")) && !pointer.MatchString(s) && !boilerplate.MatchString(s) {
			return true
		}
	}
	return false
}
func (c *Client) details(game Object, rules bool) (Object, error) {
	path := "/game/" + strings.ReplaceAll(url.QueryEscape(game.String("game")), "+", "%20")
	html, e := c.public(path)
	if e != nil {
		return nil, e
	}
	ar, e := readArticle(html, false)
	if e != nil {
		return nil, e
	}
	if len(ar.games) != 1 || !ar.games[game.String("game_id")] {
		return nil, Invalid("The game details do not match the catalog. Check the game.")
	}
	result := game.Clone().With(Object{"source": Site + path, "wiki": nil})
	var names []string
	for _, suffix := range []string{"", "/zh-cn", "/zh-hans", "/zh", "/zh-tw", "/zh-hant", "/en"} {
		for _, name := range []string{game.String("game"), game.String("label")} {
			if name != "" {
				names = append(names, cases.Fold().String(name)+suffix)
			}
		}
	}
	reason := "No verifiable rules are available for this game"
	for _, name := range names {
		title := ar.titles[name]
		if title == "" {
			continue
		}
		prop := "displaytitle"
		if rules {
			prop = "text"
		}
		params := url.Values{"action": {"parse"}, "format": {"json"}, "page": {title}, "prop": {prop}, "redirects": {"1"}}
		r, e := c.exchange(request{origin: Wiki, path: "/api.php?" + params.Encode()})
		if ErrorCode(e) == "RATE_LIMITED" {
			return nil, e
		}
		doc, _ := ParseObject(r.Body)
		page := doc.Map("parse")
		final := page.String("title")
		body, parseErr := readArticle(page.Map("text").String("*"), true)
		if e == nil && slices.Contains(names, cases.Fold().String(final)) && (!rules || parseErr == nil && strings.TrimSpace(body.text) != "") {
			result["wiki"] = Wiki + "/index.php?title=" + url.QueryEscape(final)
			if rules {
				result["text"] = body.text
				result["source"] = result["wiki"]
			}
			return result, nil
		}
		result["warning"] = "Could not verify the wiki entry. Refer to the game details page."
		reason = "Could not verify the wiki entry or rules"
		break
	}
	if rules {
		if strings.Contains(ar.text, "ENOENT") || !ar.hasRules(game) {
			return nil, Invalid(reason + ". See " + Site + path)
		}
		result["text"] = ar.text
	}
	return result, nil
}
