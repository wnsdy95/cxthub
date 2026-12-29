package capture

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// suspectedTestValue makes a synthetic value of n characters from seed, with
// upper case, lower case and digits, so that no source file holds a literal
// that looks like a secret.
func suspectedTestValue(seed string, n int) string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
	var b strings.Builder
	sum := sha256.Sum256([]byte(seed))
	for b.Len() < n {
		for _, c := range sum {
			if b.Len() == n {
				break
			}
			b.WriteByte(alphabet[int(c)%len(alphabet)])
		}
		sum = sha256.Sum256(sum[:])
	}
	return "Q7" + b.String()[2:]
}

func TestFindSuspectedFindsEachKindOnce(t *testing.T) {
	env, setting, run := suspectedTestValue("env", 24), suspectedTestValue("setting", 18), suspectedTestValue("run", 48)
	text := "export SERVICE_" + "TOKEN=" + env + "\n" +
		"db:\n  pass" + "word: " + setting + "\n" +
		"blob " + run + " end\n" +
		// A value found by two rules is counted under the first kind.
		"API_" + "KEY=" + run + "\n" +
		// Plain hexadecimal, a commit number, a UUID and short words are none.
		strings.Repeat("ab12", 16) + " 2f1c9a7e-5b3d-4e8f-9a01-23456789abcd tokens: many\n"
	found := map[string]SuspectedKind{}
	FindSuspected(text, found)
	want := map[string]SuspectedKind{env: SuspectedEnv, setting: SuspectedAssignment, run: SuspectedEnv}
	if !reflect.DeepEqual(found, want) {
		t.Fatalf("found %d strings, kinds %v; want %v", len(found), kindsOf(found), kindsOf(want))
	}
}

func kindsOf(found map[string]SuspectedKind) []SuspectedKind {
	var kinds []SuspectedKind
	for _, kind := range SuspectedKinds {
		for _, k := range found {
			if k == kind {
				kinds = append(kinds, k)
			}
		}
	}
	return kinds
}

// What the standard scrub masks is never suspected: it is masked already.
func TestSuspectedInDocLooksAfterTheStandardScrub(t *testing.T) {
	defer func(previous func(string) ScrubOptions) { LoadScrubOptions = previous }(LoadScrubOptions)
	LoadScrubOptions = func(string) ScrubOptions { return ScrubOptions{Tier: ScrubOff} }
	known := "gh" + "p_" + suspectedTestValue("github", 36)
	run := suspectedTestValue("doc-run", 44)
	doc := domain.CIRDocument{Events: []domain.Event{
		{Kind: "message", Blocks: []domain.ContentBlock{{Type: "text", Text: "token " + known + " and " + run}}},
		{Kind: "tool_result", Output: map[string]interface{}{"text": "postgres://app:" + suspectedTestValue("url", 20) + "@db.invalid/x"}},
		// The bytes of an image are not text.
		{Kind: "message", Input: map[string]interface{}{"media_type": "image/png", "data": suspectedTestValue("image", 64)}},
	}}
	found := SuspectedInDoc(doc, t.TempDir())
	if len(found) != 1 || found[run].Kind != SuspectedEntropy {
		t.Fatalf("found %d strings", len(found))
	}
}

