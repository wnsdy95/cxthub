package capture

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
)

// SecretsFile is a file in the repo root containing a list of secret values. One value per line (e.g., values from .env). Lines starting with '#' and empty lines are ignored. This file is excluded from git (.git/info/exclude) and from both sides of the context.
const SecretsFile = ".cxtsecrets"

// RedactedToken is the default string used to replace secrets (user policy text). It can be customized via repo settings (secrets.redact / secrets.minlen — cxt config).
const RedactedToken = "{this is deleted by security policy}"

// ScrubOptions is a masking policy. The loader (LoadScrubOptions) injects it from the side that knows remotecfg (main) — capture does not depend on remotecfg (to prevent circular dependencies).
type ScrubOptions struct {
	Redact string    // Replacement text ("": RedactedToken)
	MinLen int       // Minimum length (0 = 4)
	Tier   ScrubTier // Pattern scrub tier (off|standard|strict, "" = standard)
	// PeerStubs keeps a message from another Claude session as a one-line
	// stub that names the session, in place of its words
	// (segments.peer_messages off). It is part of the policy's fingerprint
	// only when set, so the default leaves the fingerprint as it was.
	PeerStubs bool `json:",omitempty"`
	// KeepLocalPaths uploads paths as the tools wrote them, home folder and
	// all (segments.hide_paths off). It is part of the policy's fingerprint
	// only when set, as PeerStubs is.
	KeepLocalPaths bool `json:",omitempty"`
	// Suspected is secrets.suspected (SuspectedAsk, or off). It is no part of
	// the policy's fingerprint: what was uploaded before it was turned on is
	// not built again, and only an answer changes a document that stands.
	Suspected string `json:"-"`
}

// LoadScrubOptions is a loader for the masking policy in repoRoot (default: always use the default value). It replaces the implementation that reads remotecfg with the composition root (cmd/cxt).
var LoadScrubOptions = func(repoRoot string) ScrubOptions { return ScrubOptions{} }

// LoadSecrets reads the list of secret values from repoRoot/.cxtsecrets. It
// returns nil and no error only when the file does not exist. A file that
// exists but cannot be read (another program holds it, a symlink, no
// permission) or is not text this reader understands is an error: masking
// with fewer values than the file lists would upload the rest in the clear.
// UTF-8, with or without a byte order mark, and UTF-16 with a byte order
// mark (what Windows PowerShell 5.1 writes with >) are read.
func LoadSecrets(repoRoot string) ([]string, error) {
	b, err := providerfs.ReadRepoFile(repoRoot, SecretsFile)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("%s could not be read, so nothing is uploaded until it can: %w", SecretsFile, err)
	}
	text, err := decodeTextFile(b)
	if err != nil {
		return nil, fmt.Errorf("%s %v, so nothing is uploaded until it is saved as UTF-8", SecretsFile, err)
	}
	var out []string
	for _, line := range strings.Split(text, "\n") {
		v := strings.TrimSpace(line)
		if v == "" || strings.HasPrefix(v, "#") {
			continue
		}
		out = append(out, v)
	}
	return out, nil
}

// AddSecretLines returns the content of a .cxtsecrets with values added, each
// on a line of its own, in the encoding and with the line ends it has. Those
// it lists already are not added again; changed says whether any was.
func AddSecretLines(content []byte, values []string) (added []byte, changed bool, err error) {
	text, err := decodeTextFile(content)
	if err != nil {
		return nil, false, fmt.Errorf("%s %v", SecretsFile, err)
	}
	listed := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		listed[strings.TrimSpace(line)] = true
	}
	end := "\n"
	if strings.Contains(text, "\r\n") {
		end = "\r\n"
	}
	more := ""
	if text != "" && !strings.HasSuffix(text, "\n") {
		more = end
	}
	for _, value := range values {
		if value == "" || value != strings.TrimSpace(value) || strings.HasPrefix(value, "#") || strings.ContainsAny(value, "\r\n\x00") || !utf8.ValidString(value) {
			return nil, false, fmt.Errorf("a string %s cannot hold: it has one value on a line, and none begins with #", SecretsFile)
		}
		if !listed[value] {
			listed[value], changed = true, true
			more += value + end
		}
	}
	if !changed {
		return content, false, nil
	}
	added = append([]byte(nil), content...)
	switch {
	case bytes.HasPrefix(content, []byte{0xFF, 0xFE}):
		for _, unit := range utf16.Encode([]rune(more)) {
			added = binary.LittleEndian.AppendUint16(added, unit)
		}
	case bytes.HasPrefix(content, []byte{0xFE, 0xFF}):
		for _, unit := range utf16.Encode([]rune(more)) {
			added = binary.BigEndian.AppendUint16(added, unit)
		}
	default:
		added = append(added, more...)
	}
	return added, true, nil
}

