package selfupdate

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

func outcomeOf(err error) domain.UpdateOutcome {
	var f *domain.UpdateFailure
	if errors.As(err, &f) {
		return f.Outcome
	}
	return ""
}

func verifierFor(t *testing.T, keys ...testKey) *Verifier {
	t.Helper()
	var lines []string
	for _, k := range keys {
		lines = append(lines, k.line())
	}
	v, err := NewVerifier([]byte("# test keys\n\n" + strings.Join(lines, "\n") + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// The built-in list of release keys is readable and holds at most four
// keys; the owner adds the keys before the first release that installs.
func TestReleaseSignersParse(t *testing.T) {
	keys, err := parseSigners(ReleaseSigners())
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) > maxSigners {
		t.Fatalf("%d keys", len(keys))
	}
	// With no key, a release of anyone is an unknown signer, never installed.
	v, _ := NewVerifier(ReleaseSigners())
	if len(keys) == 0 {
		statement := []byte("cxt-release 1\n")
		_, err := v.Verify(statement, [][]byte{newTestKey(t).sign(t, statement, defaultSig())})
		if outcomeOf(err) != domain.OutcomeUnknownSigner {
			t.Fatalf("an empty key list gives %v", err)
		}
	}
}

func TestSSHSigVerifies(t *testing.T) {
	message := []byte("cxt-release 1\nversion 0.3.3\n")
	file := newTestKey(t)
	fido := newTestSKKey(t, "ssh:cxt-release")
	other := newTestKey(t)
	v := verifierFor(t, file, fido)

	for name, sig := range map[string][]byte{
		"ed25519, sha512":                      file.sign(t, message, defaultSig()),
		"ed25519, sha256":                      file.sign(t, message, sigOptions{namespace: "cxt-release", hash: "sha256", version: 1}),
		"FIDO with a touch":                    fido.sign(t, message, defaultSig()),
		"FIDO with a touch and a PIN":          fido.sign(t, message, sigOptions{namespace: "cxt-release", hash: "sha512", version: 1, flags: 0x05}),
		"FIDO key with the default app ssh:":   nil, // below
		"CRLF armor":                           bytes.ReplaceAll(file.sign(t, message, defaultSig()), []byte("\n"), []byte("\r\n")),
		"armor without its final line feed":    bytes.TrimSpace(file.sign(t, message, defaultSig())),
		"armor with blank lines around it":     append(append([]byte("\n\n"), file.sign(t, message, defaultSig())...), '\n'),
		"base64 lines of another width (wrap)": rewrap(t, file.sign(t, message, defaultSig()), 64),
	} {
		if sig == nil {
			continue
		}
		fp, err := v.Verify(message, [][]byte{sig})
		if err != nil || !strings.HasPrefix(fp, "SHA256:") {
			t.Errorf("%s: %q %v", name, fp, err)
		}
	}
	// A FIDO key made without -O application keeps "ssh:"; the key list pins
	// the application, so it verifies too.
	plain := newTestSKKey(t, "ssh:")
	if _, err := verifierFor(t, plain).Verify(message, [][]byte{plain.sign(t, message, defaultSig())}); err != nil {
		t.Errorf("FIDO key with application ssh:: %v", err)
	}
	// The bridge signature alone is enough; a bad first one does not stop it.
	if _, err := v.Verify(message, [][]byte{other.sign(t, message, defaultSig()), fido.sign(t, message, defaultSig())}); err != nil {
		t.Errorf("bridge signature: %v", err)
	}
	fp, _ := v.Verify(message, [][]byte{file.sign(t, message, defaultSig())})
	if fp != fingerprint(file.blob()) {
		t.Errorf("fingerprint %s, want the key's %s", fp, fingerprint(file.blob()))
	}
}

func rewrap(t *testing.T, armored []byte, width int) []byte {
	t.Helper()
	text := strings.TrimSpace(string(armored))
	body := strings.Join(strings.Fields(strings.TrimSuffix(strings.TrimPrefix(text, sshsigBegin), sshsigEnd)), "")
	var b strings.Builder
	b.WriteString(sshsigBegin + "\n")
	for len(body) > width {
		b.WriteString(body[:width] + "\n")
		body = body[width:]
	}
	b.WriteString(body + "\n" + sshsigEnd + "\n")
	return []byte(b.String())
}

func TestSSHSigRefusals(t *testing.T) {
	message := []byte("cxt-release 1\nversion 0.3.3\n")
	file := newTestKey(t)
	fido := newTestSKKey(t, "ssh:cxt-release")
	v := verifierFor(t, file, fido)
	good := file.sign(t, message, defaultSig())
	raw := func(armored []byte) []byte { return rawSignature(t, armored) }
	failed := map[string][]byte{
		"a changed message":            file.sign(t, []byte("cxt-release 1\nversion 0.3.4\n"), defaultSig()),
		"another namespace":            file.sign(t, message, sigOptions{namespace: "file", hash: "sha512", version: 1}),
		"namespace not the one signed": file.sign(t, message, sigOptions{namespace: "cxt-release", signNamespace: "file", hash: "sha512", version: 1}),
		"hash sha1":                    file.sign(t, message, sigOptions{namespace: "cxt-release", hash: "sha1", version: 1}),
		"version 2":                    file.sign(t, message, sigOptions{namespace: "cxt-release", hash: "sha512", version: 2}),
		"trailing bytes":               file.sign(t, message, sigOptions{namespace: "cxt-release", hash: "sha512", version: 1, trailing: []byte{0}}),
		"truncated":                    armorSignature(raw(good)[:len(raw(good))-10]),
		"not base64":                   []byte(sshsigBegin + "\n!!!!\n" + sshsigEnd + "\n"),
		"FIDO without a touch":         fido.sign(t, message, sigOptions{namespace: "cxt-release", hash: "sha512", version: 1, flags: 0x04}),
		"FIDO counter changed":         tamperSK(t, fido.sign(t, message, defaultSig())),
	}
	for name, sig := range failed {
		_, err := v.Verify(message, [][]byte{sig})
		if outcomeOf(err) != domain.OutcomeVerification {
			t.Errorf("%s: %v, want verification failed", name, err)
		}
	}
	// A key nobody trusts is told apart from a bad signature, and the
	// refusal names its fingerprint, so that the person can compare it with
	// SECURITY.md.
	stranger := newTestKey(t)
	if _, err := v.Verify(message, [][]byte{stranger.sign(t, message, defaultSig())}); outcomeOf(err) != domain.OutcomeUnknownSigner ||
		!strings.Contains(err.Error(), fingerprint(stranger.blob())) {
		t.Errorf("unknown key: %v", err)
	}
	// An answer that is no signature at all, such as a proxy's block page
	// answered with 200, is temporary: no alarm, and tried again later.
	page := []byte("<!DOCTYPE html><html><body>This site is blocked by your organization.</body></html>\n")
	for name, sigs := range map[string][][]byte{
		"a block page":            {page},
		"plain text":              {[]byte("hello\n")},
		"oversize":                {append(bytes.Repeat([]byte(" "), domain.ReleaseSignatureLimit), good...)},
		"a page for both of them": {page, page},
	} {
		if _, err := v.Verify(message, sigs); outcomeOf(err) != domain.OutcomeTemporary {
			t.Errorf("%s: %v, want temporary", name, err)
		}
	}
	if _, err := v.Verify(message, [][]byte{page, stranger.sign(t, message, defaultSig())}); outcomeOf(err) != domain.OutcomeUnknownSigner {
		t.Errorf("a page and an unknown key: %v", err)
	}
	if _, err := v.Verify(message, [][]byte{page, good}); err != nil {
		t.Errorf("a page and a good bridge signature: %v", err)
	}
	// The empty production list trusts nothing: a page is still temporary.
	empty, err := NewVerifier(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := empty.Verify(message, [][]byte{page}); outcomeOf(err) != domain.OutcomeTemporary {
		t.Errorf("a page with no trusted key: %v", err)
	}
	if _, err := v.Verify(message, nil); outcomeOf(err) != domain.OutcomeUnsigned {
		t.Errorf("no signature: %v", err)
	}
	// Only ssh-ed25519 and sk-ssh-ed25519 keys can be trusted.
	for _, line := range []string{
		"ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAAAgQC7 rsa",
		"ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBA== ecdsa",
		"ssh-ed25519 " + strings.TrimPrefix(fido.line(), keyTypeEd25519SK+" "),
		"ssh-ed25519 not-base64",
		strings.Repeat(file.line()+"\n", maxSigners+1),
	} {
		if _, err := NewVerifier([]byte(line)); err == nil {
			t.Errorf("trusted %q", line[:min(len(line), 40)])
		}
	}
	// An allowed_signers line is read as well.
	if _, err := NewVerifier([]byte(`cxt-release namespaces="cxt-release" ` + file.line() + "\n")); err != nil {
		t.Errorf("allowed_signers line: %v", err)
	}
}

// tamperSK changes the counter of a FIDO signature, which the device signed.
func tamperSK(t *testing.T, armored []byte) []byte {
	t.Helper()
	raw := rawSignature(t, armored)
	raw[len(raw)-1] ^= 1
	return armorSignature(raw)
}

// ssh-keygen itself, when installed, signs what cxt verifies: the owner's
// signing script uses it.
func TestSSHSigOfSSHKeygen(t *testing.T) {
	keygen, err := exec.LookPath("ssh-keygen")
	if err != nil {
		t.Skip("ssh-keygen is not installed")
	}
	dir := t.TempDir()
	key := filepath.Join(dir, "key")
	if out, err := exec.Command(keygen, "-q", "-t", "ed25519", "-N", "", "-C", "cxt release test key", "-f", key).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v\n%s", err, out)
	}
	statement := filepath.Join(dir, domain.ReleaseStatementName)
	message := []byte("cxt-release 1\nversion 0.3.3\ntag v0.3.3\n")
	if err := os.WriteFile(statement, message, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(keygen, "-Y", "sign", "-f", key, "-n", domain.ReleaseSignatureNamespace, statement).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen -Y sign: %v\n%s", err, out)
	}
	pub, err := os.ReadFile(key + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	sig, err := os.ReadFile(statement + ".sig")
	if err != nil {
		t.Fatal(err)
	}
	v, err := NewVerifier(pub)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.Verify(message, [][]byte{sig}); err != nil {
		t.Fatalf("a signature of ssh-keygen does not verify: %v", err)
	}
	if _, err := v.Verify(append(message, '\n'), [][]byte{sig}); outcomeOf(err) != domain.OutcomeVerification {
		t.Fatalf("a changed statement: %v", err)
	}
	// And ssh-keygen verifies what the test helper signs, the same way.
	helper := newTestKey(t)
	signers := filepath.Join(dir, "allowed_signers")
	if err := os.WriteFile(signers, []byte(`cxt-release namespaces="cxt-release" `+helper.line()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	helperSig := filepath.Join(dir, "helper.sig")
	if err := os.WriteFile(helperSig, helper.sign(t, message, defaultSig()), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(keygen, "-Y", "verify", "-f", signers, "-I", "cxt-release", "-n", "cxt-release", "-s", helperSig)
	cmd.Stdin = bytes.NewReader(message)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen does not verify the helper's signature: %v\n%s", err, out)
	}
}
