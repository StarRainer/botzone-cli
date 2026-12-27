package botzone

import (
	"golang.org/x/net/html"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
	"io"
	"regexp"
	"slices"
	"strings"
)

type attrs map[string]string

func (a attrs) has(k string) bool   { _, ok := a[k]; return ok }
func (a attrs) class(s string) bool { return slices.Contains(strings.Fields(a["class"]), s) }

// tokens keeps fragments and incomplete tags observable, including tables
// without an enclosing document. No scripts or event attributes are executed.
func tokens(src string, visit func(tag string, a attrs, text string)) error {
	t := html.NewTokenizer(strings.NewReader(src))
	for {
		k := t.Next()
		switch k {
		case html.ErrorToken:
			if t.Err() == io.EOF {
				return nil
			}
			return InvalidResponse()
		case html.TextToken:
			visit("", nil, string(t.Text()))
		case html.StartTagToken, html.SelfClosingTagToken, html.EndTagToken:
			tok := t.Token()
			if k == html.EndTagToken {
				visit("/"+tok.Data, nil, "")
				continue
			}
			a := attrs{}
			for _, p := range tok.Attr {
				a[p.Key] = p.Val
			}
			visit(tok.Data, a, "")
			if k == html.SelfClosingTagToken {
				visit("/"+tok.Data, nil, "")
			}
		}
	}
}
func key(s string) string {
	return strings.Join(strings.Fields(cases.Fold().String(norm.NFKC.String(s))), "")
}
func idAt(link, prefix string) string {
	if s, ok := strings.CutPrefix(link, prefix); ok && ValidID(s) {
		return s
	}
	return ""
}
func capture(re *regexp.Regexp, s string) string {
	if v := re.FindStringSubmatch(s); len(v) > 1 {
		return v[1]
	}
	return ""
}

var copyID = regexp.MustCompile(`^Botzone\.copy\(\s*['"]([a-f0-9]{24})['"]`)

type row struct {
	botID, copyID, gameID, authorID, extension string
	open                                       any
	cells, props                               []string
}

func (r row) prop(name string) string {
	for i, p := range r.props {
		if p == name {
			return r.cells[i]
		}
	}
	return ""
}
func tables(src string) []row {
	rows := []row{}
	var r *row
	var cell, ext bool
	tokens(src, func(tag string, a attrs, s string) {
		if tag == "tr" {
			r = &row{botID: a["data-botid"]}
			cell = false
			ext = false
			return
		}
		if r == nil {
			return
		}
		switch tag {
		case "td", "th":
			r.cells = append(r.cells, "")
			r.props = append(r.props, a["itemprop"])
			cell = true
		case "/td", "/th":
			cell = false
		case "a":
			if id := idAt(a["href"], "/account/"); id != "" {
				r.authorID = id
			}
			if id := idAt(a["href"], "/game/ranklist/"); id != "" {
				r.gameID = id
			}
		case "button":
			if a["name"] == "btnViewSource" {
				r.open = !a.class("disabled")
			} else if a.class("btnCopyID") {
				r.copyID = capture(copyID, a["onclick"])
			}
		case "span":
			if a.class("ext") {
				ext = true
			}
		case "/span":
			ext = false
		case "":
			if cell {
				if ext {
					r.extension = strings.TrimLeft(strings.TrimSpace(s), ".")
				}
				r.cells[len(r.cells)-1] += s
			}
		case "/tr":
			for i, s := range r.cells {
				r.cells[i] = strings.TrimSpace(s)
			}
			rows = append(rows, *r)
			r = nil
			cell = false
		}
	})
	return rows
}
