package botzone

import (
	"bytes"
	"fmt"
	"html"
	"mime/multipart"
	"net/textproto"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

var Switches = map[string]string{"simpleio": "simple_io", "enable_keep_running": "persistent", "opensource": "open_source"}

func HasSettings(o Object) bool {
	for _, key := range Switches {
		if _, ok := o[key].(bool); !ok {
			return false
		}
	}
	return true
}

func SwitchFields(o Object) (url.Values, error) {
	if !HasSettings(o) {
		return nil, Invalid("Bot settings have not been verified.")
	}
	values := url.Values{}
	for field, key := range Switches {
		if o[key] == true {
			values.Set(field, "true")
		}
	}
	return values, nil
}

func FormTokens(src string, f func(string, Attrs, string)) error {
	var groups []bool
	return Tokens(src, func(tag string, a Attrs, s string) {
		if tag == "fieldset" || tag == "optgroup" {
			groups = append(groups, a.Has("disabled"))
		}
		if tag == "/fieldset" || tag == "/optgroup" {
			if len(groups) > 0 {
				groups = groups[:len(groups)-1]
			}
		}
		if a != nil {
			for _, disabled := range groups {
				if disabled {
					a["disabled"] = ""
					a["inherited_disabled"] = ""
					break
				}
			}
		}
		f(tag, a, s)
	})
}

func VerifySwitch(name string, a Attrs) error {
	if !strings.EqualFold(a["type"], "checkbox") || a.Has("inherited_disabled") || a.Has("disabled") && name != "simpleio" {
		return Invalid("A checkbox is missing, invalid or disabled. Check the form.")
	}
	return nil
}

var preWrapper = regexp.MustCompile(`(?si)^(?:<html>\s*<body>\s*)?<pre[^>]*>(.*?)</pre>(?:\s*</body>\s*</html>)?$`)

func FormResult(data []byte) (Object, error) {
	raw := strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
	if strings.HasPrefix(raw, "<") {
		raw = html.UnescapeString(Capture(preWrapper, raw))
	}
	obj, e := ParseObject([]byte(raw))
	success, ok := obj["success"].(bool)
	if e != nil || !ok {
		return nil, Uncertain("Could not verify the response. Check the saved result before retrying.")
	}
	if !success {
		return nil, Issue("REJECTED", "submit", "Botzone rejected the operation. Check permissions, target and content.", Object{"status": "rejected"})
	}
	return obj, nil
}

func (c *Client) Submit(path string, values url.Values) (Object, error) {
	data, e := c.Post(path, values)
	if e != nil {
		return nil, e
	}
	return FormResult(data)
}

var simpleFilename = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

func FileForm(fields url.Values, field, name string, content []byte, kind string) ([]byte, string, error) {
	if kind == "" {
		kind = "application/octet-stream"
	}
	if kind != "application/octet-stream" && kind != "image/png" && kind != "image/jpeg" {
		return nil, "", Invalid("Invalid file type.")
	}
	if name == "" || name == "." || name == ".." || field != "file" && !simpleFilename.MatchString(name) || strings.ContainsAny(name, "\"/\\") || strings.IndexFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return nil, "", Invalid("Invalid filename.")
	}
	var data bytes.Buffer
	m := multipart.NewWriter(&data)
	for k, values := range fields {
		for _, value := range values {
			if e := m.WriteField(k, value); e != nil {
				return nil, "", e
			}
		}
	}
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, field, name))
	h.Set("Content-Type", kind)
	w, e := m.CreatePart(h)
	if e != nil {
		return nil, "", e
	}
	if _, e = w.Write(content); e != nil {
		return nil, "", e
	}
	if e = m.Close(); e != nil {
		return nil, "", e
	}
	return data.Bytes(), m.FormDataContentType(), nil
}

func (c *Client) SubmitFile(path string, fields url.Values, field, name string, data []byte, kind string) (Object, error) {
	body, contentType, e := FileForm(fields, field, name, data, kind)
	if e != nil {
		return nil, e
	}
	resp, e := c.Exchange(Request{Path: path, Private: true, Data: body, ContentType: contentType})
	if e != nil {
		return nil, e
	}
	return FormResult(resp.Body)
}
