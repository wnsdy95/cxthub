// Package emailtemplate fills the e-mails of the design system with values.
// templates/README.md says where they come from.
package emailtemplate

import (
	"embed"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

//go:embed templates/*.html templates/*.txt
var files embed.FS

// designOrigin is the web address the design names, also for the logo.
const designOrigin = "https://cxthub.io"

var (
	placeholder = regexp.MustCompile(`\{\{([a-z0-9_]+)\}\}`)
	title       = regexp.MustCompile(`<title>([^<]+)</title>`)
)

// addressParts are the values that are part of an address.
var addressParts = []string{"id", "slug"}

type template struct{ subject, text, html string }

// Set is every template, for one web address and one contact address.
type Set struct {
	templates map[string]template
	contact   string
}

// New reads the templates. webOrigin takes the place of the design's address;
// contact is where a reader can write to.
func New(webOrigin, contact string) (*Set, error) {
	entries, err := files.ReadDir("templates")
	if err != nil {
		return nil, err
	}
	set := &Set{templates: map[string]template{}, contact: contact}
	for _, entry := range entries {
		name, isHTML := strings.CutSuffix(entry.Name(), ".html")
		if !isHTML {
			continue
		}
		page, err := files.ReadFile("templates/" + name + ".html")
		if err != nil {
			return nil, err
		}
		text, err := files.ReadFile("templates/" + name + ".txt")
		if err != nil {
			return nil, err
		}
		subject := title.FindSubmatch(page)
		if subject == nil {
			return nil, fmt.Errorf("e-mail template %s has no title", name)
		}
		set.templates[name] = template{
			// The design writes the subject as the title of the page.
			subject: html.UnescapeString(string(subject[1])),
			text:    strings.ReplaceAll(string(text), designOrigin, webOrigin),
			html:    strings.ReplaceAll(string(page), designOrigin, html.EscapeString(webOrigin)),
		}
	}
	return set, nil
}

// Message is a filled e-mail.
type Message struct{ Subject, Text, HTML string }

// Render fills a template. Values are plain text: a line break in one becomes
// a space, and in the HTML they are escaped. A value that is missing or that
// the template does not use is an error.
func (s *Set) Render(name string, values map[string]string) (Message, error) {
	t, ok := s.templates[name]
	if !ok {
		return Message{}, fmt.Errorf("there is no e-mail template %q", name)
	}
	plain := map[string]string{"contact": oneLine(s.contact)}
	for key, value := range values {
		if slices.Contains(addressParts, key) {
			value = url.PathEscape(value)
		}
		plain[key] = oneLine(value)
	}
	used := map[string]bool{"contact": true}
	var missing []string
	fill := func(in string, escape func(string) string) string {
		return placeholder.ReplaceAllStringFunc(in, func(match string) string {
			key := match[2 : len(match)-2]
			value, ok := plain[key]
			if !ok {
				missing = append(missing, key)
			}
			used[key] = true
			return escape(value)
		})
	}
	asIs := func(value string) string { return value }
	message := Message{Subject: fill(t.subject, asIs), Text: fill(t.text, asIs), HTML: fill(t.html, html.EscapeString)}
	if len(missing) > 0 {
		return Message{}, fmt.Errorf("e-mail template %s: no value for %s", name, strings.Join(missing, ", "))
	}
	for key := range plain {
		if !used[key] {
			return Message{}, fmt.Errorf("e-mail template %s has no place for %s", name, key)
		}
	}
	return message, nil
}

func oneLine(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, value)
}
