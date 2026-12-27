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

// Switches maps checkbox names in Botzone forms to the CLI's setting names.
var Switches = map[string]string{
	"simpleio":            "simple_io",
	"enable_keep_running": "persistent",
	"opensource":          "open_source",
}

// HasSettings requires an explicit boolean for every Bot switch so a missing field
// cannot silently turn a setting off.
func HasSettings(settings Object) bool {
	for _, key := range Switches {
		if _, ok := settings[key].(bool); !ok {
			return false
		}
	}
	return true
}

// SwitchFields encodes verified settings as browser checkboxes. Only checked boxes
// appear in the submitted form.
func SwitchFields(settings Object) (url.Values, error) {
	if !HasSettings(settings) {
		return nil, Invalid("Bot settings have not been verified.")
	}
	values := url.Values{}
	for field, key := range Switches {
		if settings[key] == true {
			values.Set(field, "true")
		}
	}
	return values, nil
}

// FormTokens propagates the disabled state of nested fieldsets and option groups.
func FormTokens(src string, visit func(tag string, attrs Attrs, text string)) error {
	var disabledGroups []bool
	return Tokens(src, func(tag string, attrs Attrs, text string) {
		switch tag {
		case "fieldset", "optgroup":
			disabledGroups = append(disabledGroups, attrs.Has("disabled"))
		case "/fieldset", "/optgroup":
			if len(disabledGroups) > 0 {
				disabledGroups = disabledGroups[:len(disabledGroups)-1]
			}
		}
		if attrs != nil {
			for _, disabled := range disabledGroups {
				if disabled {
					attrs["disabled"] = ""
					attrs["inherited_disabled"] = ""
					break
				}
			}
		}
		visit(tag, attrs, text)
	})
}

// VerifySwitch accepts a disabled simpleio checkbox only when the control itself is
// disabled. A disabled ancestor always blocks submission.
func VerifySwitch(name string, attrs Attrs) error {
	// Botzone can disable simpleio directly on the checkbox.
	// A disabled parent always rules out the entire group.
	disabled := attrs.Has("inherited_disabled") || (attrs.Has("disabled") && name != "simpleio")
	if !strings.EqualFold(attrs["type"], "checkbox") || disabled {
		return Invalid("A checkbox is missing, invalid or disabled. Check the form.")
	}
	return nil
}

var preWrapper = regexp.MustCompile(`(?si)^(?:<html>\s*<body>\s*)?<pre[^>]*>(.*?)</pre>(?:\s*</body>\s*</html>)?$`)

// FormResult accepts both JSON and the HTML-wrapped response used for uploads.
// Only an explicit success flag can establish whether Botzone accepted a write.
func FormResult(data []byte) (Object, error) {
	raw := strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
	if strings.HasPrefix(raw, "<") {
		raw = html.UnescapeString(Capture(preWrapper, raw))
	}
	obj, err := ParseObject([]byte(raw))
	success, ok := obj["success"].(bool)
	if err != nil || !ok {
		return nil, Uncertain("Could not verify the response. Check the saved result before retrying.")
	}
	if !success {
		return nil, Issue(
			"REJECTED", "submit",
			"Botzone rejected the operation. Check permissions, target and content.",
			Object{"status": "rejected"},
		)
	}
	return obj, nil
}

// Submit sends a form once and checks Botzone's explicit success flag.
func (c *Client) Submit(path string, values url.Values) (Object, error) {
	data, err := c.Post(path, values)
	if err != nil {
		return nil, err
	}
	return FormResult(data)
}

var simpleFilename = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// validUploadName rejects path separators, dot segments and unsafe header characters.
// Only storage uploads accept printable names beyond the ASCII subset.
func validUploadName(field, name string) bool {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "\"/\\") {
		return false
	}
	// Only the file storage field accepts printable names outside the ASCII subset.
	if field != "file" {
		return simpleFilename.MatchString(name)
	}
	return strings.IndexFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

// FileForm builds a multipart body and its matching Content-Type header for a single
// file and any additional form fields.
func FileForm(fields url.Values, field, name string, content []byte, contentType string) ([]byte, string, error) {
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	if contentType != "application/octet-stream" && contentType != "image/png" && contentType != "image/jpeg" {
		return nil, "", Invalid("Invalid file type.")
	}
	if !validUploadName(field, name) {
		return nil, "", Invalid("Invalid filename.")
	}
	var data bytes.Buffer
	writer := multipart.NewWriter(&data)
	for key, values := range fields {
		for _, value := range values {
			if err := writer.WriteField(key, value); err != nil {
				return nil, "", err
			}
		}
	}
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, field, name))
	header.Set("Content-Type", contentType)
	part, err := writer.CreatePart(header)
	if err != nil {
		return nil, "", err
	}
	if _, err = part.Write(content); err != nil {
		return nil, "", err
	}
	if err = writer.Close(); err != nil {
		return nil, "", err
	}
	return data.Bytes(), writer.FormDataContentType(), nil
}

// SubmitFile uploads a multipart form once and verifies the response even
// when Botzone wraps it in HTML.
func (c *Client) SubmitFile(
	path string, fields url.Values, field, name string, data []byte, contentType string,
) (Object, error) {
	body, formType, err := FileForm(fields, field, name, data, contentType)
	if err != nil {
		return nil, err
	}
	resp, err := c.Exchange(Request{
		Path:        path,
		Private:     true,
		Data:        body,
		ContentType: formType,
	})
	if err != nil {
		return nil, err
	}
	return FormResult(resp.Body)
}
