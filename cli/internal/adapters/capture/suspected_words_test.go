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

// The value of a secret-named assignment is asked about although base64 often
// holds two slashes, and a real path as such a value is not. For a
// random-looking string two slashes are enough, as before.
// `CXT_MEASURE_WORDS=1 go test -v -run SuspectedPath` prints the counts that
// docs/SUSPECTED_SECRETS.md gives.
func TestSuspectedPathLeavesPathsAndCatchesKeys(t *testing.T) {
	t.Parallel()
	random := rand.New(rand.NewSource(142))
	runs := 2000
	if os.Getenv("CXT_MEASURE_WORDS") != "" {
		runs = 20000
	}
	for _, size := range []int{18, 24, 30, 33, 48, 66} {
		asked, slashed, made := 0, 0, 0
		for slashed < runs {
			raw := make([]byte, size)
			random.Read(raw)
			value := base64.StdEncoding.EncodeToString(raw)
			made++
			if !SuspectedPathLike(value) {
				continue
			}
			slashed++
			if !SuspectedPath(SuspectedEnv, value) {
				asked++
			}
			if !SuspectedPath(SuspectedEntropy, value) {
				t.Fatal("a random-looking string with two slashes is asked about")
			}
		}
		t.Logf("base64 of %d characters: two slashes in %.1f %%, of those asked about %.2f %%", base64.StdEncoding.EncodedLen(size), 100*float64(slashed)/float64(made), 100*float64(asked)/float64(slashed))
		if asked*1000 < slashed*985 {
			t.Errorf("too many keys of %d characters are left out: %d of %d", base64.StdEncoding.EncodedLen(size), slashed-asked, slashed)
		}
	}
	words := strings.Fields("run secrets keys certs app prod config live service token private server client shared data backup etc var opt home work deploy main vault tls ssl k8s db v2")
	names := strings.Fields("ca.crt tls.key key.pem id_rsa id_ed25519 token db.txt secret.json privkey.pem signing-key.p8 apiKeys.json KeyStore.jks")
	asked := 0
	for range runs {
		path := []string{"/", "~/", "./", "../", ""}[random.Intn(5)]
		for range 2 + random.Intn(4) {
			path += words[random.Intn(len(words))] + "/"
		}
		if !SuspectedPath(SuspectedEnv, path+names[random.Intn(len(names))]) {
			asked++
		}
	}
	t.Logf("paths made of words: %d of %d asked about", asked, runs)
	if asked > 0 {
		t.Errorf("%d of %d paths are asked about", asked, runs)
	}
	for _, path := range []string{"/run/secrets/db", "~/keys/x.pem", "./certs/dev/key.pem", "/mnt/k8s/tls.crt", "/var/run/secrets/kubernetes.io/serviceaccount/token", "$HOME/.ssh/id_ed25519",
		"/etc/letsencrypt/live/example.com/privkey.pem", "https://vault.example.com/v1/secret/data/app", "/srv/3f2b8c1d-0a4e-4b6f-9c7d-112233445566/key.pem", "projects/my-app/secrets/api-key/versions/3", "/x/y"} {
		if !SuspectedPath(SuspectedAssignment, path) {
			t.Errorf("%s is asked about", path)
		}
	}
}

// From end to end: the same string is asked about after a secret name only.
func TestSuspectedPathGoesByTheKind(t *testing.T) {
	value := "Ab9" + "xK2/pQ7" + "vR4mT8/wL3" + "nZ6cY1sD5fG0hJ2kB7"
	found := map[string]SuspectedKind{}
	FindSuspected("DB_"+"PASSWORD="+value, found)
	kind, ok := found[value]
	if !ok || SuspectedPath(kind, value) || !SuspectedPath(SuspectedEntropy, value) {
		t.Errorf("found as %q", kind)
	}
	if masked := MaskSuspectedText("DB_"+"PASSWORD="+value, nil); strings.Contains(masked, value) {
		t.Error("the value is shown in a question")
	}
}

