package capture

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/rand"
	"os"
	"strings"
	"testing"
)

// The rule for random-looking names made of words, on a corpus made here:
// names of the shapes agents print are left out, and random keys of the shapes
// services give, in base64url with - and _ and behind words as well, are still
// asked about. `CXT_MEASURE_WORDS=1 go test -v -run SuspectedWordy` prints the
// counts that docs/SUSPECTED_SECRETS.md gives, of more strings.
func TestSuspectedWordyLeavesNamesAndCatchesKeys(t *testing.T) {
	t.Parallel()
	random := rand.New(rand.NewSource(142))
	keyRuns, nameRuns := 1500, 1000
	if os.Getenv("CXT_MEASURE_WORDS") != "" {
		keyRuns, nameRuns = 10000, 5000
	}
	from := func(alphabet string, n int) string {
		out := make([]byte, n)
		for i := range out {
			out[i] = alphabet[random.Intn(len(alphabet))]
		}
		return string(out)
	}
	const digits, lower = "0123456789", "abcdefghijklmnopqrstuvwxyz"
	const mixed = lower + "ABCDEFGHIJKLMNOPQRSTUVWXYZ" + digits
	bytes := func(n int) []byte {
		out := make([]byte, n)
		random.Read(out)
		return out
	}
	url := func(n int) string { return base64.RawURLEncoding.EncodeToString(bytes(n)) }
	keys := []struct {
		shape string
		make  func() string
	}{
		{"base62, 40", func() string { return from(mixed, 40) }},
		{"base62, 64", func() string { return from(mixed, 64) }},
		{"base64url with - and _, 43", func() string { return url(32) }},
		{"base64url with - and _, 64", func() string { return url(48) }},
		{"base64url with - and _, 86", func() string { return url(64) }},
		{"base64 with + and /, 44", func() string { return base64.StdEncoding.EncodeToString(bytes(32)) }},
		{"base64 with + and /, 88", func() string { return base64.StdEncoding.EncodeToString(bytes(64)) }},
		{"prefix_live_ and 32", func() string { return "rk_live_" + from(mixed, 32) }},
		{"three words and 32", func() string { return "Acme_prod_secret_" + from(mixed, 32) }},
		{"four words and 24", func() string { return "Vendor_service_account_token_" + from(mixed, 24) }},
		{"word_ and hexadecimal, 32", func() string { return "Production_" + hex.EncodeToString(bytes(16)) }},
		{"word_ and base64url, 43", func() string { return "Webhook_" + url(32) }},
		{"four words, v2 and 16", func() string { return "Vendor-Service-Account-Key-v2-" + from(mixed, 16) }},
		{"8 groups of 5", func() string {
			var groups []string
			for range 8 {
				groups = append(groups, from(mixed, 5))
			}
			return strings.Join(groups, "-")
		}},
	}
	// The strings the entropy rule finds at all are what the filter sees.
	seen := func(make func() string) string {
		for {
			if value := make(); isLikelySecretRun(value) && len(value) >= 40 && !SuspectedPathLike(value) {
				return value
			}
		}
	}
	words := strings.Fields("session segment upload masks the values of listed secrets when a part goes on after commit renders label for each reader with stored branch keeps order while server answers late empty report returns error before retry cache window finds nothing twice agent writes folder")
	word := func() string { return words[random.Intn(len(words))] }
	title := func(w string) string { return strings.ToUpper(w[:1]) + w[1:] }
	many := func(n int, each func() string, by string) string {
		var out []string
		for range n {
			out = append(out, each())
		}
		return strings.Join(out, by)
	}
	number := func(n int) string { return from(digits, n) }
	uuid := func() string {
		h := hex.EncodeToString(bytes(16))
		return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
	}
	names := []struct {
		shape string
		make  func() string
	}{
		{"test names, TestAbcDef_GhiJkl2", func() string {
			return "Test" + many(4+random.Intn(3), func() string { return title(word()) }, "") + "_" + many(3, func() string { return title(word()) }, "") + number(1)
		}},
		{"snake case with a capital and a number", func() string { return title(many(7, word, "_")) + "_" + number(2) }},
		{"kebab case with a date", func() string { return "Report-" + many(5, word, "-") + "-2031-01-" + number(2) }},
		{"screenshots and downloads", func() string {
			return "Screenshot_" + number(8) + "-" + number(6) + "_" + title(word()) + "_" + title(word()) + "-" + word()
		}},
		{"tools of a connector, mcp__uuid__Name", func() string { return "mcp__" + uuid() + "__" + title(word()) + "_" + word() + title(word()) }},
		{"slugs with a short random end", func() string { return title(word()) + "-" + many(5, word, "-") + "-" + from(lower+digits, 6) }},
		{"generated classes, Name-module__part__hash", func() string {
			return title(word()) + title(word()) + title(word()) + "-module__" + word() + title(word()) + "__" + from(mixed, 6)
		}},
	}
	line := func(what, shape string, asked, of int) string {
		return fmt.Sprintf("%-5s %-44s %6d of %6d asked about (%.2f %%)", what, shape, asked, of, 100*float64(asked)/float64(of))
	}
	for _, each := range keys {
		asked := 0
		for range keyRuns {
			if !SuspectedWordy(seen(each.make)) {
				asked++
			}
		}
		t.Log(line("key", each.shape, asked, keyRuns))
		if asked*100 < keyRuns*98 {
			t.Errorf("too many keys are left out: %s", line("key", each.shape, asked, keyRuns))
		}
	}
	for _, each := range names {
		asked := 0
		for range nameRuns {
			if !SuspectedWordy(seen(each.make)) {
				asked++
			}
		}
		t.Log(line("name", each.shape, asked, nameRuns))
		if asked*100 > nameRuns*10 {
			t.Errorf("too many names are asked about: %s", line("name", each.shape, asked, nameRuns))
		}
	}
}

// The value of a secret-named assignment is asked about however wordy it is.
func TestSuspectedWordyIsForRandomLookingStringsOnly(t *testing.T) {
	name := "Correct_" + "Horse_battery_Staple_and_some_More_words_12"
	if !SuspectedWordy(name) {
		t.Fatal("the name is not taken for one")
	}
	found := map[string]SuspectedKind{}
	FindSuspected("run "+name+"\nSIGNING_"+"SECRET="+name, found)
	if found[name] != SuspectedEnv {
		t.Fatalf("found as %q", found[name])
	}
}