// decodeTextFile returns the text of a file a person saved: UTF-8 with or
// without a byte order mark, or UTF-16 with one. Anything else, a legacy code
// page such as CP949 among it, is refused rather than guessed: a value read
// with the wrong encoding would not match the conversation and stay unmasked.
func decodeTextFile(b []byte) (string, error) {
	var text string
	switch {
	case bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}):
		text = string(b[3:])
	case bytes.HasPrefix(b, []byte{0xFF, 0xFE}), bytes.HasPrefix(b, []byte{0xFE, 0xFF}):
		body := b[2:]
		if len(body)%2 != 0 {
			return "", errors.New("is UTF-16 with an odd number of bytes")
		}
		units := make([]uint16, len(body)/2)
		for i := range units {
			if b[0] == 0xFF {
				units[i] = binary.LittleEndian.Uint16(body[2*i:])
			} else {
				units[i] = binary.BigEndian.Uint16(body[2*i:])
			}
		}
		text = string(utf16.Decode(units))
		if strings.ContainsRune(text, utf8.RuneError) {
			return "", errors.New("is not valid UTF-16")
		}
	default:
		if !utf8.Valid(b) {
			return "", errors.New("is not UTF-8 text")
		}
		text = string(b)
	}
	if strings.ContainsRune(text, 0) {
		return "", errors.New("is not text (it holds NUL characters; UTF-16 without a byte order mark?)")
	}
	return text, nil
}

// ScrubSecrets replaces .cxtsecrets values in raw session bytes with RedactedToken. The local CLI applies
// this deterministically before storing context through snapshot, stash, or memorize. It is pure string
// replacement, not an AI decision. Escaped JSONL forms (json.Marshal output) are replaced too, covering
// secrets that contain special characters. It returns the scrubbed bytes and replacement count.
func ScrubSecrets(raw []byte, repoRoot string) ([]byte, int, error) {
	secrets, err := LoadSecrets(repoRoot)
	if err != nil {
		return nil, 0, err
	}
	raw, n := scrubListed(raw, secrets, repoRoot)
	return raw, n, nil
}

// SubjectMask masks a commit's subject for upload as repoRoot's conversations
// are masked: the values .cxtsecrets lists, and the known formats of secrets
// unless secrets.scrub is off. Suspected strings are not looked for in it, and
// its paths stay as they are. The list is read once, here.
func SubjectMask(repoRoot string) (func(string) string, error) {
	secrets, err := LoadSecrets(repoRoot)
	if err != nil {
		return nil, err
	}
	return subjectMask(repoRoot, secrets), nil
}

func subjectMask(repoRoot string, secrets []string) func(string) string {
	tier := LoadScrubOptions(repoRoot).Tier
	return func(subject string) string {
		subject = string(scrubValues([]byte(subject), secrets, repoRoot))
		if tier == ScrubOff {
			return subject
		}
		return maskString(subject, tier)
	}
}

