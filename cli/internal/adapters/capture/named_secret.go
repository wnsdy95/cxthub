package capture

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// A named secret is a value that stands after the name of a secret, as in
// DB_PASSWORD=…, "api_key": "…" or aws_secret_access_key = …. The standard
// tier masks it where it stands: the name says what the value is, whatever it
// looks like. A random-looking string without such a name is not masked here
// (docs/SUSPECTED_SECRETS.md).
//
// The same text always gives the same result, and a second pass changes
// nothing, so that a conversation read again is stored under the same address.

// namedMark is what is written in place of a named secret.
const namedMark = scrubMark + "secret»"

// secretName is what the name before a value says of it.
type secretName int

const (
	notSecret secretName = iota
	// bareSecret is token or secret alone. Such a name stands as often before
	// the name of a thing (a Kubernetes secret, a design token) as before a
	// value.
	bareSecret
	// madeSecret names a value a service makes: a key, a token.
	madeSecret
	// chosenSecret names a value a person may choose, which can be any word: a
	// password, the secret of something.
	chosenSecret
)

const (
	// namedLongest is how long a name is at most.
	namedLongest = 64
	// namedValueRead is how much of a value is read to say whether it is one: a
	// longer one, such as a private key in base64, is one if this much of it is.
	// namedLine is how far back the beginning of a line is looked for. They keep
	// the time a text takes in step with its length, also where a megabyte stands
	// on one line.
	namedValueRead, namedLine = 4 << 10, 1 << 10
	// namedLongestName is how long the name or the place of something is at most:
	// a longer value is not looked at as one.
	namedLongestName = 512
	// namedShortest is how long a value is at least, and namedShortestChosen
	// how long one a person may have chosen is in NAME=value.
	namedShortest, namedShortestChosen = 8, 6
)

// tokenOwners are the words before token that make it a credential. Others
// name something else: the next page of a list, a token of a text.
var tokenOwners = wordSet("access account admin api app auth authorization bearer bot client cloudflare csrf deploy device digitalocean discord do gh gitea github gitlab hcloud id jwt login netlify npm oauth personal private refresh registry root sas secret security sentry service session slack telegram upload user vault vercel webhook xsrf")

// keyOwners are the words before key that make it a credential.
var keyOwners = wordSet("access account api auth encryption master private secret shared signing")

// secretThings are the words before secret that make it the name of a thing in
// Kubernetes, not its value: one that is there already, one for an image.
var secretThings = wordSet("existing kubernetes pull sealed tls")

func wordSet(words string) map[string]bool {
	set := map[string]bool{}
	for _, word := range strings.Fields(words) {
		set[word] = true
	}
	return set
}

// readSecretName says what a name is of. capital says it is written as an
// environment variable, where every token is a credential.
func readSecretName(name string) (is secretName, capital bool) {
	capital = strings.IndexFunc(name, func(r rune) bool { return r >= 'a' && r <= 'z' }) < 0
	words := nameWords(name)
	if len(words) == 0 {
		return notSecret, capital
	}
	last, before := words[len(words)-1], ""
	if len(words) > 1 {
		before = words[len(words)-2]
	}
	switch {
	case strings.HasSuffix(last, "password"), strings.HasSuffix(last, "passwd"), strings.HasSuffix(last, "passphrase"), last == "pwd", last == "passcode",
		last == "pass" && before != "":
		return chosenSecret, capital
	case last == "secret" && !capital && secretThings[before]:
		return notSecret, false
	case last == "secret" && before == "":
		return bareSecret, capital
	case strings.HasSuffix(last, "secret"):
		return chosenSecret, capital
	case last == "token":
		if before == "" {
			return bareSecret, capital
		}
		// GitHubToken is of git and hub.
		if capital || tokenOwners[before] || len(words) > 2 && tokenOwners[words[len(words)-3]+before] {
			return madeSecret, capital
		}
	case strings.HasSuffix(last, "token") && tokenOwners[strings.TrimSuffix(last, "token")]:
		return madeSecret, capital
	case last == "key" && (keyOwners[before] || strings.HasSuffix(before, "api")), strings.HasSuffix(last, "key") && keyOwners[strings.TrimSuffix(last, "key")]:
		return madeSecret, capital
	case last == "base" && before == "key" && len(words) > 2 && words[len(words)-3] == "secret":
		return madeSecret, capital
	}
	return notSecret, capital
}

// nameWords are the words of a name in lower case, cut at _ and - and where a
// capital begins one. A number at the end does not count.
func nameWords(name string) []string {
	var words []string
	for at := 0; at < len(name); {
		end := suspectedWordEnd(name, at)
		if end == at {
			at++
			continue
		}
		words = append(words, strings.ToLower(name[at:end]))
		at = end
	}
	return words
}

