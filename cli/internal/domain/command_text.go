package domain

import (
	"path"
	"strings"
)

// A command's own text can say where it ran. `cd <folder> && git commit -q`
// commits in <folder>, whatever working folder the tool recorded for the
// command, and `git -C <folder> commit` does the same. ReadText reads only
// what the text names literally: a folder built from a substitution, a
// pattern, `~` without the home folder, or a variable the same text did not
// set to a literal value, is never guessed. The part of the command that ran
// there is in no folder. Two forms are read although they are not literal:
// `cd -` and `popd` go back to a folder the same text named, and
// `$(git rev-parse --show-toplevel)` stays in the worktree of the folder it
// runs in.

// CommandCommit is a git command in a command's text that makes commits.
type CommandCommit struct {
	// Folder is the folder git ran in, named literally by the text; empty
	// when the text does not say.
	Folder string
	// Verb is the git command: commit, merge, cherry-pick, revert or am.
	Verb string
	// Subject is the subject of the message the text gives the commit, or
	// empty when the message is not in the text.
	Subject string `json:",omitempty"`
	// MergeOf is the one branch, tag or commit a merge takes Git's own
	// message for, such as "Merge branch 'topic'".
	MergeOf string `json:",omitempty"`
}

// Named reports whether the text gives the commit's message, so that the
// commit can be told by its subject.
func (m CommandCommit) Named() bool { return m.Subject != "" || m.MergeOf != "" }

// Names reports whether the git command, by the message its text gives, can
// have made the commit: the subject is the one the text gives, and a merge
// made a commit of two or more parents. A command whose text gives no
// message names no commit.
func (m CommandCommit) Names(commit RecordedCommit) bool {
	switch {
	case m.Subject != "":
		if commit.Subject != m.Subject {
			return false
		}
	case m.MergeOf != "":
		if !isMergeSubjectOf(commit.Subject, m.MergeOf) {
			return false
		}
	default:
		return false
	}
	// A commit that concludes a merge has two parents as well.
	return m.Verb != "merge" || commit.Parents >= 2
}

// isMergeSubjectOf reports whether subject is the message Git gives a merge
// of ref: "Merge branch 'ref'", or of a remote-tracking branch, a tag or a
// commit, followed by " into <branch>" outside the main branch.
func isMergeSubjectOf(subject, ref string) bool {
	for _, kind := range []string{"branch", "remote-tracking branch", "tag", "commit"} {
		head := "Merge " + kind + " '" + ref + "'"
		if subject == head || strings.HasPrefix(subject, head+" into ") {
			return true
		}
	}
	return false
}

// commandCommitVerbs are the git commands that make commits of their own. A
// rebase is not one of them: the commits it writes are copies of commits
// already made, and are found as copies. Nor is a pull, whose merge commit
// the HEAD log of a worktree that still exists records.
var commandCommitVerbs = map[string]bool{"commit": true, "merge": true, "cherry-pick": true, "revert": true, "am": true}

// ReadText reads the command's own shell text into Moved, Folders and
// Commits. The text is read only from a recorded folder that is an absolute
// path; otherwise the command stays where the tool recorded it.
func (c *RecordedCommand) ReadText(text string) {
	c.ReadTextFrom(text, "")
}

// ReadTextFrom is ReadText for a text whose home folder is known, so that
// `~` and $HOME are read as that folder.
func (c *RecordedCommand) ReadTextFrom(text, home string) {
	c.Moved, c.Folders, c.Commits = false, nil, nil
	if !strings.HasPrefix(c.Folder, "/") || !mayMoveOrCommit(text) {
		return
	}
	start := path.Clean(c.Folder)
	reader := &shellReader{start: start, folder: start, vars: map[string]string{}, stackKnown: true, files: map[string]string{}, functions: map[string]bool{}}
	if strings.HasPrefix(home, "/") {
		reader.home = path.Clean(home)
		reader.vars["HOME"] = reader.home
	}
	reader.read(shellTokens(text))
	c.Commits = reader.commits
	if reader.moved {
		c.Moved, c.Folders = true, reader.folders
	}
}

// MakesCommit reports whether a command's text runs a git command that makes
// a commit.
func MakesCommit(text string) bool {
	command := RecordedCommand{Folder: "/"}
	command.ReadText(text)
	return len(command.Commits) > 0
}

// RanIn returns the folders the command ran in: the recorded folder, unless
// its text moved it.
func (c RecordedCommand) RanIn() []string {
	if c.Moved {
		return c.Folders
	}
	if c.Folder == "" {
		return nil
	}
	return []string{c.Folder}
}

// mayMoveOrCommit is a quick check: a text without these words neither moves
// nor runs git.
func mayMoveOrCommit(text string) bool {
	return strings.Contains(text, "cd") || strings.Contains(text, "git") || strings.Contains(text, "pushd") || strings.Contains(text, "popd")
}

// shellPart is literal text, or a reference to a variable when name is set.
type shellPart struct {
	text, name string
}

// shellWord is one word of a command. opaque marks what cannot be read
// without running anything: a substitution, a pattern, `~user`, a special
// parameter. toplevel marks a word that is only
// $(git rev-parse --show-toplevel).
type shellWord struct {
	parts    []shellPart
	opaque   bool
	quoted   bool
	toplevel bool
	// toplevels counts the $(git rev-parse --show-toplevel) read into the
	// word.
	toplevels int
}

// shellHome is the variable a leading `~` reads.
const shellHome = "HOME"

// hereDocument is the body a << redirection gives its command.
type hereDocument struct {
	delimiter string
	stripTabs bool
	quoted    bool
	body      string
}