// TitleMask masks a session's title for upload as repoRoot's conversations are
// masked. A title is made from what the person wrote, and nobody is asked about
// it: one that holds a value named as a secret or a suspected string is left
// out, and the empty text stands for it. The list is read once, here.
func TitleMask(repoRoot string) (func(string) string, error) {
	secrets, err := LoadSecrets(repoRoot)
	if err != nil {
		return nil, err
	}
	mask, looker := subjectMask(repoRoot, secrets), NewSuspectedLooker(repoRoot)
	return func(title string) string {
		title = string(scrubValues([]byte(title), secrets, repoRoot))
		found := map[string]SuspectedKind{}
		if looker.Text(title, found); len(found) > 0 {
			return ""
		}
		if looker.paths != nil {
			title = hidePaths(looker.paths, title)
		}
		return mask(title)
	}, nil
}

// scrubValues replaces the listed values in raw, as ScrubSecrets does.
func scrubValues(raw []byte, secrets []string, repoRoot string) []byte {
	raw, _ = scrubListed(raw, secrets, repoRoot)
	return raw
}

// ListedSecrets returns a check for raw bytes that ScrubSecrets would change
// in repoRoot. The bytes of a file can be asked about line by line: a listed
// value holds no line end. The list and the settings are read once, here.
func ListedSecrets(repoRoot string) (holds func(raw []byte) bool, err error) {
	secrets, err := LoadSecrets(repoRoot)
	if err != nil {
		return nil, err
	}
	if len(secrets) == 0 {
		return func([]byte) bool { return false }, nil
	}
	// Something is replaced exactly when a form is in the bytes as they are:
	// the first form that is there is found before anything has changed.
	return anyOf(listedForms(secrets, LoadScrubOptions(repoRoot).MinLen)), nil
}

// listedForms are the bytes replaced for the listed values, in the order they
// are replaced in: each value as it is and, where that differs, as JSON
// escapes it, with an & < or > in it as it is, as the tools write them, and
// escaped, as some programs do. A value shorter than minLen (4 when it is not
// set) is left out, so that not every other word is replaced.
func listedForms(secrets []string, minLen int) [][]byte {
	if minLen <= 0 {
		minLen = 4
	}
	// Replace long values first — to prevent trailing parts from being exposed when shorter values are substrings of longer ones.
	// (e.g., "secret" should be replaced before "secretvalue" to avoid leaving "value").
	secrets = append([]string(nil), secrets...)
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	var forms [][]byte
	for _, v := range secrets {
		if len(v) < minLen {
			continue
		}
		forms = append(forms, []byte(v))
		for _, escape := range []bool{false, true} {
			var out bytes.Buffer
			encoder := json.NewEncoder(&out)
			encoder.SetEscapeHTML(escape)
			if encoder.Encode(v) != nil {
				continue
			}
			line := bytes.TrimSuffix(out.Bytes(), []byte("\n"))
			if form := line[1 : len(line)-1]; !bytes.Equal(form, forms[len(forms)-1]) { // Without the quotes around it.
				forms = append(forms, form)
			}
		}
	}
	return forms
}

func scrubListed(raw []byte, secrets []string, repoRoot string) ([]byte, int) {
	if len(secrets) == 0 {
		return raw, 0
	}
	opt := LoadScrubOptions(repoRoot)
	redact := opt.Redact
	if redact == "" {
		redact = RedactedToken
	}
	n := 0
	for _, form := range listedForms(secrets, opt.MinLen) {
		c := bytes.Count(raw, form)
		if c == 0 {
			continue
		}
		raw = bytes.ReplaceAll(raw, form, []byte(redact))
		n += c
	}
	return raw, n
}