// maskNamed masks the named secrets in s, but for the values in keep.
func maskNamed(s string, keep []string) string {
	var b strings.Builder
	written := 0
	for _, at := range namedSpans(s) {
		if namedKept(s[at.start:], at.end-at.start, keep) {
			continue
		}
		b.WriteString(s[written:at.start])
		b.WriteString(namedMark)
		written = at.end
	}
	if written == 0 {
		return s
	}
	b.WriteString(s[written:])
	return b.String()
}

// namedSpan is where a named secret lies in a text.
type namedSpan struct{ start, end int }

// namedSpans returns where the named secrets lie in s, in order.
func namedSpans(s string) []namedSpan {
	var spans []namedSpan
	for at := 0; at < len(s); at++ {
		if s[at] != '=' && s[at] != ':' {
			continue
		}
		if start, end, ok := namedValueAt(s, at); ok {
			spans = append(spans, namedSpan{start, end})
			at = end - 1
		}
	}
	return spans
}

// namedKept reports whether the value s begins with, which is length long, is
// one a person said is no secret. That one was found by another rule, which
// may have ended it later than this one does, or a little earlier, at a , ; or
// quote; any other value that begins with it is another secret.
func namedKept(s string, length int, keep []string) bool {
	for _, value := range keep {
		if strings.HasPrefix(s, value) && (len(value) >= length || length-len(value) < namedShortestChosen && strings.IndexByte(",;\"'`", s[len(value)]) >= 0) {
			return true
		}
	}
	return false
}

// maskNamedValue masks value when name is the name of a secret, as where a
// tool was given {"password": "…"}.
func maskNamedValue(name, value string, keep []string) string {
	if len(name) > namedLongest || namedKept(value, len(value), keep) {
		return value
	}
	is, capital := readSecretName(name)
	line := strings.TrimRight(value, "\r\n")
	if is == notSecret || name == namedFolder || !(namedForm{is: is, capital: capital, quoted: true}).holds(line) {
		return value
	}
	return namedMark
}

// namedFolder is the variable of a shell that holds the folder it is in. Only
// in the settings of a database connection, behind a ;, is it a password.
const namedFolder = "PWD"

// namedForm is how a value is written after its name.
type namedForm struct {
	is secretName
	// capital says the name is written in capitals, and variable that it is
	// NAME=value, without a space, as a shell and a .env file write it.
	capital, variable bool
	quoted            bool
	// query says the value is a part of the query of an address, and form that it
	// may be one of a form: name=value&name=value.
	query, form bool
	// line says the name begins its line, and within is the quote all of
	// NAME=value stands in: what follows a password then belongs to it up to the
	// end of the line or that quote, whatever characters it holds.
	line   bool
	within string
}