func TestSuspectedFilters(t *testing.T) {
	if !SuspectedPathLike("src/"+suspectedTestValue("p", 40)+"/x") || SuspectedPathLike(suspectedTestValue("p", 40)) {
		t.Fatal("path-like")
	}
	for _, value := range []string{"<your-api-key-123>", "xxxxxxxx1234", "${SECRET_1}", "EXAMPLE_KEY_123", "getenv(KEY1)"} {
		if !SuspectedPlaceholder(value) {
			t.Fatalf("%q is a stand-in", value)
		}
	}
	if SuspectedPlaceholder(suspectedTestValue("real", 30)) {
		t.Fatal("a value is no stand-in")
	}
	root := t.TempDir()
	listed := suspectedTestValue("listed", 20)
	if err := os.WriteFile(filepath.Join(root, SecretsFile), []byte(listed+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	registered, err := SuspectedRegistered(root, []string{listed, suspectedTestValue("other", 20)})
	if err != nil || len(registered) != 1 || !registered[listed] {
		t.Fatalf("registered %d, %v", len(registered), err)
	}
}

// The count changes nothing of what is uploaded: the scrub of each tier
// gives what is written down here, and so does the fingerprint of the masking
// policy. The digest without a scrub and the fingerprint are of the code
// before the count existed; the other two also hold the named secrets, which
// the scrub masks since (maskNamed). The fingerprint stays, so that what is
// uploaded already is not built again for it.
func TestScrubOutputIsUnchangedByTheCount(t *testing.T) {
	text := "export SERVICE_" + "TOKEN=" + suspectedTestValue("env", 24) + " pass" + "word: " + suspectedTestValue("setting", 18) +
		" blob " + suspectedTestValue("run", 48) + " Bear" + "er " + suspectedTestValue("bearer", 24) +
		" https://app:" + suspectedTestValue("url", 16) + "@db.invalid/x"
	doc := domain.CIRDocument{Events: []domain.Event{
		{Kind: "message", Blocks: []domain.ContentBlock{{Type: "text", Text: text}}},
		{Kind: "tool_call", Input: map[string]interface{}{"command": text}},
		{Kind: "tool_result", Output: []interface{}{text, map[string]interface{}{"media_type": "image/png", "data": text}}},
	}}
	want := map[ScrubTier]string{
		ScrubOff:      "50e39e7d410e337a1a8387301c4e3ccfda2b8badd291ab03dfc89e7bdf3fc407",
		ScrubStandard: "da95b1d5e7f49fc6bc3d795e1313721abfd33d77d690e6e2e366743b4ba3a80a",
		ScrubStrict:   "83b8bb08c4abeb6104b29037dd4d4078d1d24b0c194daf60421ca1c40f1213b7",
	}
	for _, tier := range []ScrubTier{ScrubOff, ScrubStandard, ScrubStrict} {
		raw, err := json.Marshal(Scrub(doc, tier))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		if got := hex.EncodeToString(sum[:]); got != want[tier] {
			t.Errorf("the %s scrub changed: %s", tier, got)
		}
	}
	defer func(previous func(string) ScrubOptions) { LoadScrubOptions = previous }(LoadScrubOptions)
	LoadScrubOptions = func(string) ScrubOptions { return ScrubOptions{Tier: ScrubStrict, MinLen: 6} }
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, SecretsFile), []byte("synthetic-listed-value-123\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := ScrubPolicyFingerprint(root); err != nil || got != "8f7bdf3c86f32fb1545d60e2ad7329588908469504215112e7c2b87d92001bd1" {
		t.Errorf("the fingerprint of the masking policy changed: %s %v", got, err)
	}
}

// The finders that run the expressions only where they can match find what
// the expressions find over the whole text.
func TestSuspectedFindersMatchTheExpressions(t *testing.T) {
	pieces := []string{"API_KEY", "TOKEN", "my_SECRET_X", "PASSWORD", "CREDENTIALS", "=", "='", "\"", "'", ":", ": ", " = ",
		"password", "Password", "pwd", "api-key", "ApiKey", "access_key", "client_secret", "auth_token", "private-key", "token",
		" ", "\t", "\n", "\f", "\r", "_", "-", "+", "/", ".", ",", ";", "«", "ſecret", "K", "é", "x", "Z9", "abc123", "-",
		suspectedTestValue("a", 12), suspectedTestValue("b", 30), suspectedTestValue("c", 45), strings.Repeat("ab12", 12)}
	seed := sha256.Sum256([]byte("finders"))
	next := func(n int) int {
		seed = sha256.Sum256(seed[:])
		return int(seed[0])<<8 | int(seed[1])%n
	}
	for round := 0; round < 30000; round++ {
		var b strings.Builder
		for range 1 + next(30)%30 {
			b.WriteString(pieces[next(len(pieces))%len(pieces)])
		}
		s := b.String()
		if got, want := suspectedEnvMatches(s), scrubStrictPatterns[0].re.FindAllStringSubmatchIndex(s, -1); !reflect.DeepEqual(got, want) {
			t.Fatalf("env %q: %v, want %v", s, got, want)
		}
		if got, want := suspectedAssignmentMatches(s), suspectedAssignmentRe.FindAllStringSubmatchIndex(s, -1); !reflect.DeepEqual(got, want) {
			t.Fatalf("assignment %q: %v, want %v", s, got, want)
		}
		if got, want := suspectedEntropyRuns(s), entropyRunRe.FindAllString(s, -1); !reflect.DeepEqual(got, want) {
			t.Fatalf("runs %q: %v, want %v", s, got, want)
		}
	}
}

// A value the standard scrub masked is not found again by the name before
// it.
func TestFindSuspectedSkipsWhatIsMasked(t *testing.T) {
	found := map[string]SuspectedKind{}
	FindSuspected(maskString("API_"+"TOKEN=gh"+"p_"+suspectedTestValue("masked", 40), ScrubStandard), found)
	if len(found) != 0 {
		t.Fatalf("found %d strings in masked text", len(found))
	}
}

// A value after the name of a secret is found as the scrub masks it, whatever
// stands around it, where it has that name, and once: neither what follows it
// nor a long part of it is a string of its own.
func TestFindSuspectedFindsANamedValueWhole(t *testing.T) {
	value, other := suspectedTestValue("whole", 13), suspectedTestValue("other", 6)
	long := "S" + "G." + suspectedTestValue("first", 22) + "." + suspectedTestValue("second", 43)
	db, short := "DB_"+bigPass+"=", "postgres"
	for _, each := range []struct{ text, value, before string }{
		{"I set `" + db + value + "` in .env", value, db},
		{"I set " + db + value + ", then restarted.", value, db},
		{"The staging one (" + db + value + ") works", value, db},
		{`{"stdout":"` + db + value + `\nDB_HOST=localhost\n"}`, value, db},
		{"curl 'https://x.invalid/v1?api_" + key + "=" + value + "&city=Seoul'", value, "_" + key + "="},
		{db + "`" + value + "`", value, db + "`"},
		{bigToken + ":=" + value, value, ":="},
		{db + other + "$x*" + other, other + "$x*" + other, db},
		{"\"" + pass + "\": \"Tr0" + other + "(3)\"", "Tr0" + other + "(3)", ": \""},
		{"SENDGRID_API_" + bigKey + "=" + long, long, bigKey + "="},
		{"POSTGRES_USER=" + short + "\nPOSTGRES_" + bigPass + "=" + short, short, bigPass + "="},
		{db + "ab12cd;ef34 x", "ab12cd;ef34", db}, // What follows a ; there may be of it.
	} {
		finder := suspectedFinder{found: map[string]SuspectedKind{}, places: map[string]suspectedPlace{}}
		finder.look(each.text)
		finder.end()
		want := strings.Index(each.text, each.before) + len(each.before)
		if _, found := finder.found[each.value]; !found || len(finder.found) != 1 || finder.places[each.value].at != want {
			t.Errorf("%s\nfound %v at %v, want it at %d", each.text, finder.found, finder.places, want)
		}
	}
	// The same long part on its own is a string.
	found := map[string]SuspectedKind{}
	FindSuspected("SENDGRID_API_"+bigKey+"="+long+"\nand "+long[26:], found)
	if len(found) != 2 {
		t.Errorf("found %v", found)
	}
}

// suspectedReference is the count's search done the plain way: every text
// with its paths hidden and the standard patterns masked, then each
// expression run over all of it.
func suspectedReference(doc domain.CIRDocument, repoRoot string) map[string]SuspectedKind {
	found := map[string]SuspectedKind{}
	paths := UploadPathsFor(repoRoot)
	look := func(s string) string {
		s = maskString(hidePaths(paths, s), ScrubStandard)
		var assigned []string
		add := func(value string, kind SuspectedKind) {
			if strings.Contains(value, scrubMark) {
				return
			}
			if kind != SuspectedEntropy {
				assigned = append(assigned, value)
			}
			if earlier, ok := found[value]; ok && suspectedRank(earlier) <= suspectedRank(kind) {
				return
			}
			found[value] = kind
		}
		// A named secret is asked about as the scrub masks it, by whichever rule
		// finds it, and a run within one is no string of its own.
		spans := namedSpans(s)
		named := make([]bool, len(spans))
		var held []namedSpan
		take := func(start, end int, kind SuspectedKind, named bool) {
			add(s[start:end], kind)
			if named || !SuspectedPlaceholder(s[start:end]) {
				held = append(held, namedSpan{start, end})
			}
		}
		whole := func(start, end int, kind SuspectedKind) {
			for index, at := range spans {
				if at.start < start || at.start >= end || !suspectedBeforeRe.MatchString(s[start:at.start]) {
					continue
				}
				named[index] = true
				if at.end >= end || suspectedRestRe.MatchString(s[at.end:end]) {
					take(at.start, at.end, kind, true)
				} else {
					take(at.start, end, kind, false)
				}
				return
			}
			take(start, end, kind, false)
		}
		for _, at := range scrubStrictPatterns[0].re.FindAllStringSubmatchIndex(s, -1) {
			whole(at[5], at[1], SuspectedEnv)
		}
		for _, at := range suspectedAssignmentRe.FindAllStringSubmatchIndex(s, -1) {
			if suspectedLettersAndDigits(s[at[2]:at[3]]) {
				whole(at[2], at[3], SuspectedAssignment)
			}
		}
		for index, at := range spans {
			if !named[index] {
				take(at.start, at.end, SuspectedAssignment, true)
			}
		}
		for _, at := range entropyRunRe.FindAllStringIndex(s, -1) {
			run, within := s[at[0]:at[1]], false
			for _, value := range held {
				within = within || value.start <= at[0] && at[1] <= value.end
			}
			if !within && isLikelySecretRun(run) && !suspectedHoldsAny(run, assigned) {
				add(run, SuspectedEntropy)
			}
		}
		return s
	}
	scrubEvents(doc.Events, masks{text: look, media: func(s string) string { return s }})
	return found
}

// The count's shortcuts (suspectedMayFind, the hiding of paths in two
// steps, the finders) find what the plain search finds, in texts with the
// repository's folders, home folders, names, keys and runs.
// What every match of a standard pattern holds is written down for the
// patterns there are: a changed or added one is to be looked at there.
func TestSuspectedMayMaskKnowsThePatterns(t *testing.T) {
	want := []string{`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]+?-----END [A-Z ]*PRIVATE KEY-----`, `\bAKIA[0-9A-Z]{16}\b`, `\bASIA[0-9A-Z]{16}\b`, `\bcxt_up_[0-9a-f]{64}\b`,
		`\bgithub_pat_[A-Za-z0-9_]{22,}\b`, `\bgh[pousr]_[A-Za-z0-9]{36,}\b`, `\bsk-[A-Za-z0-9_-]{20,}\b`, `\bxox[abeprs](?:\.xox[bp])?-[A-Za-z0-9-]{10,}\b`, `\bxapp-[0-9]-[A-Za-z0-9-]{10,}\b`, `\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`,
		`\bsk_(?:(?:org_)?(?:live|test|prod)|org)_[A-Za-z0-9]{16,}\b`, `\brk_(?:live|test|prod)_[A-Za-z0-9]{16,}\b`, `\bwhsec_[A-Za-z0-9+/=]{24,}`, `\bAIza[A-Za-z0-9_-]{35,}`,
		`\bAQ\.[A-Za-z0-9_-]{30,}`, `\bGOCSPX-[A-Za-z0-9_-]{20,}`, `\bgl(?:pat|dt|rt|rtr|cbt|ptt|ft|imt|agent|wt|oas|soat|ffct)-[A-Za-z0-9_-]{20,}(?:\.[0-9a-z]{2}\.?[0-9a-z]{7,9}\b)?`,
		`\bnpm_[A-Za-z0-9]{36,}\b`, `\bpypi-AgE[A-Za-z0-9_-]{50,}`, `\bhf_[A-Za-z0-9]{30,}\b`,
		`(?i)\b(bearer\s+)[A-Za-z0-9._~+/=-]{16,}`, "\\b([a-z][a-z0-9+.-]*://[^/\\s:@\"'`]+:)[^@/\\s\"'`]+@"}
	var got []string
	for _, pattern := range scrubStandardPatterns {
		got = append(got, pattern.re.String())
	}
	if !reflect.DeepEqual(got, want) || !suspectedMaskedKnown {
		t.Fatalf("the standard patterns changed; write what they hold into suspectedMasked:\n%q", got)
	}
}

// Cutting a text into pieces changes nothing of what is found in it.
func TestSuspectedPiecesGiveWhatTheWholeTextGives(t *testing.T) {
	long, mixed := suspectedTestValue("long", 30), suspectedTestValue("mixed", 44)
	pieces := []string{"\n", "\n", "\n", "\n", " ", "\r\n", "\t", "=", ":", "\"", "'", "/Users/dev/my.repo", "/Users/dev/my.repo/", "/Users/dev/my.repo/.claude/worktrees/x/", "/tmp/wt-2/", "/Users/dev/",
		"~/my.repo/", "/Users/other/x", "/home/someone", "C:\\Users\\dev", "/x-Users-dev-my-repo", "TOKEN=", "API_KEY=", "password", "password:", "token", "Bearer", "bearer ", "api_key", "pwd =", "\u017fecret:", "\u212aey",
		"-----BEGIN " + "PRIVATE KEY-----", "-----END " + "PRIVATE KEY-----", "https://app:" + suspectedTestValue("pw", 12) + "@", "sk" + "-" + suspectedTestValue("sk", 24), suspectedTestValue("bearer", 20),
		long, mixed, long[:20], mixed[:25], strings.Repeat("ab12", 11), "«", "x", "gh" + "o_" + suspectedTestValue("gh", 36), "AK" + "IA" + "ABCDEFGH01234567", "xo" + "xb-" + suspectedTestValue("xo", 12), "cxt" + "_up_" + strings.Repeat("0a", 32),
		"ey" + "J" + suspectedTestValue("a", 9) + "." + suspectedTestValue("b", 9) + "." + suspectedTestValue("c", 9), "github" + "_pat_" + suspectedTestValue("pat", 24),
		"AS" + "IA" + strings.Repeat("A2", 8), "xa" + "pp-1-" + suspectedTestValue("xapp", 12), "s" + "k_live_" + suspectedTestValue("st", 20), "r" + "k_test_" + suspectedTestValue("st", 20), "wh" + "sec_" + suspectedTestValue("wh", 28),
		"AI" + "za" + suspectedTestValue("ai", 36), "AQ" + "." + suspectedTestValue("aq", 32), "GOC" + "SPX-" + suspectedTestValue("go", 24), "gl" + "pat-" + suspectedTestValue("gl", 22), "np" + "m_" + suspectedTestValue("np", 36), "py" + "pi-AgE" + suspectedTestValue("py", 52), "h" + "f_" + suspectedTestValue("hf", 32)}
	seed := sha256.Sum256([]byte("pieces"))
	next := func(n int) int {
		seed = sha256.Sum256(seed[:])
		return (int(seed[0])<<8 | int(seed[1])) % n
	}
	paths := domain.NewUploadPaths([]string{"/Users/dev/my.repo", "/tmp/wt-2"}, "/Users/dev")
	cut, held := 0, 0
	for range 20000 {
		var b strings.Builder
		for range 1 + next(16) {
			b.WriteString(pieces[next(len(pieces))])
		}
		text := b.String()
		want := map[string]SuspectedKind{}
		FindSuspected(maskString(hidePaths(paths, text), ScrubStandard), want)
		for _, size := range []int{0, 7, 40} {
			looker := &SuspectedLooker{paths: paths, piece: size, cuts: true}
			looker.pieces(text, func(string) { cut++ })
			cut--
			got := map[string]SuspectedKind{}
			looker.Text(text, got)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%q in pieces of %d: %v, want %v", text, size, got, want)
			}
		}
		held += len(want)
	}
	if cut < 5000 || held < 5000 {
		t.Fatalf("%d cuts, %d strings", cut, held)
	}
}

