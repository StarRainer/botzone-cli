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

var switches = map[string]string{"simpleio": "simple_io", "enable_keep_running": "persistent", "opensource": "open_source"}

func hasSettings(o Object) bool {
	for _, key := range switches {
		if _, ok := o[key].(bool); !ok {
			return false
		}
	}
	return true
}
func switchFields(o Object) (url.Values, error) {
	if !hasSettings(o) {
		return nil, Invalid("Bot settings have not been verified.")
	}
	values := url.Values{}
	for field, key := range switches {
		if o[key] == true {
			values.Set(field, "true")
		}
	}
	return values, nil
}
func formTokens(src string, f func(string, attrs, string)) error {
	var groups []bool
	return tokens(src, func(tag string, a attrs, s string) {
		if tag == "fieldset" || tag == "optgroup" {
			groups = append(groups, a.has("disabled"))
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
func verifySwitch(name string, a attrs) error {
	if !strings.EqualFold(a["type"], "checkbox") || a.has("inherited_disabled") || a.has("disabled") && name != "simpleio" {
		return Invalid("A checkbox is missing, invalid or disabled. Check the form.")
	}
	return nil
}

var preWrapper = regexp.MustCompile(`(?si)^(?:<html>\s*<body>\s*)?<pre[^>]*>(.*?)</pre>(?:\s*</body>\s*</html>)?$`)

func formResult(data []byte) (Object, error) {
	raw := strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
	if strings.HasPrefix(raw, "<") {
		raw = html.UnescapeString(capture(preWrapper, raw))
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
func (c *Client) submit(path string, values url.Values) (Object, error) {
	data, e := c.post(path, values)
	if e != nil {
		return nil, e
	}
	return formResult(data)
}

var simpleFilename = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

func fileForm(fields url.Values, field, name string, content []byte, kind string) ([]byte, string, error) {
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
func (c *Client) submitFile(path string, fields url.Values, field, name string, data []byte, kind string) (Object, error) {
	body, contentType, e := fileForm(fields, field, name, data, kind)
	if e != nil {
		return nil, e
	}
	resp, e := c.exchange(request{path: path, private: true, data: body, contentType: contentType})
	if e != nil {
		return nil, e
	}
	return formResult(resp.Body)
}