// A checksum of a Go module is not asked about where its name stands before
// it, and nothing else that stands there, or looks like one, is taken for one.
func TestSuspectedLeavesGoModuleChecksums(t *testing.T) {
	t.Parallel()
	random := rand.New(rand.NewSource(195))
	encoded := func(n int) string {
		raw := make([]byte, n)
		random.Read(raw)
		return base64.StdEncoding.EncodeToString(raw)
	}
	asked := func(text, value string) bool {
		found := map[string]SuspectedKind{}
		FindSuspected(text, found)
		_, is := found[value]
		return is
	}
	likely := 0
	for range 500 {
		sum := encoded(32)
		if !asked(sum, sum) {
			continue // Not random enough to be asked about at all.
		}
		likely++
		for what, text := range map[string]string{
			"go.sum":           "example.com/a v1.2.3 h1:" + sum + "\nexample.com/a v1.2.3/go.mod h1:" + sum + "\n",
			"go version -m":    "\tdep\texample.com/a\tv1.2.3\th1:" + sum,
			"the same in JSON": `{"output":"\tdep\texample.com/a\tv1.2.3\th1:` + sum + `\n"}`,
			"alone":            "h1:" + sum,
		} {
			if asked(text, sum) {
				t.Fatalf("a checksum is asked about: %s", what)
			}
		}
		for what, text := range map[string]string{
			"another name":               "h2:" + sum,
			"a name that ends in h1":     "auth1:" + sum,
			"also without the name":      "h1:" + sum + "\n" + sum,
			"without the name before it": sum + "\nh1:" + sum,
			"the name of another string": "h1: " + sum,
		} {
			if !asked(text, sum) {
				t.Fatalf("a key is not asked about: %s", what)
			}
		}
		if key := encoded(33); isLikelySecretRun(key) && !asked("h1:"+key, key) {
			t.Fatal("a key of another length is not asked about")
		}
		if found := map[string]SuspectedKind{}; true {
			FindSuspected("TO"+"KEN=h1:"+sum, found)
			if len(found) == 0 {
				t.Fatal("the value of a secret name is left out")
			}
		}
	}
	if likely < 250 {
		t.Fatalf("only %d of 500 were asked about without the name", likely)
	}
}

// A digest with the name of its algorithm is not asked about, and nothing
// that only begins like one, or stands behind a secret name, is taken for one.
func TestSuspectedLeavesDigestsThatNameTheirAlgorithm(t *testing.T) {
	t.Parallel()
	random := rand.New(rand.NewSource(142))
	encoded := func(n int) string {
		raw := make([]byte, n)
		random.Read(raw)
		return base64.StdEncoding.EncodeToString(raw)
	}
	for name, size := range map[string]int{"sha256": 32, "sha384": 48, "sha512": 64} {
		for range 500 {
			digest := name + "-" + encoded(size)
			found := map[string]SuspectedKind{}
			FindSuspected(`"integrity": "`+digest+`"`, found)
			for value, kind := range found {
				if !SuspectedNamed(kind, value) {
					t.Fatalf("a %s digest is asked about as %s", name, kind)
				}
			}
			for _, kind := range []SuspectedKind{SuspectedEnv, SuspectedAssignment} {
				if SuspectedNamed(kind, digest) {
					t.Fatalf("the value of an assignment is left out (%s)", kind)
				}
			}
			for what, other := range map[string]string{
				"a digest without its name":     encoded(size),
				"too few bytes":                 name + "-" + encoded(size-3),
				"too many bytes":                name + "-" + encoded(size+3),
				"another name":                  "live-" + encoded(size),
				"the name in capitals":          strings.ToUpper(name) + "-" + encoded(size),
				"a digest with something after": digest + "-" + encoded(24),
				"a digest with a name before":   "key_" + digest,
			} {
				if suspectedDigest(other) {
					t.Fatalf("%s is taken for a digest", what)
				}
			}
		}
	}
}
