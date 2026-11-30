package selfupdate

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// The key types a release may be signed with: an Ed25519 key file, or an
// Ed25519 key on a FIDO device.
const (
	keyTypeEd25519   = "ssh-ed25519"
	keyTypeEd25519SK = "sk-ssh-ed25519@openssh.com"
	// skUserPresent is the flag of a FIDO signature made with a touch. User
	// verification (a PIN) is not required: not every key has one.
	skUserPresent = 0x01
)

// signerKey is one trusted public key: its SSH wire blob, which a signature
// must name byte for byte, and what the blob holds.
type signerKey struct {
	blob        []byte
	keyType     string
	public      ed25519.PublicKey
	application string // FIDO keys only
}

// Fingerprint is the key's SHA256 fingerprint as ssh-keygen -l prints it.
func fingerprint(blob []byte) string {
	sum := sha256.Sum256(blob)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}

// sshString reads one SSH wire string.
func sshString(b []byte) (value, rest []byte, ok bool) {
	if len(b) < 4 {
		return nil, nil, false
	}
	n := binary.BigEndian.Uint32(b)
	if uint64(n) > uint64(len(b)-4) {
		return nil, nil, false
	}
	return b[4 : 4+n], b[4+n:], true
}

func appendSSHString(b, value []byte) []byte {
	b = binary.BigEndian.AppendUint32(b, uint32(len(value)))
	return append(b, value...)
}

// parseKeyBlob reads the SSH wire form of an ssh-ed25519 or
// sk-ssh-ed25519@openssh.com public key.
func parseKeyBlob(blob []byte) (signerKey, error) {
	keyType, rest, ok := sshString(blob)
	if !ok {
		return signerKey{}, errors.New("malformed public key")
	}
	key := signerKey{blob: append([]byte(nil), blob...), keyType: string(keyType)}
	var public []byte
	switch key.keyType {
	case keyTypeEd25519:
		public, rest, ok = sshString(rest)
	case keyTypeEd25519SK:
		var application []byte
		public, rest, ok = sshString(rest)
		if ok {
			application, rest, ok = sshString(rest)
			key.application = string(application)
		}
	default:
		return signerKey{}, fmt.Errorf("key type %q is not accepted (only %s and %s)", key.keyType, keyTypeEd25519, keyTypeEd25519SK)
	}
	if !ok || len(rest) != 0 || len(public) != ed25519.PublicKeySize {
		return signerKey{}, errors.New("malformed public key")
	}
	key.public = ed25519.PublicKey(public)
	return key, nil
}

// parseSigners reads public key lines, "<type> <base64> [comment]", as in
// an authorized_keys or .pub file, or allowed_signers lines that start with
// a principal and options. Blank lines and lines starting with # are skipped.
func parseSigners(text []byte) ([]signerKey, error) {
	var keys []signerKey
	for number, line := range strings.Split(string(text), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		at := -1
		for i, f := range fields {
			if f == keyTypeEd25519 || f == keyTypeEd25519SK {
				at = i
				break
			}
		}
		if at < 0 || at+1 >= len(fields) {
			return nil, fmt.Errorf("line %d is not an %s or %s public key", number+1, keyTypeEd25519, keyTypeEd25519SK)
		}
		blob, err := base64.StdEncoding.DecodeString(fields[at+1])
		if err != nil {
			return nil, fmt.Errorf("line %d: %v", number+1, err)
		}
		key, err := parseKeyBlob(blob)
		if err != nil {
			return nil, fmt.Errorf("line %d: %v", number+1, err)
		}
		if key.keyType != fields[at] {
			return nil, fmt.Errorf("line %d names %s but holds a %s key", number+1, fields[at], key.keyType)
		}
		keys = append(keys, key)
	}
	if len(keys) > maxSigners {
		return nil, fmt.Errorf("%d keys; at most %d are trusted", len(keys), maxSigners)
	}
	return keys, nil
}

// maxSigners bounds the trusted keys: the primary key and the offline
// backup, with room for a change of key.
const maxSigners = 4

// sshSignature is a parsed SSHSIG signature (OpenSSH PROTOCOL.sshsig).
type sshSignature struct {
	publicKey []byte
	namespace string
	reserved  []byte
	hash      string
	signature []byte
}

const (
	sshsigMagic   = "SSHSIG"
	sshsigBegin   = "-----BEGIN SSH SIGNATURE-----"
	sshsigEnd     = "-----END SSH SIGNATURE-----"
	sshsigVersion = 1
)

// errNotArmored is an answer that is no SSH signature at all, such as the
// page of a proxy or captive portal: no reason for alarm.
var errNotArmored = errors.New("an unexpected answer instead of an SSH signature (a proxy's page?)")

