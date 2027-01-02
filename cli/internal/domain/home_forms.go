package domain

import (
	"slices"
	"strings"
)

// homeForm is one of the ways a tool writes a writer's own home folder, or
// where it is, without the path as it stands: `ls ~/.claude/projects` prints
// the folder names Claude Code derives from a working folder, an archiver
// leaves out the first separator, an editor writes the path into an address.
// Each spells the account.
//
// The expressions of WithoutLocalPaths hide what is a home whoever reads it.
// These are less plain on their own, so only the writer's own home is taken.
type homeForm struct {
	// find is the text, and write what stands in its place.
	find, write string
	// alone says that find is taken only where no name goes on before it.
	alone bool
	// lead are texts right before find that go with it, each as often as it
	// stands there; led says that one of them has to.
	lead string
	led  bool
	// name says that find is the beginning of a folder's name, and all of
	// the name goes with it.
	name bool
}

// homeForms are the forms of a writer's homes (HomeSpellings): none for a
// home that is not the folder of an account under Users or home.
func homeForms(homes []string) []homeForm {
	var forms []homeForm
	add := func(form homeForm) {
		if !slices.Contains(forms, form) {
			forms = append(forms, form)
		}
	}
	for _, home := range homes {
		folders := strings.FieldsFunc(home, func(r rune) bool { return r == '/' || r == '\\' })
		if len(folders) < 2 {
			continue
		}
		parent, account := folders[len(folders)-2], folders[len(folders)-1]
		users := strings.EqualFold(parent, "users")
		if !users && parent != "home" || slices.ContainsFunc(sharedFolders, func(shared string) bool { return strings.EqualFold(account, shared) }) {
			continue
		}
		// -Users-<name>-code-repo, which Claude Code makes of a folder. Words
		// joined by dashes can hold -home-<name> by chance, but not -Users-.
		add(homeForm{find: "-" + parent + "-" + derivedFolderName(account), write: "<project>", alone: !users, name: true})
		// Users/<name>/…, and ../../Users/<name>/… from a folder beside it.
		// home/<name>/… alone may be a folder of a project.
		add(homeForm{find: parent + "/" + account, write: "~", alone: true, lead: "../", led: !users})
		// The address of a file, or one inside an address.
		for _, separator := range []string{"%2F", "%2f", "%5C", "%5c"} {
			add(homeForm{find: separator + parent + separator + account, write: "~"})
		}
		if users {
			// /<name>/Library/…, as macOS names it from the folder of all homes.
			add(homeForm{find: "/" + account + "/Library/", write: "~/Library/", alone: true})
		}
	}
	return forms
}

// derivedFolderName writes a folder's name as Claude Code does in the names
// it derives: every sign but a letter or a digit as a dash.
func derivedFolderName(name string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, name)
}

// hide writes the form otherwise wherever text holds it.
func (f homeForm) hide(text string) string {
	var out strings.Builder
	last := 0
	for from := 0; ; {
		at := strings.Index(text[from:], f.find)
		if at < 0 {
			break
		}
		start := from + at
		end := start + len(f.find)
		from = end
		if !strings.HasSuffix(f.find, "/") && end < len(text) && nameByte(text[end]) && !(f.name && text[end] == '-') {
			continue
		}
		if f.name {
			for end < len(text) && nameByte(text[end]) {
				end++
			}
			from = end
			// C--Users-<name>-…: the drive's letter goes with it.
			if start > last+1 && text[start-1] == '-' && asciiLetter(text[start-2]) && (start == 2 || !nameByte(text[start-3])) {
				start -= 2
			}
		}
		led := false
		for f.lead != "" && strings.HasSuffix(text[last:start], f.lead) {
			start, led = start-len(f.lead), true
		}
		if f.led && !led || f.alone && start > 0 && pathByte(text[start-1]) {
			continue
		}
		out.WriteString(text[last:start])
		out.WriteString(f.write)
		last = end
	}
	if last == 0 {
		return text
	}
	out.WriteString(text[last:])
	return out.String()
}
