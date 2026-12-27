package skills

import (
	"io/fs"
	"path"
	"regexp"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// readGuide reads from the exact file set available to an installed CLI.
func readGuide(t *testing.T, name string) string {
	t.Helper()
	content, err := fs.ReadFile(Botzone(), name)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// TestSkillMetadata checks the discovery fields and the prompt shown in the UI.
func TestSkillMetadata(t *testing.T) {
	entry := readGuide(t, "SKILL.md")
	header, body, ok := strings.Cut(strings.TrimPrefix(entry, "---\n"), "\n---\n")
	if !strings.HasPrefix(entry, "---\n") || !ok || strings.TrimSpace(body) == "" {
		t.Fatal("SKILL.md needs YAML front matter and instructions")
	}
	var meta struct{ Name, Description string }
	if err := yaml.Unmarshal([]byte(header), &meta); err != nil {
		t.Fatal(err)
	}
	if meta.Name != "botzone" || strings.TrimSpace(meta.Description) == "" ||
		utf8.RuneCountInString(meta.Description) > 1024 || strings.ContainsAny(meta.Description, "<>") {
		t.Fatal("SKILL.md needs the botzone name and a valid description")
	}

	var ui struct {
		Interface struct {
			Name    string `yaml:"display_name"`
			Summary string `yaml:"short_description"`
			Prompt  string `yaml:"default_prompt"`
		} `yaml:"interface"`
	}
	if err := yaml.Unmarshal([]byte(readGuide(t, "agents/openai.yaml")), &ui); err != nil {
		t.Fatal(err)
	}
	n := utf8.RuneCountInString(strings.TrimSpace(ui.Interface.Summary))
	if strings.TrimSpace(ui.Interface.Name) == "" || n < 25 || n > 64 ||
		!strings.HasPrefix(ui.Interface.Prompt, "$"+meta.Name+" ") {
		t.Fatal("check the display name, 25–64 character summary and $botzone prompt")
	}
}

// hasHeading checks the simple text headings used by links in the bundled guides.
func hasHeading(content, anchor string) bool {
	for line := range strings.Lines(content) {
		title, ok := strings.CutPrefix(line, "## ")
		if !ok {
			continue
		}
		slug := strings.Map(func(r rune) rune {
			switch {
			case unicode.IsSpace(r):
				return '-'
			case unicode.IsPunct(r) && r != '-' && r != '_':
				return -1
			default:
				return unicode.ToLower(r)
			}
		}, strings.TrimSpace(title))
		if slug == anchor {
			return true
		}
	}
	return false
}

// TestGuideLinks catches missing references and links back into the source checkout.
func TestGuideLinks(t *testing.T) {
	link := regexp.MustCompile(`\]\(([^)\s]+)\)`)
	seen := map[string]bool{}
	pending := []string{"SKILL.md"}
	for len(pending) > 0 {
		name := pending[0]
		pending = pending[1:]
		if seen[name] {
			continue
		}
		seen[name] = true
		content := readGuide(t, name)
		for _, match := range link.FindAllStringSubmatch(content, -1) {
			href, anchor, _ := strings.Cut(match[1], "#")
			if strings.HasPrefix(href, "https://") {
				continue
			}
			file := name
			if href != "" {
				file = path.Join(path.Dir(name), href)
			}
			if _, err := fs.Stat(Botzone(), file); err != nil || path.IsAbs(href) {
				t.Errorf("%s: missing or external file %q", name, href)
				continue
			}
			if anchor != "" && !hasHeading(readGuide(t, file), anchor) {
				t.Errorf("%s: missing heading in %q", name, match[1])
			}
			if path.Ext(file) == ".md" {
				pending = append(pending, file)
			}
		}
	}
	refs, err := fs.Glob(Botzone(), "references/*.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range refs {
		if !seen[file] {
			t.Errorf("%s cannot be reached from SKILL.md", file)
		}
	}
}