// shellToken is a word, or an operator with the file descriptor written
// before it and, for <<, the document it reads.
type shellToken struct {
	op   string
	fd   string
	word shellWord
	doc  *hereDocument
}

// literal is the word's text when it holds no reference at all.
func (w shellWord) literal() (string, bool) {
	if w.opaque || w.toplevel {
		return "", false
	}
	var text strings.Builder
	for _, part := range w.parts {
		if part.name != "" {
			return "", false
		}
		text.WriteString(part.text)
	}
	return text.String(), true
}

// keyword is the word as a reserved word or command name: unquoted and
// literal.
func (w shellWord) keyword() string {
	if w.quoted {
		return ""
	}
	text, _ := w.literal()
	return text
}

var shellOperators = []string{"&&", "&>>", "&>", "&", "||", "|&", "|", ";;&", ";;", ";&", ";", "(", ")", "<<<", "<<-", "<<", "<&", "<>", "<", ">>", ">&", ">|", ">"}

func shellOperatorAt(text string, i int) string {
	for _, candidate := range shellOperators {
		if strings.HasPrefix(text[i:], candidate) {
			return candidate
		}
	}
	return ""
}

// shellTokens splits a command's text into words and operators. A
// here-document's body is read where the shell reads it, after the line that
// names it, and is not words. The split never fails: what it cannot read
// becomes part of an opaque word.
func shellTokens(text string) []shellToken {
	var tokens []shellToken
	var pending []*hereDocument
	operator := func(i int, fd string) int {
		op := shellOperatorAt(text, i)
		i += len(op)
		token := shellToken{op: op, fd: fd}
		if op == "<<" || op == "<<-" {
			for i < len(text) && (text[i] == ' ' || text[i] == '\t') {
				i++
			}
			var delimiter shellWord
			delimiter, i = scanShellWord(text, i)
			doc := &hereDocument{stripTabs: op == "<<-", quoted: delimiter.quoted}
			for _, part := range delimiter.parts {
				if part.name != "" {
					doc.delimiter += "$" + part.name
				} else {
					doc.delimiter += part.text
				}
			}
			token.doc = doc
			pending = append(pending, doc)
		}
		tokens = append(tokens, token)
		return i
	}
	for i := 0; i < len(text); {
		c := text[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case c == '\\' && i+1 < len(text) && text[i+1] == '\n':
			i += 2
		case c == '#':
			for i < len(text) && text[i] != '\n' {
				i++
			}
		case c == '\n':
			tokens = append(tokens, shellToken{op: "\n"})
			i++
			for _, doc := range pending {
				i = readHereDocument(text, i, doc)
			}
			pending = nil
		case (c == '<' || c == '>') && i+1 < len(text) && text[i+1] == '(':
			// A process substitution is a word of its own.
			i = skipParens(text, i+1)
			tokens = append(tokens, shellToken{word: shellWord{opaque: true}})
		case strings.IndexByte("&|;()<>", c) >= 0:
			i = operator(i, "")
		default:
			// Digits written right before a redirection name its file
			// descriptor.
			j := i
			for j < len(text) && text[j] >= '0' && text[j] <= '9' {
				j++
			}
			if j > i && j < len(text) && (text[j] == '<' || text[j] == '>') {
				i = operator(j, text[i:j])
				continue
			}
			var word shellWord
			word, i = scanShellWord(text, i)
			tokens = append(tokens, shellToken{word: word})
		}
	}
	return tokens
}

// readHereDocument reads a body from i up to its delimiter line and returns
// where the text goes on.
func readHereDocument(text string, i int, doc *hereDocument) int {
	var body strings.Builder
	for i < len(text) {
		end := strings.IndexByte(text[i:], '\n')
		line, next := text[i:], len(text)
		if end >= 0 {
			line, next = text[i:i+end], i+end+1
		}
		if doc.stripTabs {
			line = strings.TrimLeft(line, "\t")
		}
		i = next
		if line == doc.delimiter {
			break
		}
		body.WriteString(line)
		body.WriteByte('\n')
	}
	doc.body = body.String()
	return i
}