// namedValueAt returns where the value of a secret lies whose name the
// separator at (a = or a :) follows.
func namedValueAt(s string, at int) (start, end int, ok bool) {
	if s[at] == ':' && (at+1 < len(s) && s[at+1] == ':' || at > 0 && s[at-1] == ':') {
		return 0, 0, false // crate::password::hash
	}
	name, from := nameBefore(s, at)
	typed := name == "" && s[at] == '='
	if typed {
		name, from = typedNameBefore(s, at)
	}
	if name == "" || name == namedFolder && (from == 0 || s[from-1] != ';') {
		return 0, 0, false
	}
	is, capital := readSecretName(name)
	if is == notSecret || s[from:at] == "secret" && s[at] == ':' && namedAccountRe.MatchString(s[max(0, from-len(":123456789012:")):from]) {
		return 0, 0, false // arn:aws:secretsmanager:region:account:secret:name
	}
	start = at + 1
	for start < len(s) && start < at+3 && (s[start] == '=' || s[start] == '>') {
		start++
	}
	form := namedForm{is: is, capital: capital, variable: capital && !typed && s[at] == '=' && start == at+1 && wordByte(s[at-1])}
	spaced := start
	for start < len(s) && (s[start] == ' ' || s[start] == '\t' || s[start] == '*' && start < spaced+2) {
		start++
	}
	if start > spaced {
		form.variable = false
	}
	// b"…" and the like are strings of a program.
	if start+1 < len(s) && strings.IndexByte("bBfFrRuU", s[start]) >= 0 && quoteByte(s[start+1]) {
		start++
	}
	if quote := quoteAt(s, start); quote != "" {
		if start == at+1 && closesName(s, from, at, quote) || closesQuote(s, start, quote) {
			return 0, 0, false
		}
		start += len(quote)
		if end, closed := form.quotedValue(s, start, quote); closed {
			// NAME=`…` runs a command.
			return start, end, end > start && !(quote == "`" && form.variable && strings.Contains(s[start:end], " "))
		}
	} else if is == chosenSecret && from > 0 && !typed {
		if quoteByte(s[from-1]) && strings.IndexFunc(s[from:at], func(r rune) bool { return r < 0x80 && quoteByte(byte(r)) }) < 0 {
			begin := from - 1
			for begin > 0 && s[begin-1] == '\\' {
				begin--
			}
			form.within = s[begin:from]
			if form.variable && s[from-1] != '`' && namedArgumentRe.MatchString(s[max(0, begin-namedArgument):begin]) {
				// docker run -e "NAME=value with spaces"
				if end, closed := form.quotedValue(s, start, form.within); closed && !namedCommandRe.MatchString(s[start:end]) {
					return start, end, end > start
				}
			}
		}
	}
	// The colour of a value, and a quote before it, which then ends at the next.
	start += len(escapedOpenRe.FindString(s[start:min(len(s), start+namedArgument)]))
	if is == chosenSecret && form.within == "" {
		form.line = namedLineRe.MatchString(s[max(0, from-namedArgument):from])
	}
	if from > 0 {
		form.query = s[from-1] == '?' || s[from-1] == '&' || strings.HasSuffix(s[:from], `\u0026`)
	}
	if s[at] == ':' && strings.HasPrefix(s[start:], scrubMark) && from > 1 && s[from-2:from] == "//" {
		return 0, 0, false // https://token:…@host, whose password is masked.
	}
	form.form = !form.variable && !form.line && s[at] == '='
	end, over := form.end(s, start, namedValueRead)
	if !form.holds(s[start:end]) || form.opensCall(s, start, end) {
		return 0, 0, false
	}
	if over {
		end, _ = form.end(s, start, len(s))
	}
	return start, end, true
}

// namedArgument is how far before a name is looked for what stands there.
const namedArgument = 48

var (
	// namedArgumentRe is what stands before a quote in which there is NAME=value
	// and nothing else.
	namedArgumentRe = regexp.MustCompile(`(?:(?:-e|--env|--build-arg|\benv|\bexport|\bset)[ =]|\bEnvironment=|(?:^|\n|\\n)[ \t]*- +)$`)
	// namedCommandRe is a value with a command and an option behind it.
	namedCommandRe = regexp.MustCompile(`^\S+ +[a-z][\w./-]* (?:.* )?--?[A-Za-z]`)
	// namedLineRe is what stands before a name that begins its line, also where a
	// tool wrote the number of the line before it, or a diff its + or -.
	namedLineRe = regexp.MustCompile(`(?:^|\n|\\n)(?:[ \t]*\d+(?:→|\t|\\t)|(?:[\w./-]+:)?\d+:|[+-])?[ \t]*(?:(?:-|export|set|ENV|ARG) +)?(?:[\w-]+\.)*$`)
)

// nameBefore returns the name that ends before the separator at, and where it
// begins: a name in quotes or not, in brackets or not, with spaces before the
// separator or not. It is empty where what stands there names no secret by its
// last word.
func nameBefore(s string, at int) (name string, start int) {
	end := at
	if end > 0 && (s[end-1] == ':' || s[end-1] == '?' && s[at] == '=') {
		end-- // name := value, NAME ?= value
	}
	for end > 0 && (s[end-1] == ' ' || s[end-1] == '\t') {
		end--
	}
	for end > 0 && s[end-1] == '*' {
		end--
	}
	if end > 1 && s[end-1] == ']' && quoteByte(s[end-2]) {
		end-- // settings["name"] = value
	}
	if end > 0 && (quoteByte(s[end-1]) || s[end-1] == '?') {
		end--
		for end > 0 && s[end-1] == '\\' {
			end--
		}
	}
	for start = end; start > 0 && end-start <= namedLongest && (wordByte(s[start-1]) || s[start-1] == '-'); start-- {
	}
	if end-start > namedLongest {
		return "", 0
	}
	last := end
	for last > start && (s[last-1] >= '0' && s[last-1] <= '9' || s[last-1] == '_') {
		last--
	}
	if start > 0 && s[start-1] == '\\' && last > start && strings.IndexByte("nrt", s[start]) >= 0 {
		start++ // The end of the line before, in text in JSON.
	}
	if start > 0 && s[start-1] == '\\' && strings.HasPrefix(s[start:last], "u0026") {
		start += len("u0026") // An & in text in JSON.
	}
	if last-start > len("-Dx") && s[start] == '-' && (s[start+1] == 'D' || s[start+1] == 'P') && s[start+2] >= 'a' && s[start+2] <= 'z' && (start == 0 || suspectedSpace(s[start-1])) {
		start += len("-D") // -DaccessToken=, -PapiKey=
	}
	if last-start < len("pwd") {
		return "", 0
	}
	for _, word := range namedLastWords {
		if last-start >= len(word) && strings.EqualFold(s[last-len(word):last], word) {
			return s[start:last], start
		}
	}
	return "", 0
}