func TestSuspectedInDocFindsWhatThePlainSearchFinds(t *testing.T) {
	paths, options := LoadLocalPaths, LoadScrubOptions
	t.Cleanup(func() { LoadLocalPaths, LoadScrubOptions = paths, options })
	LoadLocalPaths = func(string) ([]string, string) { return []string{"/Users/dev/my.repo", "/tmp/wt-2"}, "/Users/dev" }
	LoadScrubOptions = func(string) ScrubOptions { return ScrubOptions{} }
	long, mixed := suspectedTestValue("long", 30), suspectedTestValue("mixed", 44)
	pieces := []string{"/Users/dev/my.repo", "/Users/dev/my.repo/", "/Users/dev/my.repo/.claude/worktrees/x/", "/tmp/wt-2/src", "/Users/dev",
		"/Users/other/x", "/home/someone/y", "C:\\Users\\dev\\z", "-Users-dev-my-repo", "~/", "=", "+", "/", "-", "_", ".", " ", "\n", "\"",
		"TOKEN=", "API_KEY=", "password: ", "token", "Secret", "ſecret", "«redacted:x»", "gh" + "p_" + suspectedTestValue("gh", 36),
		"https://app:" + suspectedTestValue("pw", 12) + "@host/x", "Bearer " + suspectedTestValue("bearer", 20),
		":", "'", "\t", "client", "-secret:", "access_key", "x", "api", "key", "\u212aey", "MY_SECRET", "PASSWORD9", "pwd = ", "\"token\" : \"", "AUTH-TOKEN=", "word9word1", "-----BEGIN " + "PRIVATE KEY-----", "-----END " + "PRIVATE KEY-----", "/root/", "«",
		long, mixed, long[:20], mixed[:25], "abcdefghij", "ABCDEFGHIJ", "0123456789", strings.Repeat("ab12", 11)}
	seed := sha256.Sum256([]byte("in doc"))
	next := func(n int) int {
		seed = sha256.Sum256(seed[:])
		return (int(seed[0])<<8 | int(seed[1])) % n
	}
	for round := 0; round < 6000; round++ {
		var texts []string
		for range 1 + next(4) {
			var b strings.Builder
			for range 1 + next(25) {
				b.WriteString(pieces[next(len(pieces))])
			}
			texts = append(texts, b.String())
		}
		doc := domain.CIRDocument{Events: []domain.Event{
			{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: texts[0]}}},
			{Kind: domain.EventToolCall, CallID: "c", ToolName: "shell", Input: map[string]any{"command": texts[len(texts)-1]}},
			{Kind: domain.EventToolResult, CallID: "c", Output: texts[len(texts)/2]},
		}}
		want := suspectedReference(doc, "/Users/dev/my.repo")
		got := map[string]SuspectedKind{}
		for value, hit := range SuspectedInDoc(doc, "/Users/dev/my.repo") {
			got[value] = hit.Kind
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("texts %q: found %d strings, the plain search %d", texts, len(got), len(want))
		}
	}
}

// A string as cxt shortens it in a question is no secret; one that only holds
// the same characters still is.
func TestShortenedStringsAreNotAskedAbout(t *testing.T) {
	long := suspectedTestValue("shortened", 40)
	for _, value := range []string{domain.ShortenSuspected("short"), domain.ShortenSuspected(long), domain.ShortenSuspected(long) + `",`, domain.ShortenSuspected("short") + ")."} {
		if !SuspectedPlaceholder(value) {
			t.Errorf("%q is asked about", value)
		}
	}
	for _, value := range []string{long, long[:5] + "…" + long[5:], long[:3] + "…" + long[:12]} {
		if SuspectedPlaceholder(value) {
			t.Error("a longer string is not asked about")
		}
	}
}
