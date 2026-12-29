package capture

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// scrubListedPlainly replaces the listed values one after another, written
// out in full: what scrubListed did before it shared listedForms.
func scrubListedPlainly(raw []byte, secrets []string, opt ScrubOptions) ([]byte, int) {
	secrets = append([]string(nil), secrets...)
	redact, minLen := opt.Redact, opt.MinLen
	if redact == "" {
		redact = RedactedToken
	}
	if minLen <= 0 {
		minLen = 4
	}
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	n := 0
	for _, v := range secrets {
		if len(v) < minLen {
			continue
		}
		// As it is, as JSON has it, and with & < > escaped there too.
		forms := []string{v}
		for _, e := range listedJSON(v) {
			if e != forms[len(forms)-1] {
				forms = append(forms, e)
			}
		}
		for _, f := range forms {
			c := bytes.Count(raw, []byte(f))
			raw = bytes.ReplaceAll(raw, []byte(f), []byte(redact))
			n += c
		}
	}
	return raw, n
}

// listedJSON is v within JSON with & < > as they are, and with them escaped.
func listedJSON(v string) [2]string {
	raw, _ := json.Marshal(v)
	html := string(raw[1 : len(raw)-1])
	return [2]string{strings.NewReplacer(`\u0026`, "&", `\u003c`, "<", `\u003e`, ">").Replace(html), html}
}

// A listed value that holds a \ or " and one of & < > is found in the files of
// the tools, which escape only the first of the two.
func TestScrubFindsAListedValueThatJSONEscapesInPart(t *testing.T) {
	left, right := suspectedTestValue("left", 6), suspectedTestValue("right", 6)
	for _, value := range []string{left + `\` + right + "&x", left + `"` + right + "<x", left + "&" + right, left + `\` + right} {
		for _, form := range append(listedForms([]string{value}, 0), []byte(listedJSON(value)[0]), []byte(listedJSON(value)[1])) {
			line := `{"text":"it is ` + string(form) + ` here"}`
			if got, n := scrubListed([]byte(line), []string{value}, ""); n != 1 || string(got) != `{"text":"it is `+RedactedToken+` here"}` {
				t.Errorf("%s: %d replaced: %s", line, n, got)
			}
		}
	}
}

// ListedSecrets says of any line whether scrubListed would change something
// in it, and scrubListed replaces what it always did.
func TestListedSecretsAgreesWithTheScrub(t *testing.T) {
	defer func(load func(string) ScrubOptions) { LoadScrubOptions = load }(LoadScrubOptions)
	opt := ScrubOptions{}
	LoadScrubOptions = func(string) ScrubOptions { return opt }
	random := rand.New(rand.NewSource(3))
	// Few letters, so that values lie in each other and in the lines; quotes,
	// a backslash, angle brackets and a tab, which JSON escapes; and a byte
	// that is not UTF-8.
	letters := []string{"a", "b", "a", "b", "c", `"`, `\`, "<", "&", "\t", "é", "\xff", "x"}
	word := func(n int) string {
		var b strings.Builder
		for range n {
			b.WriteString(letters[random.Intn(len(letters))])
		}
		return b.String()
	}
	root := t.TempDir()
	held, free, inside, escaped := 0, 0, 0, 0
	for range 4000 {
		opt = ScrubOptions{MinLen: []int{0, 0, 1, 2, 3, 7, -1}[random.Intn(7)], Redact: []string{"", "ab", "[gone]", "a"}[random.Intn(4)]}
		var secrets []string
		for range random.Intn(6) {
			value := strings.TrimSpace(word(1 + random.Intn(9)))
			if len(secrets) > 0 && random.Intn(3) == 0 {
				value = strings.TrimSpace(secrets[0] + value)
				inside++
			}
			if value != "" && !strings.Contains(value, "\xff") {
				secrets = append(secrets, value)
			}
		}
		if err := os.WriteFile(filepath.Join(root, SecretsFile), []byte(strings.Join(secrets, "\n")), 0o600); err != nil {
			t.Fatal(err)
		}
		holds, err := ListedSecrets(root)
		if err != nil {
			t.Fatal(err)
		}
		secrets, err = LoadSecrets(root)
		if err != nil {
			t.Fatal(err)
		}
		for range 12 {
			line := word(random.Intn(60))
			if len(secrets) > 0 && random.Intn(3) == 0 {
				value := secrets[random.Intn(len(secrets))]
				if random.Intn(2) == 0 {
					value = listedJSON(value)[random.Intn(2)]
					escaped++
				}
				line += value + word(random.Intn(4))
			}
			want, n := scrubListedPlainly([]byte(line), secrets, opt)
			got, m := scrubListed([]byte(line), secrets, root)
			if !bytes.Equal(got, want) || n != m {
				t.Fatalf("%q with %q %+v: %q (%d), want %q (%d)", line, secrets, opt, got, m, want, n)
			}
			if holds([]byte(line)) != (n > 0) {
				t.Fatalf("%q with %q %+v: held %v, replaced %d", line, secrets, opt, n == 0, n)
			}
			if n > 0 {
				held++
			} else {
				free++
			}
		}
	}
	if held < 5000 || free < 5000 || inside < 500 || escaped < 500 {
		t.Fatalf("%d lines held a value, %d did not, %d values in others, %d escaped", held, free, inside, escaped)
	}
}

// The settings are read when the check is made, not for each line.
func TestListedSecretsReadsTheSettingsOnce(t *testing.T) {
	defer func(load func(string) ScrubOptions) { LoadScrubOptions = load }(LoadScrubOptions)
	reads := 0
	LoadScrubOptions = func(string) ScrubOptions { reads++; return ScrubOptions{} }
	root := t.TempDir()
	file := filepath.Join(root, SecretsFile)
	if err := os.WriteFile(file, []byte("a-listed-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	holds, err := ListedSecrets(root)
	if err != nil {
		t.Fatal(err)
	}
	// Nor is the list: it is gone, and the check still knows it.
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		if !holds([]byte("has a-listed-value in it")) || holds([]byte("has none")) {
			t.Fatal("the check changed its answer")
		}
	}
	if reads != 1 {
		t.Fatalf("the settings were read %d times", reads)
	}
}

func BenchmarkListedSecrets(b *testing.B) {
	root := b.TempDir()
	var list strings.Builder
	for index := range 12 {
		list.WriteString(strings.Repeat(string(rune('a'+index)), 3) + "-listed-value-" + string(rune('a'+index)) + "\n")
	}
	if err := os.WriteFile(filepath.Join(root, SecretsFile), []byte(list.String()), 0o600); err != nil {
		b.Fatal(err)
	}
	holds, err := ListedSecrets(root)
	if err != nil {
		b.Fatal(err)
	}
	line := []byte(strings.Repeat("return the value of error in test package handler ", 80))
	b.SetBytes(int64(len(line)))
	b.Run("one pass", func(b *testing.B) {
		b.SetBytes(int64(len(line)))
		for range b.N {
			holds(line)
		}
	})
	secrets, _ := LoadSecrets(root)
	forms := listedForms(secrets, 0)
	b.Run("one by one", func(b *testing.B) {
		b.SetBytes(int64(len(line)))
		for range b.N {
			for _, form := range forms {
				bytes.Contains(line, form)
			}
		}
	})
}
