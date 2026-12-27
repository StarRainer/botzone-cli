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

func (a Attrs) Has(k string) bool { _, ok := a[k]; return ok }

func (a Attrs) Class(s string) bool { return slices.Contains(strings.Fields(a["class"]), s) }

// tokens keeps fragments and incomplete tags observable, including tables
// without an enclosing document. No scripts or event attributes are executed.
func Tokens(src string, visit func(tag string, a Attrs, text string)) error {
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
			a := Attrs{}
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
	var r *Row
	var cell, ext bool
	Tokens(src, func(tag string, a Attrs, s string) {
		if tag == "tr" {
			r = &Row{BotID: a["data-botid"]}
			cell = false
			ext = false
			return
		}
		if r == nil {
			return
		}
		switch tag {
		case "td", "th":
			r.Cells = append(r.Cells, "")
			r.Props = append(r.Props, a["itemprop"])
			cell = true
		case "/td", "/th":
			cell = false
		case "a":
			if id := IDAt(a["href"], "/account/"); id != "" {
				r.AuthorID = id
			}
			if id := IDAt(a["href"], "/game/ranklist/"); id != "" {
				r.GameID = id
			}
		case "button":
			if a["name"] == "btnViewSource" {
				r.Open = !a.Class("disabled")
			} else if a.Class("btnCopyID") {
				r.CopyID = Capture(copyID, a["onclick"])
			}
		case "span":
			if a.Class("ext") {
				ext = true
			}
		case "/span":
			ext = false
		case "":
			if cell {
				if ext {
					r.Extension = strings.TrimLeft(strings.TrimSpace(s), ".")
				}
				r.Cells[len(r.Cells)-1] += s
			}
		case "/tr":
			for i, s := range r.Cells {
				r.Cells[i] = strings.TrimSpace(s)
			}
			rows = append(rows, *r)
			r = nil
			cell = false
		}
	})
	return rows
}