// namedTypeRes are the types that stand between a name and the = before its
// value: name string, name[], name: string. The last is tried last, since a
// colon may stand before the name as well, behind the file and the line.
var namedTypeRes = [...]*regexp.Regexp{
	regexp.MustCompile(`(?:\[\d*\]|[ \t]+string)[ \t]*$`),
	regexp.MustCompile(`\??[ \t]*:[ \t]*[&*]?(?:'static )?[A-Za-z_][\w.<>\[\] |]{0,40}$`),
}

// namesNamed reports whether the separator at at may stand between the name of
// a secret and its value.
func namesNamed(s string, at int) bool {
	name, _ := nameBefore(s, at)
	if name == "" && s[at] == '=' {
		name, _ = typedNameBefore(s, at)
	}
	return name != ""
}

// typedNameBefore is nameBefore for a name whose type is written after it,
// before the string the separator at is followed by.
func typedNameBefore(s string, at int) (name string, start int) {
	next := at + 1
	for next < len(s) && (s[next] == ' ' || s[next] == '\t') {
		next++
	}
	if quoteAt(s, next) == "" {
		return "", 0
	}
	from := max(0, at-namedLongest)
	from += strings.LastIndexByte(s[from:at], '\n') + 1
	for _, re := range namedTypeRes {
		if is := re.FindStringIndex(s[from:at]); is != nil {
			if name, start = nameBefore(s, from+is[0]); name != "" {
				return name, start
			}
		}
	}
	return "", 0
}

// namedLastWords are what the names readSecretName knows end with.
var namedLastWords = [...]string{"key", "token", "secret", "password", "pass", "pwd", "passwd", "passphrase", "passcode", "base"}

func wordByte(c byte) bool { return suspectedWord(c) }