// scanShellWord reads one word from i and returns it with the position after
// it.
func scanShellWord(text string, i int) (shellWord, int) {
	var word shellWord
	lit := func(s string) {
		if n := len(word.parts); n > 0 && word.parts[n-1].name == "" {
			word.parts[n-1].text += s
			return
		}
		word.parts = append(word.parts, shellPart{text: s})
	}
	start, brace := i, false
	for i < len(text) {
		c := text[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || strings.IndexByte("&|;()<>", c) >= 0 {
			break
		}
		switch c {
		case '\\':
			switch {
			case i+1 >= len(text):
				lit("\\")
			case text[i+1] != '\n':
				lit(text[i+1 : i+2])
			}
			i += 2
		case '\'':
			word.quoted = true
			end := strings.IndexByte(text[i+1:], '\'')
			if end < 0 {
				lit(text[i+1:])
				i = len(text)
			} else {
				lit(text[i+1 : i+1+end])
				i += end + 2
			}
		case '"':
			word.quoted = true
			i = scanDoubleQuoted(text, i+1, &word, lit)
		case '$':
			i = scanDollar(text, i, &word, false, lit)
		case '`':
			word.opaque = true
			i = skipBackquoted(text, i+1)
		case '*', '?', '[':
			word.opaque = true
			lit(text[i : i+1])
			i++
		case '~':
			if i == start || text[i-1] == '=' || text[i-1] == ':' {
				// `~` alone or before a slash is the home folder; `~user`,
				// `~+` and `~-` are not read.
				if i+1 == len(text) || strings.IndexByte("/ \t\r\n&|;()<>:", text[i+1]) >= 0 {
					word.parts = append(word.parts, shellPart{name: shellHome})
				} else {
					word.opaque = true
					lit("~")
				}
				i++
				continue
			}
			lit("~")
			i++
		case '{':
			brace = true
			lit("{")
			i++
		default:
			lit(text[i : i+1])
			i++
		}
	}
	if brace {
		if text, ok := word.literal(); !ok || text != "{" {
			// A brace expansion makes several words of one.
			word.opaque = true
		}
	}
	if word.toplevels > 0 {
		// Only a word that is nothing but the top of the worktree is read.
		if word.toplevels == 1 && len(word.parts) == 0 && !word.opaque {
			word.toplevel = true
		} else {
			word.opaque = true
		}
	}
	return word, i
}

func scanDoubleQuoted(text string, i int, word *shellWord, lit func(string)) int {
	for i < len(text) {
		switch text[i] {
		case '"':
			return i + 1
		case '\\':
			if i+1 < len(text) && strings.IndexByte("$`\"\\\n", text[i+1]) >= 0 {
				if text[i+1] != '\n' {
					lit(text[i+1 : i+2])
				}
				i += 2
				continue
			}
			lit("\\")
			i++
		case '$':
			i = scanDollar(text, i, word, true, lit)
		case '`':
			word.opaque = true
			i = skipBackquoted(text, i+1)
		default:
			lit(text[i : i+1])
			i++
		}
	}
	return i
}

func isShellNameStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isShellName(s string) bool {
	if s == "" || !isShellNameStart(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !isShellNameStart(s[i]) && !(s[i] >= '0' && s[i] <= '9') {
			return false
		}
	}
	return true
}

// scanDollar reads what the $ at i starts.
func scanDollar(text string, i int, word *shellWord, inDouble bool, lit func(string)) int {
	if i+1 >= len(text) {
		lit("$")
		return i + 1
	}
	next := text[i+1]
	switch {
	case next == '(':
		if body, end, readable, ok := scanCatSubstitution(text, i+2); ok {
			// $(cat <<'EOF' ... EOF), the message of many a commit.
			if readable {
				lit(strings.TrimRight(body, "\n"))
			} else {
				word.opaque = true
			}
			return end
		}
		end := skipParens(text, i+1)
		if inner := text[i+2 : max(i+2, end-1)]; strings.Join(strings.Fields(inner), " ") == "git rev-parse --show-toplevel" {
			word.toplevels++
			return end
		}
		word.opaque = true
		return end
	case next == '{':
		end := strings.IndexByte(text[i+2:], '}')
		if end < 0 {
			word.opaque = true
			return len(text)
		}
		if name := text[i+2 : i+2+end]; isShellName(name) {
			word.parts = append(word.parts, shellPart{name: name})
		} else {
			word.opaque = true
		}
		return i + 3 + end
	case next == '\'' && !inDouble:
		word.opaque = true
		for j := i + 2; j < len(text); j++ {
			if text[j] == '\\' {
				j++
				continue
			}
			if text[j] == '\'' {
				return j + 1
			}
		}
		return len(text)
	case next == '"' && !inDouble:
		word.quoted = true
		return scanDoubleQuoted(text, i+2, word, lit)
	case isShellNameStart(next):
		j := i + 2
		for j < len(text) && (isShellNameStart(text[j]) || (text[j] >= '0' && text[j] <= '9')) {
			j++
		}
		word.parts = append(word.parts, shellPart{name: text[i+1 : j]})
		return j
	case (next >= '0' && next <= '9') || strings.IndexByte("@*#?$!-", next) >= 0:
		word.opaque = true
		return i + 2
	}
	lit("$")
	return i + 1
}

// scanCatSubstitution reads, from i right after `$(`, a substitution that is
// only `cat <<DELIM` and its here-document: the body, the position after the
// closing parenthesis, and whether the body is the text itself (a quoted
// delimiter, or nothing the shell expands). ok is false for anything else.
func scanCatSubstitution(text string, i int) (body string, end int, readable, ok bool) {
	skip := func(at int, set string) int {
		for at < len(text) && strings.IndexByte(set, text[at]) >= 0 {
			at++
		}
		return at
	}
	i = skip(i, " \t")
	if !strings.HasPrefix(text[i:], "cat") {
		return "", 0, false, false
	}
	i = skip(i+len("cat"), " \t")
	if !strings.HasPrefix(text[i:], "<<") || strings.HasPrefix(text[i:], "<<<") {
		return "", 0, false, false
	}
	i += len("<<")
	doc := &hereDocument{}
	if i < len(text) && text[i] == '-' {
		doc.stripTabs = true
		i++
	}
	i = skip(i, " \t")
	delimiter, after := scanShellWord(text, i)
	name, literal := delimiter.literal()
	if !literal || name == "" {
		return "", 0, false, false
	}
	doc.delimiter, doc.quoted = name, delimiter.quoted
	// Nothing else may follow on the line that names the document.
	i = skip(after, " \t\r")
	if i >= len(text) || text[i] != '\n' {
		return "", 0, false, false
	}
	i = readHereDocument(text, i+1, doc)
	i = skip(i, " \t\r\n")
	if i >= len(text) || text[i] != ')' {
		return "", 0, false, false
	}
	return doc.body, i + 1, doc.quoted || !strings.ContainsAny(doc.body, "$`\\"), true
}

// skipParens returns the position after the parenthesis that closes the one
// at i, reading quotes and nested substitutions on the way.
func skipParens(text string, i int) int {
	depth := 0
	var discard shellWord
	ignore := func(string) {}
	for i < len(text) {
		switch text[i] {
		case '\\':
			i += 2
			continue
		case '\'':
			end := strings.IndexByte(text[i+1:], '\'')
			if end < 0 {
				return len(text)
			}
			i += end + 2
			continue
		case '"':
			i = scanDoubleQuoted(text, i+1, &discard, ignore)
			continue
		case '`':
			i = skipBackquoted(text, i+1)
			continue
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
		i++
	}
	return len(text)
}

func skipBackquoted(text string, i int) int {
	for i < len(text) {
		switch text[i] {
		case '\\':
			i += 2
			continue
		case '`':
			return i + 1
		}
		i++
	}
	return len(text)
}

// shellReader follows a command's text from one simple command to the next.
type shellReader struct {
	start string
	// folder is where the next simple command runs; empty when the text does
	// not say.
	folder string
	vars   map[string]string
	// home is the home folder, when known.
	home string
	// oldpwd is the folder `cd -` goes back to, and stack the folders pushd
	// put aside, the last on top; empty, or an empty entry, when the text
	// does not say. stackKnown is unset once the stack is not followed.
	oldpwd     string
	stack      []string
	stackKnown bool
	// files are the files the text wrote from a here-document, by folder,
	// with what it wrote: a message file `git commit -F` reads.
	files map[string]string
	// scratch are the repositories the text made with git init or git
	// clone; afterInit is set once it made one, and initUnknown once it made
	// one in a folder it does not name. A commit in such a repository is not
	// one of the repository's own.
	scratch     []string
	afterInit   bool
	initUnknown bool
	// gitElsewhere is set once the text pointed git at another repository
	// through GIT_DIR or GIT_WORK_TREE.
	gitElsewhere bool
	// depth counts the compound commands (if, while, until, for, case or a
	// group) the reader is in: what changes the folder or a variable in one
	// may not have run, or may have run more than once.
	depth int
	// functions are the functions the text defined. awaitBody is set after
	// a definition's name, until its body starts, and defining counts the
	// braces open in a body being passed over.
	functions map[string]bool
	awaitBody bool
	defining  int
	list      shellList
	saved     []shellSaved
	// What was read: whether any part ran outside start, the folders the
	// parts ran in, and the commit-making git commands.
	moved   bool
	folders []string
	commits []CommandCommit
}

// shellList is the and-or list being read: how many of its parts came
// before, whether one changed folder, and what its later parts changed only
// if the earlier ones succeeded.
type shellList struct {
	element  int
	changed  bool
	unsureCd bool
	names    []string
	unsure   []string
}

// shellSaved is the state a subshell starts from and gives back.
type shellSaved struct {
	folder       string
	vars         map[string]string
	gitElsewhere bool
	depth        int
	list         shellList
	oldpwd       string
	stack        []string
	stackKnown   bool
}

type shellRedirect struct {
	op, fd string
	target shellWord
	doc    *hereDocument
}

type shellSimple struct {
	words   []shellWord
	redirs  []shellRedirect
	waiting bool
}

func (s shellSimple) empty() bool { return len(s.words) == 0 && len(s.redirs) == 0 }

func (r *shellReader) read(tokens []shellToken) {
	prev := ";"
	var command shellSimple
	inCase := 0
	for index := 0; index < len(tokens); index++ {
		token := tokens[index]
		if inCase > 0 {
			// The patterns of a case read like subshells. Its branches are
			// passed over, and nothing is known after it.
			switch token.word.keyword() {
			case "case":
				inCase++
			case "esac":
				if inCase--; inCase == 0 && r.defining == 0 {
					r.unknown()
					r.forgetVars()
				}
			}
			continue
		}
		switch token.op {
		case "":
			if command.waiting {
				command.redirs[len(command.redirs)-1].target = token.word
				command.waiting = false
				continue
			}
			if len(command.words) == 0 && token.word.keyword() == "case" {
				inCase = 1
				continue
			}
			command.words = append(command.words, token.word)
			continue
		case "<", ">", ">>", ">|", "<>", "<&", ">&", "&>", "&>>", "<<<":
			command.redirs = append(command.redirs, shellRedirect{op: token.op, fd: token.fd})
			command.waiting = true
			continue
		case "<<", "<<-":
			command.redirs = append(command.redirs, shellRedirect{op: token.op, fd: token.fd, doc: token.doc})
			continue
		case "\n":
			if command.empty() && (prev == "&&" || prev == "||" || prev == "|" || prev == "|&") {
				// The list goes on on the next line.
				continue
			}
		case "(":
			definition := len(command.words) == 1 || (len(command.words) == 2 && command.words[0].keyword() == "function")
			if definition && len(command.redirs) == 0 && index+1 < len(tokens) && tokens[index+1].op == ")" {
				// A function definition: its body is the compound command
				// that follows, which does not run here.
				r.define(command.words[len(command.words)-1].keyword())
				r.awaitBody = true
				command = shellSimple{}
				index++
				continue
			}
			r.run(command, prev, "(")
			command = shellSimple{}
			r.push()
			prev = ";"
			continue
		case ")":
			r.run(command, prev, ")")
			command = shellSimple{}
			r.endList(")")
			r.pop()
			prev = ")"
			continue
		}
		r.run(command, prev, token.op)
		command = shellSimple{}
		r.endList(token.op)
		prev = token.op
	}
	r.run(command, prev, "")
}

// endList goes on after an operator: && and || go on with the same and-or
// list, a pipe with the same part of it, and the others end it.
func (r *shellReader) endList(op string) {
	switch op {
	case "&&", "||":
		r.list.element++
		return
	case "|", "|&":
		return
	}
	names := r.list.unsure
	if op == "&" {
		// A list run in the background changes nothing here.
		names = r.list.names
	}
	if r.list.unsureCd || (op == "&" && r.list.changed) {
		r.unknown()
	}
	for _, name := range names {
		delete(r.vars, name)
	}
	r.list = shellList{}
}

func (r *shellReader) push() {
	vars := make(map[string]string, len(r.vars))
	for name, value := range r.vars {
		vars[name] = value
	}
	r.saved = append(r.saved, shellSaved{folder: r.folder, vars: r.vars, gitElsewhere: r.gitElsewhere, depth: r.depth, list: r.list,
		oldpwd: r.oldpwd, stack: append([]string(nil), r.stack...), stackKnown: r.stackKnown})
	r.vars, r.list = vars, shellList{}
}

func (r *shellReader) pop() {
	if len(r.saved) == 0 {
		r.unknown()
		return
	}
	saved := r.saved[len(r.saved)-1]
	r.saved = r.saved[:len(r.saved)-1]
	r.folder, r.vars, r.gitElsewhere, r.depth, r.list = saved.folder, saved.vars, saved.gitElsewhere, saved.depth, saved.list
	r.oldpwd, r.stack, r.stackKnown = saved.oldpwd, saved.stack, saved.stackKnown
}

// unknown leaves the folder unknown, and with it the folders cd - and popd
// go back to.
func (r *shellReader) unknown() {
	if r.folder != "" {
		r.folder, r.moved = "", true
	}
	r.oldpwd, r.stack, r.stackKnown = "", nil, false
}

// ranIn notes that a simple command ran in folder; an unknown folder is in
// none of them.
func (r *shellReader) ranIn(folder string) {
	if folder != r.start {
		r.moved = true
	}
	if folder == "" {
		return
	}
	for _, known := range r.folders {
		if known == folder {
			return
		}
	}
	r.folders = append(r.folders, folder)
}

func (r *shellReader) expand(word shellWord) (string, bool) {
	if word.opaque {
		return "", false
	}
	var text strings.Builder
	for _, part := range word.parts {
		if part.name == "" {
			text.WriteString(part.text)
			continue
		}
		value, known := r.vars[part.name]
		if !known {
			return "", false
		}
		text.WriteString(value)
	}
	return text.String(), true
}

// resolveFolder gives the folder dir names from folder, or empty when it
// cannot.
func resolveFolder(folder, dir string) string {
	if strings.HasPrefix(dir, "/") {
		return path.Clean(dir)
	}
	if folder == "" || dir == "" {
		return ""
	}
	return path.Join(folder, dir)
}

// shellAssignment splits NAME=value. A value the text does not spell out,
// such as a substitution, still assigns: it leaves the variable unknown.
func shellAssignment(word shellWord) (string, shellWord, bool) {
	if len(word.parts) == 0 || word.parts[0].name != "" {
		return "", shellWord{}, false
	}
	first := word.parts[0].text
	equals := strings.IndexByte(first, '=')
	if equals <= 0 || !isShellName(first[:equals]) {
		return "", shellWord{}, false
	}
	value := shellWord{quoted: word.quoted, opaque: word.opaque}
	if rest := first[equals+1:]; rest != "" {
		value.parts = append(value.parts, shellPart{text: rest})
	}
	value.parts = append(value.parts, word.parts[1:]...)
	return first[:equals], value, true
}

// sure reports whether what a simple command changes surely holds for the
// rest of its list: it is not in a compound command, after ||, in a pipe or
// in the background.
func (r *shellReader) sure(prev, end string) bool {
	return r.depth == 0 && prev != "||" && prev != "|" && prev != "|&" && end != "|" && end != "|&" && end != "&"
}

func (r *shellReader) assign(name string, value shellWord, prev, end string) {
	if name == "GIT_DIR" || name == "GIT_WORK_TREE" {
		r.gitElsewhere = true
	}
	expanded, known := r.expand(value)
	if !known || !r.sure(prev, end) {
		delete(r.vars, name)
		return
	}
	r.vars[name] = expanded
	r.list.names = append(r.list.names, name)
	if r.list.element > 0 {
		r.list.unsure = append(r.list.unsure, name)
	}
}

func (r *shellReader) run(command shellSimple, prev, end string) {
	words := command.words
	if r.skipsDefinition(words) {
		return
	}
reserved:
	for len(words) > 0 {
		switch words[0].keyword() {
		case "!", "time", "then", "else", "elif", "do":
			words = words[1:]
		case "if", "while", "until", "{":
			r.depth++
			words = words[1:]
		case "fi", "done", "}":
			if r.depth > 0 {
				r.depth--
			}
			words = words[1:]
		case "for", "select":
			r.depth++
			if len(words) > 1 {
				delete(r.vars, words[1].keyword())
			}
			return
		case "function":
			// `function NAME { ... }` defines a function; its body does not
			// run here.
			if len(words) > 1 {
				r.define(words[1].keyword())
			}
			r.awaitBody = true
			for _, word := range words[1:] {
				if word.keyword() == "{" {
					r.awaitBody, r.defining = false, 1
					break
				}
			}
			return
		default:
			break reserved
		}
	}
	var env []string
	for len(words) > 0 {
		name, value, ok := shellAssignment(words[0])
		if !ok {
			break
		}
		if len(words) == 1 {
			r.assign(name, value, prev, end)
			return
		}
		env = append(env, name)
		words = words[1:]
	}
prefixes:
	for len(words) > 0 {
		switch words[0].keyword() {
		case "command", "builtin", "exec", "nohup":
			words = words[1:]
		case "env":
			words = words[1:]
			for len(words) > 0 {
				if option, _ := words[0].literal(); strings.HasPrefix(option, "-") {
					words = words[1:]
					continue
				}
				name, _, ok := shellAssignment(words[0])
				if !ok {
					break
				}
				env = append(env, name)
				words = words[1:]
			}
		default:
			break prefixes
		}
	}
	if len(words) == 0 {
		return
	}
	if r.functions[words[0].keyword()] {
		// What a function does when it is called is not followed.
		r.ranIn(r.folder)
		r.unknown()
		r.forgetVars()
		return
	}
	r.writes(words, command.redirs)
	switch name := words[0].keyword(); {
	case name == "cd" || name == "pushd" || name == "popd":
		r.cd(name, words[1:], prev, end)
	case name == "export" || name == "declare" || name == "typeset" || name == "local" || name == "readonly":
		for _, word := range words[1:] {
			if variable, value, ok := shellAssignment(word); ok {
				r.assign(variable, value, prev, end)
			}
		}
	case name == "unset" || name == "read" || name == "mapfile" || name == "readarray":
		for _, word := range words[1:] {
			delete(r.vars, word.keyword())
		}
	case name == "source" || name == "." || name == "eval":
		r.ranIn(r.folder)
		r.unknown()
		r.forgetVars()
	case name == "git" || strings.HasSuffix(name, "/git"):
		elsewhere := r.gitElsewhere
		for _, variable := range env {
			elsewhere = elsewhere || variable == "GIT_DIR" || variable == "GIT_WORK_TREE"
		}
		r.git(words[1:], command.redirs, elsewhere)
	default:
		r.ranIn(r.folder)
	}
}

// define notes a function the text defines.
func (r *shellReader) define(name string) {
	if name != "" {
		r.functions[name] = true
	}
}

// skipsDefinition passes over the body of a function being defined, which
// does not run here: a { ... } group up to the brace that closes it.
func (r *shellReader) skipsDefinition(words []shellWord) bool {
	if len(words) == 0 {
		return r.awaitBody || r.defining > 0
	}
	first := words[0].keyword()
	if r.awaitBody {
		r.awaitBody = false
		if first != "{" {
			// A body of another form is read as it comes.
			return false
		}
		r.defining = 1
		return true
	}
	switch {
	case r.defining == 0:
		return false
	case first == "{":
		r.defining++
	case first == "}":
		r.defining--
	}
	return true
}

// forgetVars forgets every variable but the home folder.
func (r *shellReader) forgetVars() {
	r.vars = map[string]string{}
	if r.home != "" {
		r.vars[shellHome] = r.home
	}
}

// cd follows cd, pushd and popd. `cd -` goes back to the folder the last cd
// left, pushd puts the folder it leaves on the stack and popd takes the top
// one back; a folder the text did not name leaves the folder unknown.
func (r *shellReader) cd(name string, args []shellWord, prev, end string) {
	for len(args) > 0 {
		option := args[0].keyword()
		if option == "--" {
			args = args[1:]
			break
		}
		if option != "-L" && option != "-P" && option != "-e" && option != "-@" {
			break
		}
		args = args[1:]
	}
	if !r.sure(prev, end) {
		r.unknown()
		return
	}
	first := ""
	if len(args) > 0 {
		first, _ = args[0].literal()
	}
	var dir string
	switch {
	case len(args) > 0 && args[0].toplevel:
		// The top of the worktree the folder is in: the same worktree.
		if r.folder == "" {
			r.unknown()
		}
		return
	case len(args) > 0 && (name == "popd" || first != "-" && strings.HasPrefix(first, "-") || name == "pushd" && strings.HasPrefix(first, "+")):
		// popd with an argument, and pushd +N, -N or -n, turn the stack;
		// any other option is not read.
		r.unknown()
		return
	case name == "popd":
		if !r.stackKnown || len(r.stack) == 0 {
			r.unknown()
			return
		}
		dir = r.stack[len(r.stack)-1]
		r.stack = r.stack[:len(r.stack)-1]
	case name == "pushd" && len(args) == 0:
		// pushd alone swaps the folder with the top of the stack.
		if !r.stackKnown || len(r.stack) == 0 {
			r.unknown()
			return
		}
		dir, r.stack[len(r.stack)-1] = r.stack[len(r.stack)-1], r.folder
	case len(args) == 0:
		dir = r.home
	case name == "cd" && first == "-":
		dir = r.oldpwd
	default:
		expanded, known := r.expand(args[0])
		if !known || strings.HasPrefix(expanded, "-") {
			r.unknown()
			return
		}
		dir = resolveFolder(r.folder, expanded)
		if name == "pushd" {
			r.stack = append(r.stack, r.folder)
		}
	}
	if dir == "" {
		r.unknown()
		return
	}
	r.oldpwd, r.folder = r.folder, dir
	if dir != r.start {
		r.moved = true
	}
	r.list.changed = true
	if r.list.element > 0 {
		r.list.unsureCd = true
	}
}

// writes follows the files a simple command writes by redirection: `cat`
// that copies a here-document or here-string to a file the text names
// writes what it reads, and anything else leaves a file it writes unknown.
func (r *shellReader) writes(words []shellWord, redirs []shellRedirect) {
	for index, redirect := range redirs {
		if redirect.fd != "" && redirect.fd != "1" {
			continue
		}
		var truncates bool
		switch redirect.op {
		case ">", ">|":
			truncates = true
		case ">>", "&>", "&>>":
		default:
			continue
		}
		target, known := r.expand(redirect.target)
		file := resolveFolder(r.folder, target)
		if !known || file == "" {
			continue
		}
		delete(r.files, file)
		// Only the last output redirection gets the output.
		last := true
		for _, later := range redirs[index+1:] {
			if (later.fd == "" || later.fd == "1") && (later.op == ">" || later.op == ">|" || later.op == ">>" || later.op == "&>" || later.op == "&>>") {
				last = false
			}
		}
		if !truncates || !last || len(words) != 1 || words[0].keyword() != "cat" || r.depth > 0 {
			continue
		}
		if body, readable := r.stdinText(redirs); readable {
			r.files[file] = body
		}
	}
}

// gitGlobalFlags are git's options before the command that take no value.
var gitGlobalFlags = map[string]bool{"-p": true, "-P": true, "--paginate": true, "--no-pager": true, "--no-replace-objects": true,
	"--literal-pathspecs": true, "--glob-pathspecs": true, "--noglob-pathspecs": true, "--icase-pathspecs": true,
	"--no-optional-locks": true, "--no-advice": true}

func (r *shellReader) git(args []shellWord, redirs []shellRedirect, elsewhere bool) {
	folder, verb := r.folder, ""
options:
	for len(args) > 0 {
		option, known := args[0].literal()
		switch {
		case !known:
			r.ranIn(folder)
			return
		case option == "-C":
			if len(args) < 2 {
				return
			}
			if !args[1].toplevel {
				// The top of the worktree stays in the same worktree.
				dir, known := r.expand(args[1])
				if !known {
					dir = ""
				}
				folder = resolveFolder(folder, dir)
			}
			args = args[2:]
		case option == "-c" || option == "--namespace" || option == "--config-env":
			if len(args) < 2 {
				return
			}
			args = args[2:]
		case option == "--bare" || strings.HasPrefix(option, "--git-dir") || strings.HasPrefix(option, "--work-tree"):
			elsewhere = true
			if option != "--bare" && !strings.Contains(option, "=") && len(args) > 1 {
				args = args[1:]
			}
			args = args[1:]
		case gitGlobalFlags[option] || (strings.HasPrefix(option, "--") && strings.Contains(option, "=")):
			args = args[1:]
		case strings.HasPrefix(option, "-"):
			// --version, --help and options this reader does not know: no
			// command is read.
			r.ranIn(folder)
			return
		default:
			verb, args = option, args[1:]
			break options
		}
	}
	if elsewhere {
		// Git was pointed at another repository: what it commits is not
		// read.
		r.ranIn("")
		return
	}
	r.ranIn(folder)
	if verb == "init" || verb == "clone" {
		r.made(verb, folder, args)
		return
	}
	if !commandCommitVerbs[verb] || r.initUnknown || (folder == "" && r.afterInit) || r.inScratch(folder) {
		return
	}
	if makes, subject, mergeOf := r.gitMakes(verb, folder, args, redirs); makes {
		r.commits = append(r.commits, CommandCommit{Folder: folder, Verb: verb, Subject: subject, MergeOf: mergeOf})
	}
}

// gitNewRepositoryOptions are the options of git init and git clone that
// take a separate value.
var gitNewRepositoryOptions = map[string]bool{"-b": true, "--initial-branch": true, "--template": true, "--separate-git-dir": true,
	"--object-format": true, "--ref-format": true, "--branch": true, "-o": true, "--origin": true, "-u": true, "--upload-pack": true,
	"--depth": true, "--reference": true, "--reference-if-able": true, "-c": true, "--config": true, "--filter": true,
	"--shallow-since": true, "--shallow-exclude": true, "-j": true, "--jobs": true, "--bundle-uri": true, "--server-option": true,
	"--revision": true}

// made notes the repository a git init or git clone in folder made.
func (r *shellReader) made(verb, folder string, args []shellWord) {
	r.afterInit = true
	var positionals []string
	for index := 0; index < len(args); index++ {
		value, known := r.expand(args[index])
		switch {
		case !known:
			r.initUnknown = true
			return
		case value == "--":
			for _, rest := range args[index+1:] {
				value, known := r.expand(rest)
				if !known {
					r.initUnknown = true
					return
				}
				positionals = append(positionals, value)
			}
			index = len(args)
		case gitNewRepositoryOptions[value]:
			index++
		case strings.HasPrefix(value, "-"):
		default:
			positionals = append(positionals, value)
		}
	}
	dir := ""
	switch {
	case verb == "init" && len(positionals) == 0:
		dir = folder
	case verb == "init":
		dir = resolveFolder(folder, positionals[0])
	case len(positionals) >= 2:
		dir = resolveFolder(folder, positionals[1])
	case len(positionals) == 1:
		// The folder git names after the repository.
		name := strings.TrimSuffix(strings.TrimRight(positionals[0], "/"), "/.git")
		name = strings.TrimSuffix(name[strings.LastIndexAny(name, "/:")+1:], ".git")
		if name != "" {
			dir = resolveFolder(folder, name)
		}
	}
	if dir == "" {
		r.initUnknown = true
		return
	}
	r.scratch = append(r.scratch, dir)
}

// inScratch reports whether folder is in a repository the text made.
func (r *shellReader) inScratch(folder string) bool {
	for _, dir := range r.scratch {
		if folder == dir || strings.HasPrefix(folder, dir+"/") {
			return true
		}
	}
	return false
}

// stdinText is the input a command reads when its text gives it: the last
// input redirection, when that is a here-document or a here-string.
func (r *shellReader) stdinText(redirs []shellRedirect) (string, bool) {
	for index := len(redirs) - 1; index >= 0; index-- {
		redirect := redirs[index]
		if redirect.fd != "" && redirect.fd != "0" {
			continue
		}
		switch redirect.op {
		case "<<", "<<-":
			body := redirect.doc.body
			if !redirect.doc.quoted && strings.ContainsAny(body, "$`\\") {
				return "", false
			}
			return body, true
		case "<<<":
			value, known := r.expand(redirect.target)
			return value + "\n", known
		case "<", "<>", "<&":
			return "", false
		}
	}
	return "", false
}

// gitCommitOptions is what a commit-making git command's options read as:
// the options that take a separate value, the ones that make it make
// nothing, and its short options that take a value, among them the message
// and the message file.
type gitCommitOptions struct {
	valued, none             map[string]bool
	short                    string
	shortMessage, shortFile  byte
	messages, reusedMessages bool
}

var gitCommitVerbOptions = map[string]gitCommitOptions{
	"commit": {valued: map[string]bool{"--author": true, "--date": true, "--trailer": true, "--pathspec-from-file": true, "--cleanup": true,
		"--reuse-message": true, "--reedit-message": true, "--fixup": true, "--squash": true, "--template": true},
		none:  map[string]bool{"--dry-run": true, "-h": true},
		short: "mFCct", shortMessage: 'm', shortFile: 'F', messages: true, reusedMessages: true},
	"merge": {valued: map[string]bool{"--strategy": true, "--strategy-option": true, "--into-name": true, "--cleanup": true},
		none:  map[string]bool{"--squash": true, "--no-commit": true, "--abort": true, "--quit": true, "--ff-only": true, "-h": true},
		short: "mFsX", shortMessage: 'm', shortFile: 'F', messages: true},
	"cherry-pick": {valued: map[string]bool{"--mainline": true, "--strategy": true, "--strategy-option": true, "--cleanup": true},
		none:  map[string]bool{"-n": true, "--no-commit": true, "--abort": true, "--quit": true, "-h": true},
		short: "msX"},
	"revert": {valued: map[string]bool{"--mainline": true, "--strategy": true, "--strategy-option": true, "--cleanup": true},
		none:  map[string]bool{"-n": true, "--no-commit": true, "--abort": true, "--quit": true, "-h": true},
		short: "msX"},
	"am": {valued: map[string]bool{"--directory": true, "--exclude": true, "--include": true, "--patch-format": true, "--resolvemsg": true, "--quoted-cr": true},
		none:  map[string]bool{"--abort": true, "--quit": true, "--show-current-patch": true, "-h": true},
		short: "Cp"},
}

// gitMakes reads the options of a commit-making git command run in folder:
// whether it makes a commit, the subject of the message the text gives that
// commit, when the text gives it, and for a merge that takes Git's own
// message, the one branch, tag or commit it merges.
func (r *shellReader) gitMakes(verb, folder string, args []shellWord, redirs []shellRedirect) (bool, string, string) {
	options := gitCommitVerbOptions[verb]
	var paragraphs, refs []string
	given, known := false, true
	message := func(value shellWord, file bool) {
		given = true
		text, ok := r.expand(value)
		if ok && file {
			if text == "-" {
				text, ok = r.stdinText(redirs)
			} else {
				// A message file the same text wrote from a here-document.
				text, ok = r.files[resolveFolder(folder, text)]
			}
		}
		if ok {
			paragraphs = append(paragraphs, text)
		} else {
			known = false
		}
	}
	for index := 0; index < len(args); index++ {
		option, literal := args[index].literal()
		if !literal {
			// A word the text does not spell out can be any option.
			known = false
			continue
		}
		if option == "--" {
			break
		}
		if options.none[option] {
			return false, "", ""
		}
		next := func() (shellWord, bool) {
			if index+1 >= len(args) {
				return shellWord{}, false
			}
			index++
			return args[index], true
		}
		name, inline, hasInline := strings.Cut(option, "=")
		switch {
		case options.messages && (name == "--message" || name == "--file"):
			if hasInline {
				message(shellWord{parts: []shellPart{{text: inline}}}, name == "--file")
			} else if word, ok := next(); ok {
				message(word, name == "--file")
			}
		case option == "-e" || option == "--edit" || option == "--continue" || (options.reusedMessages && options.valued[name] && name != "--author" &&
			name != "--date" && name != "--trailer" && name != "--pathspec-from-file") || name == "--cleanup":
			// The message is edited, taken from elsewhere or cleaned up
			// another way.
			known = false
			if options.valued[name] && !hasInline {
				next()
			}
		case options.valued[name]:
			if !hasInline {
				next()
			}
		case strings.HasPrefix(option, "--"):
		case !strings.HasPrefix(option, "-"):
			refs = append(refs, option)
		case len(option) > 1:
		cluster:
			for at := 1; at < len(option); at++ {
				flag := option[at]
				if strings.IndexByte(options.short, flag) < 0 {
					switch flag {
					case 'e':
						known = false
					case 'n':
						if verb == "cherry-pick" || verb == "revert" {
							return false, "", ""
						}
					case 'S', 'u':
						// Its optional value is written right after it.
						break cluster
					}
					continue
				}
				var value shellWord
				if at+1 < len(option) {
					value = shellWord{parts: []shellPart{{text: option[at+1:]}}}
				} else if word, ok := next(); ok {
					value = word
				} else {
					break cluster
				}
				switch {
				case options.messages && flag == options.shortMessage:
					message(value, false)
				case options.messages && flag == options.shortFile:
					message(value, true)
				case options.reusedMessages:
					known = false
				}
				break cluster
			}
		}
	}
	switch {
	case !options.messages || !known:
		return true, "", ""
	case !given:
		if verb == "merge" && len(refs) == 1 {
			return true, "", refs[0]
		}
		return true, "", ""
	}
	return true, messageSubject(strings.Join(paragraphs, "\n\n")), ""
}

// messageSubject is what Git shows as a message's subject: its first
// paragraph on one line, after the whitespace clean-up Git gives a message
// it does not edit. A message whose clean-up depends on settings gives none.
func messageSubject(message string) string {
	var lines []string
	for _, line := range strings.Split(message, "\n") {
		line = strings.TrimRight(line, " \t\r")
		if line == "" {
			if len(lines) > 0 {
				break
			}
			continue
		}
		if strings.HasPrefix(line, "#") {
			return ""
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, " ")
}