// anyOf returns a check for bytes that hold one of forms. It looks for all of
// them in one pass (Wu and Manber's search): the two bytes at the end of a
// window as long as the shortest form say how far no form can end.
func anyOf(forms [][]byte) func(raw []byte) bool {
	if len(forms) == 0 {
		return func([]byte) bool { return false }
	}
	shortest := len(forms[0])
	for _, form := range forms {
		shortest = min(shortest, len(form))
	}
	if shortest < 2 {
		return func(raw []byte) bool {
			for _, form := range forms {
				if bytes.Contains(raw, form) {
					return true
				}
			}
			return false
		}
	}
	pair := func(b []byte, end int) int { return int(b[end-1])<<8 | int(b[end]) }
	furthest := min(shortest-1, 255)
	var shift [1 << 16]uint8
	for index := range shift {
		shift[index] = uint8(furthest)
	}
	ending := map[int][][]byte{}
	for _, form := range forms {
		for end := 1; end < shortest; end++ {
			at := pair(form, end)
			shift[at] = uint8(min(int(shift[at]), shortest-1-end))
		}
		at := pair(form, shortest-1)
		ending[at] = append(ending[at], form)
	}
	return func(raw []byte) bool {
		for end := shortest - 1; end < len(raw); {
			at := pair(raw, end)
			if skip := int(shift[at]); skip > 0 {
				end += skip
				continue
			}
			for _, form := range ending[at] {
				if bytes.HasPrefix(raw[end-shortest+1:], form) {
					return true
				}
			}
			end++
		}
		return false
	}
}

// GenerateFromEnv extracts values from repoRoot/.env (= after the = sign) to create .cxtsecrets.
// Does not modify if already exists (idempotent). Does not create if .env does not exist (prevents empty file — manually create or pull via web About ⚙ → cxt secrets pull).
// A .env in UTF-16 is read as text; one that is not text this reader understands is an error, and nothing is created.
// Returns: (number of extracted values, whether created, why it could not be created).
func GenerateFromEnv(repoRoot string) (int, bool, error) {
	target := filepath.Join(repoRoot, SecretsFile)
	if _, err := os.Lstat(target); err == nil {
		return 0, false, nil // Preserve
	}
	raw, err := providerfs.ReadRepoFile(repoRoot, ".env")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, false, nil // No .env — do not create
		}
		return 0, false, fmt.Errorf(".env could not be read: %w", err)
	}
	b, err := decodeTextFile(raw)
	if err != nil {
		return 0, false, fmt.Errorf(".env %v", err)
	}
	header := "# .cxtsecrets — List of secret values to mask before context is saved (one per line)\n" +
		"# This file does not upload to git or cxthub (plaintext prohibition).\n" +
		"# Team sharing is via web About ⚙ encrypted storage → cxt secrets pull.\n"
	var vals []string
	seen := map[string]bool{}
	for _, line := range strings.Split(b, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		eq := strings.Index(line, "=")
		if eq <= 0 {
			continue
		}
		v := strings.TrimSpace(line[eq+1:])
		v = strings.Trim(v, `"'`+"`")
		if len(v) < 4 || seen[v] { // Prevent excessive masking + dedup
			continue
		}
		seen[v] = true
		vals = append(vals, v)
	}
	content := header
	if len(vals) > 0 {
		content += "\n" + strings.Join(vals, "\n") + "\n"
	}
	if err := providerfs.WriteRepoFileAtomic(repoRoot, SecretsFile, []byte(content), 0o600); err != nil { // Owner-only permissions
		return 0, false, err
	}
	return len(vals), true, nil
}

// ScrubPolicyFingerprint invalidates reusable projections when secrets or masking options change.
func ScrubPolicyFingerprint(root string) (string, error) {
	secrets, err := providerfs.ReadRepoFile(root, SecretsFile)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	options, err := json.Marshal(LoadScrubOptions(root))
	if err != nil {
		return "", err
	}
	h := sha256.New()
	h.Write([]byte("capture-projection-v1\x00"))
	h.Write(options)
	h.Write([]byte{0})
	h.Write(secrets)
	// A string a person said is no secret is uploaded as written, so the
	// conversations are built again. Without the step, or without such an
	// answer, the fingerprint is what it always was.
	mode, err := LoadSuspectedMode(root)
	if err != nil {
		return "", err
	}
	if released := mode.State.ReleasedDigest(); mode.Active && released != "" {
		h.Write([]byte("\x00suspected-released\x00" + released))
	}
	// So they are when a person answers that a string uploaded as written
	// before is to be masked.
	if masked := mode.State.SentMaskedDigest(); mode.Active && masked != "" {
		h.Write([]byte("\x00suspected-sent\x00" + masked))
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
