package emailtemplate

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const (
	testOrigin  = "https://web.example.test"
	testContact = "help@example.test"
)

// values gives every placeholder of a template a value of its own.
func values(t *testing.T, name string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, extension := range []string{".html", ".txt"} {
		content, err := files.ReadFile("templates/" + name + extension)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range placeholder.FindAllStringSubmatch(string(content), -1) {
			if match[1] != "contact" {
				out[match[1]] = "value-" + match[1]
			}
		}
	}
	return out
}

// Every template is filled completely, in all three parts, and names only the
// configured web address.
func TestEveryTemplate(t *testing.T) {
	set, err := New(testOrigin, testContact)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir("templates")
	if err != nil {
		t.Fatal(err)
	}
	if want := 2*len(set.templates) + 1; len(entries) != want {
		t.Fatalf("%d files for %d templates, want an .html and a .txt for each and README.md", len(entries), len(set.templates))
	}
	for name := range set.templates {
		filled := values(t, name)
		message, err := set.Render(name, filled)
		if err != nil {
			t.Fatal(err)
		}
		for part, content := range map[string]string{"subject": message.Subject, "text": message.Text, "html": message.HTML} {
			if content == "" || strings.Contains(content, "{{") || strings.Contains(content, "}}") || strings.Contains(content, "cxthub.io") {
				t.Errorf("%s: the %s is not filled, or names another address:\n%s", name, part, content)
			}
		}
		if !strings.Contains(message.HTML, `src="`+testOrigin+`/email-logo.png"`) || !strings.Contains(message.Text, testContact) {
			t.Errorf("%s: no logo or no contact address", name)
		}
		for key, value := range filled {
			if !strings.Contains(message.Subject+message.Text, value) || !strings.Contains(message.HTML, value) {
				t.Errorf("%s: %s is not in both forms of the e-mail", name, key)
			}
			missing := map[string]string{}
			for k, v := range filled {
				if k != key {
					missing[k] = v
				}
			}
			if _, err := set.Render(name, missing); err == nil {
				t.Errorf("%s: went out without %s", name, key)
			}
		}
		filled["nobody_reads"] = "it"
		if _, err := set.Render(name, filled); err == nil {
			t.Errorf("%s: took a value it does not use", name)
		}
	}
	if _, err := set.Render("nothing", nil); err == nil {
		t.Error("an unknown template")
	}
}

// What people typed stays text: escaped in the HTML, on one line, never a
// placeholder, and encoded inside an address.
func TestHostileValues(t *testing.T) {
	set, err := New(testOrigin, testContact)
	if err != nil {
		t.Fatal(err)
	}
	filled := values(t, "audit-delivery-stopped")
	filled["enterprise"] = "<b>\"A&B\"</b>\r\nBcc: x\u2028{{contact}}"
	filled["slug"] = `a/b?c "d"`
	message, err := set.Render("audit-delivery-stopped", filled)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(message.Text, "<b>\"A&B\"</b>  Bcc: x {{contact}}") {
		t.Errorf("the text: %s", message.Text)
	}
	if !strings.Contains(message.HTML, "&lt;b&gt;&#34;A&amp;B&#34;&lt;/b&gt;  Bcc: x {{contact}}") || strings.Contains(message.HTML, "<b>") {
		t.Errorf("the HTML: %s", message.HTML)
	}
	const address = testOrigin + "/enterprises/a%2Fb%3Fc%20%22d%22?tab=settings"
	if !strings.Contains(message.Text, address) || !strings.Contains(message.HTML, `href="`+address+`"`) {
		t.Errorf("the address: %s", message.Text)
	}
	message, err = set.Render("invitation", map[string]string{"a_kind": "an\r\norganization", "space": "S", "inviter": "i", "role": "r", "email": "e", "expires": "x", "id": "1"})
	if err != nil || regexp.MustCompile(`[\r\n]`).MatchString(message.Subject) {
		t.Errorf("the subject: %q %v", message.Subject, err)
	}
}

// A subject holds no text a person chose.
func TestSubjectsHoldNoNames(t *testing.T) {
	set, err := New(testOrigin, testContact)
	if err != nil {
		t.Fatal(err)
	}
	for name, template := range set.templates {
		for _, match := range placeholder.FindAllStringSubmatch(template.subject, -1) {
			if key := match[1]; !slices.Contains([]string{"kind", "a_kind", "a_kind_capital", "plan", "ends"}, key) {
				t.Errorf("the subject of %s holds %s", name, key)
			}
		}
	}
}
