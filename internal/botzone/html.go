package botzone

import (
	"io"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

type Attrs map[string]string

func (a Attrs) Has(key string) bool {
	_, ok := a[key]
	return ok
}

func (a Attrs) Class(s string) bool { return slices.Contains(strings.Fields(a["class"]), s) }

// Tokens keeps fragments and incomplete tags observable, including tables
// without an enclosing document. No scripts or event attributes are executed.
func Tokens(src string, visit func(tag string, attrs Attrs, text string)) error {
	tokenizer := html.NewTokenizer(strings.NewReader(src))
	for {
		kind := tokenizer.Next()
		switch kind {
		case html.ErrorToken:
			if tokenizer.Err() == io.EOF {
				return nil
			}
			return InvalidResponse()
		case html.TextToken:
			visit("", nil, string(tokenizer.Text()))
		case html.StartTagToken, html.SelfClosingTagToken, html.EndTagToken:
			token := tokenizer.Token()
			if kind == html.EndTagToken {
				visit("/"+token.Data, nil, "")
				continue
			}
			attrs := Attrs{}
			for _, attribute := range token.Attr {
				attrs[attribute.Key] = attribute.Val
			}
			visit(token.Data, attrs, "")
			if kind == html.SelfClosingTagToken {
				visit("/"+token.Data, nil, "")
			}
		}
	}
}

// Key folds case and Unicode compatibility variants and removes whitespace.
func Key(s string) string {
	return strings.Join(strings.Fields(cases.Fold().String(norm.NFKC.String(s))), "")
}

func IDAt(link, prefix string) string {
	if s, ok := strings.CutPrefix(link, prefix); ok && ValidID(s) {
		return s
	}
	return ""
}

func Capture(re *regexp.Regexp, s string) string {
	if v := re.FindStringSubmatch(s); len(v) > 1 {
		return v[1]
	}
	return ""
}

var copyID = regexp.MustCompile(`^Botzone\.copy\(\s*['"]([a-f0-9]{24})['"]`)

// Row keeps cell text aligned with itemprop names and records IDs found
// in the row's links and buttons.
type Row struct {
	BotID, CopyID, GameID, AuthorID, Extension string
	Open                                       any
	Cells, Props                               []string
}

func (r Row) Prop(name string) string {
	for i, p := range r.Props {
		if p == name {
			return r.Cells[i]
		}
	}
	return ""
}

func Tables(src string) []Row {
	rows := []Row{}
	var row *Row
	var inCell, inExtension bool
	Tokens(src, func(tag string, attrs Attrs, text string) {
		if tag == "tr" {
			row = &Row{BotID: attrs["data-botid"]}
			inCell = false
			inExtension = false
			return
		}
		if row == nil {
			return
		}
		switch tag {
		case "td", "th":
			row.Cells = append(row.Cells, "")
			row.Props = append(row.Props, attrs["itemprop"])
			inCell = true
		case "/td", "/th":
			inCell = false
		case "a":
			if id := IDAt(attrs["href"], "/account/"); id != "" {
				row.AuthorID = id
			}
			if id := IDAt(attrs["href"], "/game/ranklist/"); id != "" {
				row.GameID = id
			}
		case "button":
			if attrs["name"] == "btnViewSource" {
				row.Open = !attrs.Class("disabled")
			} else if attrs.Class("btnCopyID") {
				row.CopyID = Capture(copyID, attrs["onclick"])
			}
		case "span":
			if attrs.Class("ext") {
				inExtension = true
			}
		case "/span":
			inExtension = false
		case "":
			if inCell {
				if inExtension {
					row.Extension = strings.TrimLeft(strings.TrimSpace(text), ".")
				}
				row.Cells[len(row.Cells)-1] += text
			}
		case "/tr":
			for i, text := range row.Cells {
				row.Cells[i] = strings.TrimSpace(text)
			}
			rows = append(rows, *row)
			row = nil
			inCell = false
		}
	})
	return rows
}