// parseSSHSignature reads the armored signature ssh-keygen -Y sign writes.
func parseSSHSignature(armored []byte) (sshSignature, error) {
	if len(armored) > domain.ReleaseSignatureLimit {
		return sshSignature{}, errNotArmored
	}
	text := strings.TrimSpace(strings.ReplaceAll(string(armored), "\r\n", "\n"))
	body, ok := strings.CutPrefix(text, sshsigBegin)
	if !ok {
		return sshSignature{}, errNotArmored
	}
	body, ok = strings.CutSuffix(body, sshsigEnd)
	if !ok {
		return sshSignature{}, errNotArmored
	}
	raw, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(body), ""))
	if err != nil {
		return sshSignature{}, fmt.Errorf("the signature is not base64: %v", err)
	}
	if !bytes.HasPrefix(raw, []byte(sshsigMagic)) || len(raw) < len(sshsigMagic)+4 {
		return sshSignature{}, errors.New("not an SSH signature")
	}
	rest := raw[len(sshsigMagic):]
	if v := binary.BigEndian.Uint32(rest); v != sshsigVersion {
		return sshSignature{}, fmt.Errorf("SSH signature version %d is not accepted", v)
	}
	rest = rest[4:]
	var sig sshSignature
	var namespace, hash []byte
	fields := []*[]byte{&sig.publicKey, &namespace, &sig.reserved, &hash, &sig.signature}
	for _, f := range fields {
		if *f, rest, ok = sshString(rest); !ok {
			return sshSignature{}, errors.New("the SSH signature is truncated")
		}
	}
	if len(rest) != 0 {
		return sshSignature{}, errors.New("the SSH signature has trailing bytes")
	}
	sig.namespace, sig.hash = string(namespace), string(hash)
	return sig, nil
}

// signedData is what an SSHSIG signature signs for message.
func (sig sshSignature) signedData(message []byte) ([]byte, error) {
	var digest []byte
	switch sig.hash {
	case "sha512":
		sum := sha512.Sum512(message)
		digest = sum[:]
	case "sha256":
		sum := sha256.Sum256(message)
		digest = sum[:]
	default:
		return nil, fmt.Errorf("hash %q is not accepted", sig.hash)
	}
	data := []byte(sshsigMagic)
	data = appendSSHString(data, []byte(sig.namespace))
	data = appendSSHString(data, sig.reserved)
	data = appendSSHString(data, []byte(sig.hash))
	return appendSSHString(data, digest), nil
}

// verifyWith checks sig of message by key.
func verifyWith(key signerKey, sig sshSignature, message []byte) error {
	if sig.namespace != domain.ReleaseSignatureNamespace {
		return fmt.Errorf("the signature is for namespace %q, not %q", sig.namespace, domain.ReleaseSignatureNamespace)
	}
	data, err := sig.signedData(message)
	if err != nil {
		return err
	}
	format, rest, ok := sshString(sig.signature)
	if !ok || string(format) != key.keyType {
		return errors.New("the signature's type does not match its key")
	}
	raw, rest, ok := sshString(rest)
	if !ok || len(raw) != ed25519.SignatureSize {
		return errors.New("malformed signature")
	}
	switch key.keyType {
	case keyTypeEd25519:
		if len(rest) != 0 {
			return errors.New("malformed signature")
		}
		if !ed25519.Verify(key.public, data, raw) {
			return errors.New("the signature does not verify")
		}
	case keyTypeEd25519SK:
		if len(rest) != 5 {
			return errors.New("malformed signature")
		}
		flags, counter := rest[0], rest[1:5]
		if flags&skUserPresent == 0 {
			return errors.New("the FIDO signature was made without a touch of the key")
		}
		application := sha256.Sum256([]byte(key.application))
		message := sha256.Sum256(data)
		signed := append(append(append(application[:], flags), counter...), message[:]...)
		if !ed25519.Verify(key.public, signed, raw) {
			return errors.New("the signature does not verify")
		}
	default:
		return errors.New("key type not accepted")
	}
	return nil
}

// Verifier checks release statements against the trusted keys.
type Verifier struct {
	keys []signerKey
}

// NewVerifier trusts the keys of signers, public key lines.
func NewVerifier(signers []byte) (*Verifier, error) {
	keys, err := parseSigners(signers)
	if err != nil {
		return nil, fmt.Errorf("release signers: %v", err)
	}
	return &Verifier{keys: keys}, nil
}

// Verify accepts the statement when one of the signatures, the primary or
// the bridge one, verifies with a trusted key. It tells a statement signed
// by no trusted key (unknown signer) apart from a bad signature by a trusted
// key, or a malformed one (verification failed), and both from an answer
// that is no signature at all (temporary: retried, and no alarm).
func (v *Verifier) Verify(statement []byte, signatures [][]byte) (string, error) {
	if len(signatures) == 0 {
		return "", domain.UpdateFailed(domain.OutcomeUnsigned, "statement signature", "the release statement is not signed")
	}
	var problems []string
	trustedButBad, unknown, unexpected := false, false, false
	for _, armored := range signatures {
		sig, err := parseSSHSignature(armored)
		if errors.Is(err, errNotArmored) {
			unexpected = true
			problems = append(problems, err.Error())
			continue
		}
		if err != nil {
			trustedButBad = true
			problems = append(problems, err.Error())
			continue
		}
		var key *signerKey
		for i := range v.keys {
			if bytes.Equal(v.keys[i].blob, sig.publicKey) {
				key = &v.keys[i]
				break
			}
		}
		if key == nil {
			unknown = true
			problems = append(problems, "signed by "+fingerprint(sig.publicKey)+", a key this cxt does not trust")
			continue
		}
		if err := verifyWith(*key, sig, statement); err != nil {
			trustedButBad = true
			problems = append(problems, err.Error())
			continue
		}
		return fingerprint(key.blob), nil
	}
	switch {
	case trustedButBad:
		return "", domain.UpdateFailed(domain.OutcomeVerification, "statement signature", "%s", strings.Join(problems, "; "))
	case unknown || !unexpected:
		return "", domain.UpdateFailed(domain.OutcomeUnknownSigner, "statement signature", "%s", strings.Join(problems, "; "))
	}
	return "", domain.UpdateFailed(domain.OutcomeTemporary, "statement signature", "%s", strings.Join(problems, "; "))
}