func letterByte(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

func quoteByte(c byte) bool { return c == '"' || c == '\'' || c == '`' }

// quoteAt is the quote that stands at at: one of the three, or one with the \
// before it that text in JSON has, several of them where that was written as
// JSON again.
func quoteAt(s string, at int) string {
	end := at
	for end < len(s) && s[end] == '\\' && end-at < 7 {
		end++
	}
	if end < len(s) && quoteByte(s[end]) {
		return s[at : end+1]
	}
	return ""
}

// closesName reports whether the quote right behind the separator at closes the
// one right before the name that begins at from, as in grep 'PASSWORD=' file:
// it stands before no value then.
func closesName(s string, from, at int, quote string) bool {
	after := at + 1 + len(quote)
	return strings.HasSuffix(s[:from], quote) && !strings.Contains(s[from:at], quote) &&
		(after == len(s) || !wordByte(s[after]) && !strings.HasPrefix(s[after:], scrubMark) && !strings.HasPrefix(s[after:], RedactedToken))
}

// closesQuote reports whether the quote at at ends a string that began before
// the name, as in "PASSWORD="+value: such a quote stands open on the line, and
// behind it is what follows a string.
func closesQuote(s string, at int, quote string) bool {
	if after := at + len(quote); after < len(s) && strings.IndexByte("+,;:.)]}%&|? \t\r\n", s[after]) < 0 {
		return false
	}
	near := max(0, at-namedLine)
	begin := near + strings.LastIndexByte(s[near:at], '\n') + 1
	if begin == near && near > 0 && s[near-1] != '\n' {
		return false // How the line begins is not known.
	}
	open := false
	for line := begin; line < at; line++ {
		if strings.HasPrefix(s[line:at], quote) && (len(quote) > 1 || line == 0 || s[line-1] != '\\') && !(quote == "'" && line > begin && apostrophe(s[begin:line], s[line+1])) {
			open = !open
			line += len(quote) - 1
		}
	}
	return open
}

// apostrophe reports whether the ' between before and next is one within a
// word, as in don't, and does not begin a string of a program, as in f'text'.
func apostrophe(before string, next byte) bool {
	last := len(before) - 1
	return letterByte(before[last]) && letterByte(next) && !(strings.IndexByte("bBfFrRuU", before[last]) >= 0 && (last == 0 || !wordByte(before[last-1])))
}

// quotedValue returns where the value ends that begins at start behind quote,
// and whether it is one that ends with that quote. Where it is no secret, end
// is start.
func (f namedForm) quotedValue(s string, start int, quote string) (end int, closed bool) {
	f.quoted = true
	end, over := quotedEnd(s, start, quote, namedValueRead)
	if end < 0 && !over {
		return 0, false
	}
	if over {
		if !f.holds(s[start : start+namedValueRead]) {
			return start, true
		}
		end, _ = quotedEnd(s, start, quote, len(s))
		return end, end >= 0
	}
	if !f.holds(s[start:end]) {
		return start, true
	}
	return end, true
}

// shellQuoteRe is what a shell reads as one ' behind the ' that ends a text:
// an escaped or quoted one, and the ' that begins the next text.
var shellQuoteRe = regexp.MustCompile(`^(?:\\+'|"'")'`)

// quotedEnd returns where the text ends that begins at from behind quote, or
// -1. It ends on its own line. over says that no end is found in the first most
// characters.
func quotedEnd(s string, from int, quote string, most int) (end int, over bool) {
	last := quote[len(quote)-1]
	for at := from; at < len(s) && s[at] != '\n'; at++ {
		if at-from >= most {
			return -1, true
		}
		if s[at] == last && len(quote) == 1 {
			if last == '\'' {
				if within := shellQuoteRe.FindString(s[at+1 : min(len(s), at+1+namedArgument)]); within != "" {
					at += len(within)
					continue
				}
			}
			return at, false
		}
		if s[at] != '\\' {
			continue
		}
		run := at
		for run < len(s) && s[run] == '\\' {
			run++
		}
		switch {
		case len(quote) == 1:
			// Each \ belongs to the character behind it, and that may be another.
			run -= (run-at)%2 ^ 1
		case run < len(s) && s[run] == last && run-at == len(quote)-1:
			return at, false
		case run < len(s) && s[run] == last && run-at < len(quote)-1:
			return -1, false // The end of the string around it.
		}
		at = run
	}
	return -1, false
}

// end returns where a value ends that begins at start without a quote. over
// says that no end is found in the first most characters.
func (f namedForm) end(s string, start, most int) (end int, over bool) {
	whole := (f.line || f.within != "") && f.alone(s, start, most)
	opened := false
	for end = start; end < len(s); end++ {
		if end-start >= most {
			return end, true
		}
		if s[end] == '{' && strings.HasPrefix(s[end:], RedactedToken) {
			end += len(RedactedToken) - 1 // It holds spaces.
			continue
		}
		c, last := s[end], end
		if c == '\\' && !escapedEnd(s, end) {
			var length int
			if c, length = escapedMark(s, end); length > 1 && f.is != chosenSecret {
				break // What a service makes holds none of them.
			}
			last += length - 1
			for length == 1 && last+1 < len(s) && s[last+1] == '\\' {
				last++ // The rest of the run ends nothing either.
			}
		}
		if c < ' ' || suspectedSpace(c) || f.within != "" && strings.HasPrefix(s[end:], f.within) || c == '\\' && escapedEnd(s, end) {
			break
		}
		// A > ends it as a < does (NAME=value>>file), but in <value>, name->value
		// and name=>value, and where too little stands before it to be a value.
		opened = opened || c == '<'
		closes := c == '>' && !opened && end-start >= namedShortestChosen && s[end-1] != '-' && s[end-1] != '='
		if (c == ';' || c == '<' || closes || quoteByte(c) || c == ',') && !((whole || c == ',' && f.variable) && goesOn(s, c, last+1)) {
			break
		}
		if f.query && (c == '&' || c == '#') || f.form && c == '&' && namedPartRe.MatchString(s[last+1:min(len(s), last+1+namedArgument)]) {
			break
		}
		end = last
	}
	// What ends a sentence or closes a bracket behind the value belongs to what
	// stands around it.
	around := ",.)]}?!"
	switch {
	case whole:
		around = ",.)]};\"'`"
	case f.variable:
		around = ",.)]}"
	}
	if value := strings.ReplaceAll(s[start:end], RedactedToken, ""); !strings.ContainsAny(value, "([{") {
		for end > start && strings.IndexByte(around, s[end-1]) >= 0 && !strings.HasSuffix(s[start:end], RedactedToken) {
			end--
		}
	}
	return end, false
}

// alone reports whether what begins at start is all that follows on its line,
// or up to the quote it stands within, but for a comment.
func (f namedForm) alone(s string, start, most int) bool {
	end := start
	for end < len(s) && end-start < most && !suspectedSpace(s[end]) && !(s[end] == '\\' && escapedEnd(s, end)) && !(f.within != "" && strings.HasPrefix(s[end:], f.within)) {
		if strings.HasPrefix(s[end:], RedactedToken) {
			end += len(RedactedToken) - 1
		}
		for s[end] == '\\' && end+1 < len(s) && s[end+1] == '\\' {
			end++
		}
		end++
	}
	for end < len(s) && (s[end] == ' ' || s[end] == '\t') {
		end++
	}
	return end == len(s) || s[end] == '\n' || s[end] == '\r' || s[end] == '#' || s[end] == '\\' && escapedEnd(s, end) || f.within != "" && strings.HasPrefix(s[end:], f.within)
}

// namedPartRe is the next part of a list or a form: name=value, name: value.
var namedPartRe = regexp.MustCompile(`^[\w.%\[\]-]+[=:]`)

// goesOn reports whether a password that is alone on its line goes on at next,
// behind a ; < > , or quote, which end a value elsewhere.
func goesOn(s string, c byte, next int) bool {
	more := "!@#$%^*~-"
	if !quoteByte(c) {
		more += "&=+?|:;"
	}
	if next >= len(s) || strings.HasPrefix(s[next:], namedMark) || !wordByte(s[next]) && s[next] < 0x80 && strings.IndexByte(more, s[next]) < 0 && !strings.HasPrefix(s[next:], RedactedToken) {
		return false
	}
	return c != ';' && c != ',' || !namedPartRe.MatchString(s[next:min(len(s), next+namedArgument)])
}

// escapedEnd reports whether the \ at at is the first of an escaped line end,
// quote, space or control character, in text in JSON.
func escapedEnd(s string, at int) bool {
	for at < len(s) && s[at] == '\\' {
		at++
	}
	return at < len(s) && (strings.IndexByte("nrt", s[at]) >= 0 || quoteByte(s[at]) || s[at] == 'u' && escapedEndRe.MatchString(s[at:min(len(s), at+namedEscape)]))
}

// namedEscape is how long an escaped character is at most, with every \ of
// text that was written as JSON three times.
const namedEscape = 12

var (
	escapedOpenRe = regexp.MustCompile(`^(?:(?:\x1b|\\+u001[bB])\[[\d;]*[A-Za-z]|\\+u002[027])+`)
	escapedEndRe  = regexp.MustCompile(`^u00(?:[01][0-9A-Fa-f]|20)`)
	// escapedMarkRe is a quote, & < or > as some write it in JSON, for one the
	// encoder of Go.
	escapedMarkRe = regexp.MustCompile(`^\\+u00(?:2[267]|3[CcEe])`)
)

// escapedMark returns the character that stands escaped at at, and how long it
// is written: the \ itself where it is none of those.
func escapedMark(s string, at int) (mark byte, length int) {
	held := escapedMarkRe.FindString(s[at:min(len(s), at+namedEscape)])
	if held == "" {
		return s[at], 1
	}
	code, _ := strconv.ParseUint(held[len(held)-2:], 16, 8)
	return byte(code), len(held)
}

// opensCall reports whether what stands without quotes from start to end is the
// beginning of a call or an index, whose text in quotes follows it:
// NAME=config.get("password").
func (f namedForm) opensCall(s string, start, end int) bool {
	quote := quoteAt(s, end)
	return quote != "" && quote != f.within && end+len(quote) < len(s) && wordByte(s[end+len(quote)]) && namedOpensRe.MatchString(s[start:end])
}

// holds reports whether value is one, and neither a stand-in for one nor what
// a program or a settings file writes in its place: a reference, a path, the
// name of a thing.
func (f namedForm) holds(value string) bool {
	if strings.Contains(value, namedMark) {
		return false
	}
	if strings.Contains(value, scrubMark) || strings.Contains(value, RedactedToken) {
		// A step before masked it, or a part of it. What is left of it then goes
		// as well, if it was no reference and the like.
		if !holdsText(value) {
			return false
		}
		value = namedMarksRe.ReplaceAllString(value, "a0a0a0a0")
	}
	// NAME=value in capitals is how a secret is given to a program, so what a
	// person may have chosen counts whatever it looks like. Elsewhere a value
	// holds a letter and a digit, since words are as often a type or a message.
	if f.variable && f.is == chosenSecret {
		if len(value) < namedShortestChosen {
			return false
		}
	} else if len(value) < namedShortest || !suspectedLettersAndDigits(namedEscapeRe.ReplaceAllString(value, "")) || strings.ContainsAny(value, " \t\r\n") {
		return false
	}
	if strings.Contains(value, "://") || namedSearchRe.MatchString(value) || !f.quoted && (value[0] == '!' && !f.variable || namedOpenRe.MatchString(value)) {
		return false
	}
	// What a service makes is as often a call or the pattern of a format in the
	// text of a program.
	if f.is != chosenSecret && (namedPatternRe.MatchString(value) || namedCallRe.MatchString(value) || !f.quoted && (namedWordCallRe.MatchString(value) || strings.Contains(value, "),"))) {
		return false
	}
	brackets := strings.ContainsAny(value, "(){}[]<>")
	if len(value) > namedLongestName {
		return !brackets || f.quoted && f.is == chosenSecret
	}
	if suspectedShortenedRe.MatchString(value) || namedStandInRe.MatchString(value) || namedReferenceRe.MatchString(value) || namedFileRe.MatchString(value) ||
		namedRuleRe.MatchString(value) || f.is != chosenSecret && namedPlaceRe.MatchString(value) || namedPath(value) {
		return false
	}
	// NAME=self.password, token: user.token
	if !f.quoted && !f.line && f.within == "" && strings.Contains(value, ".") && namedCodeRe.MatchString(value) && (namesSecret(value) || strings.HasSuffix(value, ".token")) {
		return false
	}
	switch {
	case f.variable:
		return true
	case f.is == bareSecret && (namedWordy(value) || namedThingRe.MatchString(value)), namedVariableRe.MatchString(value):
		return false
	case f.quoted:
		return true
	}
	// A password that has its line may hold a bracket where it reads as no call
	// and no type, nor as a pointer to one.
	code := strings.TrimLeft(value, "&*")
	if brackets && (f.is != chosenSecret || !f.line && f.within == "" || strings.IndexByte("({[<", value[0]) >= 0 || namedCallRe.MatchString(code) || namedWordCallRe.MatchString(code)) {
		return false
	}
	// token = nextToken2(), secret: config.auth2.secret, and a variable that is
	// itself called a key. A name in capitals stands before a value in settings
	// as well, where words are one.
	return !(namedCodeRe.MatchString(value) &&
		(namedWordy(strings.TrimRight(value, "0123456789")) && (!f.capital || strings.Contains(value, ".")) || namesSecret(value)))
}

// holdsText reports whether a letter or a digit stands beside the marks in s.
func holdsText(s string) bool {
	s = namedMarksRe.ReplaceAllString(namedEscapeRe.ReplaceAllString(s, ""), "")
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) })
}

