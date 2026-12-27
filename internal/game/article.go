package game

import (
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/text/cases"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
)

type article struct {
	games  map[string]bool
	titles map[string]string
	text   string
	prose  []string
}

var heightRE = regexp.MustCompile(`min-height\s*:\s*400px\b`)

var wikiLink = regexp.MustCompile(`^(?:https?:)?//wiki\.botzone\.org\.cn/index\.php\?`)

var articleSpace = regexp.MustCompile(`[ \r\n]+`)

// skipElement excludes scripts, embedded pages and wiki controls from rules text.
func skipElement(tag string, attrs bz.Attrs) bool {
	switch tag {
	case "script", "style", "noscript", "iframe":
		return true
	case "div":
		return attrs["id"] == "toc"
	case "span":
		return attrs.Class("mw-editsection")
	}
	return false
}

// addWikiTitle indexes a link by its single nonempty title, ignoring case.
func (page *article) addWikiTitle(href string) {
	link, err := url.Parse(href)
	if err != nil {
		return
	}
	titles := link.Query()["title"]
	if len(titles) == 1 && strings.TrimSpace(titles[0]) != "" {
		page.titles[cases.Fold().String(titles[0])] = titles[0]
	}
}

// articleText formats prose and preformatted examples independently of page
// navigation, game identification and the choice of a wiki source.
type articleText struct {
	line       strings.Builder
	lines      []string
	inPre      bool
	hasContent bool
}

// flush keeps indentation in examples and drops lines containing only wiki
// navigation. A wiki link embedded in a sentence remains part of that sentence.
func (w *articleText) flush() {
	text := w.line.String()
	w.line.Reset()
	if w.inPre {
		text = strings.ReplaceAll(text, "\r\n", "\n")
	} else {
		text = strings.TrimSpace(articleSpace.ReplaceAllString(text, " "))
	}
	if text != "" && (w.inPre || w.hasContent) {
		w.lines = append(w.lines, text)
	}
	w.hasContent = false
}

// writeToken preserves line breaks inside examples and separates paragraphs,
// lists and table rows in the plain-text output.
func (w *articleText) writeToken(tag, text string, wikiLink, heading bool) {
	switch tag {
	case "":
		w.line.WriteString(text)
		if !wikiLink && strings.TrimSpace(text) != "" {
			w.hasContent = true
		}
	case "pre", "/pre":
		w.flush()
		w.inPre = tag == "pre"
	case "br":
		if w.inPre {
			w.line.WriteByte('\n')
		} else {
			w.flush()
		}
	case "th", "td":
		w.line.WriteByte('\t')
	default:
		name := strings.TrimPrefix(tag, "/")
		if !w.inPre && (heading || name == "p" || name == "li" || name == "tr" || name == "blockquote") {
			w.flush()
		}
	}
}

// readArticle extracts display text and the evidence needed to identify its
// game. The wiki API already supplies an article fragment. Botzone's details
// page also includes navigation outside the main content div.
func readArticle(src string, wiki bool) (article, error) {
	page := article{games: map[string]bool{}, titles: map[string]string{}}
	var contentDepth, skipDepth int
	var skipTag, linkKind string
	var inHeading bool
	var output articleText

	err := bz.Tokens(src, func(tag string, attrs bz.Attrs, text string) {
		if skipDepth > 0 {
			if tag == skipTag {
				skipDepth++
			} else if tag == "/"+skipTag {
				skipDepth--
			}
			return
		}
		if skipElement(tag, attrs) {
			skipTag = tag
			skipDepth = 1
			return
		}
		name := strings.TrimPrefix(tag, "/")
		isHeading := len(name) == 2 && name[0] == 'h' && name[1] >= '1' && name[1] <= '6'
		if !wiki {
			// The ranking link identifies the game and can precede its rules.
			if tag == "a" {
				if gameID := bz.IDAt(attrs["href"], "/game/ranklist/"); gameID != "" {
					page.games[gameID] = true
				}
			}
			if tag == "div" && (contentDepth != 0 || heightRE.MatchString(attrs["style"])) {
				contentDepth++
			}
			if contentDepth == 0 {
				return
			}
			if tag == "/div" {
				contentDepth--
			}
			if isHeading {
				inHeading = tag == name
			}
			switch tag {
			case "a":
				linkKind = "other"
				if href := attrs["href"]; wikiLink.MatchString(href) {
					linkKind = "wiki"
					page.addWikiTitle(href)
				}
			case "/a":
				linkKind = ""
			}
		}

		output.writeToken(tag, text, linkKind == "wiki", isHeading)
		if tag == "" && !wiki && linkKind == "" && !inHeading {
			page.prose = append(page.prose, strings.Split(text, "\n")...)
		}
	})
	if err != nil || contentDepth != 0 || skipDepth != 0 || output.inPre {
		return page, bz.Invalid("Game information is incomplete. Check the original page.")
	}
	output.flush()
	page.text = strings.Join(output.lines, "\n")
	return page, nil
}

var wikiPointer = regexp.MustCompile(
	`(?i)^(?:游戏)?(?:规则|说明|资料|样例)?(?:请)?` +
		`(?:前往|参见|另见|详见|参考|查看|点击|见|访问)` +
		`(?:Botzone|维基|Wiki|页面|规则|查看|链接|这里|下方|词条|详情|说明|资料)*$`,
)

var boilerplate = regexp.MustCompile(`^(?:Botzone.*游戏|提示[：:]该游戏支持.*对战|(?:游戏)?规则(?:与样例程序)?)$`)

// hasRules requires prose beyond the game title, boilerplate or a wiki pointer.
func (page article) hasRules(game bz.Object) bool {
	name := bz.Key(game.String("game"))
	label := bz.Key(game.String("label"))
	for _, line := range page.prose {
		text := strings.Trim(strings.Join(strings.Fields(line), ""), "：:。.,，")
		key := bz.Key(text)
		if text == "" || key == name || key == label {
			continue
		}
		if !wikiPointer.MatchString(text) && !boilerplate.MatchString(text) {
			return true
		}
	}
	return false
}