// namedWordy is SuspectedWordy, but for a long part in one case with digits in
// two places or more: a key in base32 or in small letters holds what reads as
// words by chance.
func namedWordy(value string) bool {
	for _, part := range strings.FieldsFunc(value, func(r rune) bool { return strings.ContainsRune("_-./+=", r) }) {
		if len(part) >= 16 && namedOneCaseRe.MatchString(part) {
			return false
		}
	}
	return SuspectedWordy(value)
}

// namesSecret reports whether a value that could be a name of a program is
// one of a secret itself: two words or more, the last of which says so.
func namesSecret(value string) bool {
	is, _ := readSecretName(value)
	last := value[len(value)-1] | 0x20
	return is != notSecret && last >= 'a' && last <= 'z' && len(nameWords(value)) > 1
}

var (
	// namedStandInRe is text that stands for a value rather than being one.
	namedStandInRe = regexp.MustCompile(`(?i)x{4,}|example|change[_-]?me|placeholder|dummy|redacted|your[_-]|\*{3}|\.{3}|…`)
	// namedReferenceRe is where a value is taken from rather than the value: a
	// variable, a template, a call, the address of a thing. $ecr3t!x is no
	// variable to its end. A short hexadecimal number is a constant, and ENC[…]
	// is what SOPS writes for a value it has encrypted.
	namedReferenceRe = regexp.MustCompile(`^(?:\$(?:[{(]|[A-Za-z_]\w*(?:$|[^\w!@#%^*]))|(?:\\+\$|\$\$)\{?[A-Z][A-Z0-9_]*\}?$|[@:]\w*(?i:password|passwd|pwd|secret|token)$|(?:arn|urn):[a-z]|%(?:[({].*[)}]|\w+%$)|<.*>$|[@#]?\{(?:.*\}|$))|\$\{|\$\(|\{\{|^0x[0-9A-Fa-f]{1,16}$|^ENC[\[(]|^(?:process\.env|import\.meta|os\.environ|os\.getenv|secrets|vars|env|inputs)\b[.\[(]|^[A-Za-z_][\w.]*\(\)$`)
	// namedOpenRe is the beginning of a template, which may be cut at a quote in
	// it where the value has none around it.
	namedOpenRe = regexp.MustCompile(`^(?:[@#%]?\{|%\()`)
	// namedSearchRe is what grep and sed look for behind a name: anything (.*),
	// the next name (|NAME=), a pattern of all of it (^…$).
	namedSearchRe = regexp.MustCompile(`^(?:\.[*+]|\\?\|\^?\w+=|\[\^|\^.*\$$)`)
	// namedPatternRe is the pattern of a format: [a-z], \d, {32}.
	namedPatternRe = regexp.MustCompile(`\[\^?\w-\w|\\[dDwWsSbB.]|\{\d+(?:,\d*)?\}|\(\?|^/?\^.*\$/?$|^\[.*\]$`)
	// namedCallRe is a call, an index or a type, whole or up to its bracket, and
	// namedWordCallRe the beginning of one whose name is a word.
	namedCallRe     = regexp.MustCompile(`^[A-Za-z_$][\w.$]*[(\[<{](?:.*[)\]>}][;,?!]*)?$`)
	namedWordCallRe = regexp.MustCompile(`^(?:[\w$]+\??\.)*[A-Za-z_$]?[a-z]{2,}[A-Za-z]*\d{0,3}(?:_\w+)?[(\[<{]|[-=]>`)
	// namedOpensRe is what stands before a text in quotes in a call.
	namedOpensRe = regexp.MustCompile(`^[(\[]*[A-Za-z_][\w.(\[]*[(\[]$`)
	// namedEscapeRe is a character as JSON and the strings of a program write it.
	namedEscapeRe = regexp.MustCompile(`\\+(?:u[0-9A-Fa-f]{4}|x[0-9A-Fa-f]{2}|[nrt/])`)
	// namedMarksRe is what the steps before write in place of a secret.
	namedMarksRe = regexp.MustCompile(scrubMark + `[a-z-]+»|` + regexp.QuoteMeta(RedactedToken))
	// namedRuleRe is what a form asks of a password: required|min:8.
	namedRuleRe = regexp.MustCompile(`^[a-z_]{3,}(?::[\w,./-]+)?(?:\|[a-z_]{3,}(?::[\w,./-]+)?)+$`)
	// namedFileRe is the name of a file that holds a value, and of one with a
	// line in it.
	namedFileRe = regexp.MustCompile(`(?i)\.(?:pem|key|p8|p12|pfx|pub|crt|cer|json|ya?ml|toml|txt|env)$|^[\w./-]+\.[a-z]{1,4}:\d{1,6}(?::\d{1,6})?:?$`)
	// namedPlaceRe is a computer with its port.
	namedPlaceRe = regexp.MustCompile(`^[\w./-]+(?::\d{1,5}){1,2}$`)
	// namedThingRe is the name of a design token or a Kubernetes secret with a
	// short number at its end: gray-900.
	namedThingRe = regexp.MustCompile(`^[a-z]+(?:[-.][a-z]+)*[-.][0-9][a-z0-9]{0,3}$`)
	// namedOneCaseRe is text in one case with digits in two places or more.
	namedOneCaseRe = regexp.MustCompile(`^(?:[A-Z]*[0-9]+[A-Z]+[0-9]+[A-Z][A-Z0-9]*|[a-z]*[0-9]+[a-z]+[0-9]+[a-z][a-z0-9]*)$`)
	// namedAccountRe is the account in the address of a secret at AWS.
	namedAccountRe = regexp.MustCompile(`:\d{12}:$`)
	// namedVariableRe is the name of an environment variable.
	namedVariableRe = regexp.MustCompile(`^[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)*_(?:KEY|TOKEN|SECRET|PASSWORD|PASSWD|PWD|PASS|ID)$`)
	// namedCodeRe is a name of a program, or several with dots between.
	namedCodeRe = regexp.MustCompile(`^[A-Za-z_$][\w$]*(?:[.:]+[A-Za-z_$][\w$]*)*$`)
	// namedDriveRe is the beginning of a path that no base64 begins with.
	namedDriveRe = regexp.MustCompile(`^(?:[A-Za-z]:\\|~[/\\]|\.{1,2}[/\\]|\\\\)`)
)

// namedPath reports whether value is a path. Base64 holds slashes as well, so
// it has to read as one.
func namedPath(value string) bool {
	return namedDriveRe.MatchString(value) || (value[0] == '/' || SuspectedPathLike(value)) && suspectedReadsAsPath(value)
}
