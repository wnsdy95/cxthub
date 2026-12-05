package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// testKey is a throwaway signing key made by a test; never a real one.
type testKey struct {
	private ed25519.PrivateKey
	public  ed25519.PublicKey
	// application is set for a FIDO (sk-ssh-ed25519) key.
	application string
}

func newTestKey(t *testing.T) testKey {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return testKey{private: private, public: public}
}

func newTestSKKey(t *testing.T, application string) testKey {
	k := newTestKey(t)
	k.application = application
	return k
}

func (k testKey) keyType() string {
	if k.application != "" {
		return keyTypeEd25519SK
	}
	return keyTypeEd25519
}

func (k testKey) blob() []byte {
	b := appendSSHString(nil, []byte(k.keyType()))
	b = appendSSHString(b, k.public)
	if k.application != "" {
		b = appendSSHString(b, []byte(k.application))
	}
	return b
}

// line is the key as a .pub line.
func (k testKey) line() string {
	return k.keyType() + " " + base64.StdEncoding.EncodeToString(k.blob()) + " cxt release test key"
}

// sigOptions change what a test signature says, to build bad ones.
type sigOptions struct {
	namespace string
	hash      string
	version   uint32
	// flags and counter are those of a FIDO signature.
	flags    byte
	counter  uint32
	trailing []byte
	// signNamespace, when set, is the namespace actually signed.
	signNamespace string
}

func defaultSig() sigOptions {
	return sigOptions{namespace: domain.ReleaseSignatureNamespace, hash: "sha512", version: 1, flags: skUserPresent, counter: 7}
}

// sign makes an armored SSHSIG signature of message, as ssh-keygen -Y sign
// writes one, from the raw key: for a FIDO key it builds what the device
// signs (sha256 of the application, flags, counter, sha256 of the data).
func (k testKey) sign(t *testing.T, message []byte, opt sigOptions) []byte {
	t.Helper()
	signed := opt.namespace
	if opt.signNamespace != "" {
		signed = opt.signNamespace
	}
	hash := opt.hash
	if hash != "sha256" && hash != "sha512" {
		hash = "sha512" // a hash cxt refuses is declared, and sha512 signed
	}
	data, err := sshSignature{namespace: signed, hash: hash}.signedData(message)
	if err != nil {
		t.Fatal(err)
	}
	var sigBlob []byte
	if k.application == "" {
		sigBlob = appendSSHString(appendSSHString(nil, []byte(keyTypeEd25519)), ed25519.Sign(k.private, data))
	} else {
		app := sha256.Sum256([]byte(k.application))
		msg := sha256.Sum256(data)
		counter := binary.BigEndian.AppendUint32(nil, opt.counter)
		toSign := append(append(append(app[:], opt.flags), counter...), msg[:]...)
		sigBlob = appendSSHString(appendSSHString(nil, []byte(keyTypeEd25519SK)), ed25519.Sign(k.private, toSign))
		sigBlob = append(append(sigBlob, opt.flags), counter...)
	}
	raw := []byte(sshsigMagic)
	raw = binary.BigEndian.AppendUint32(raw, opt.version)
	raw = appendSSHString(raw, k.blob())
	raw = appendSSHString(raw, []byte(opt.namespace))
	raw = appendSSHString(raw, nil)
	raw = appendSSHString(raw, []byte(opt.hash))
	raw = appendSSHString(raw, sigBlob)
	raw = append(raw, opt.trailing...)
	return armorSignature(raw)
}

func armorSignature(raw []byte) []byte {
	encoded := base64.StdEncoding.EncodeToString(raw)
	var b strings.Builder
	b.WriteString(sshsigBegin + "\n")
	for len(encoded) > 70 {
		b.WriteString(encoded[:70] + "\n")
		encoded = encoded[70:]
	}
	b.WriteString(encoded + "\n" + sshsigEnd + "\n")
	return []byte(b.String())
}

// tarEntry is one entry of a test archive.
type tarEntry struct {
	name     string
	typeflag byte
	body     []byte
	link     string
}

func makeArchive(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		typeflag := e.typeflag
		if typeflag == 0 {
			typeflag = tar.TypeReg
		}
		h := &tar.Header{Name: e.name, Typeflag: typeflag, Mode: 0o755, Linkname: e.link, ModTime: time.Unix(0, 0)}
		if typeflag == tar.TypeReg {
			h.Size = int64(len(e.body))
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if typeflag == tar.TypeReg {
			if _, err := tw.Write(e.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sha(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// fakeProgram is a shell script standing in for a cxt release: it prints its
// version and does nothing, successfully, for every other command.
func fakeProgram(version string) []byte {
	return []byte("#!/bin/sh\ncase \"$1\" in\nversion) echo \"cxt " + version + "\" ;;\n*) exit 0 ;;\nesac\n")
}

// writeProgram writes an executable file and returns its identity.
func writeProgram(t *testing.T, path string, body []byte) Identity {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o755); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return identityOf(info)
}

func intPtr(n int) *int    { return &n }
func boolPtr(b bool) *bool { return &b }

// rawSignature is the decoded body of an armored signature.
func rawSignature(t *testing.T, armored []byte) []byte {
	t.Helper()
	text := strings.TrimSpace(string(armored))
	body := strings.Join(strings.Fields(strings.TrimSuffix(strings.TrimPrefix(text, sshsigBegin), sshsigEnd)), "")
	raw, err := base64.StdEncoding.DecodeString(body)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// requireUpdateState skips a test of what cxt does when it keeps update
// state, and checks and replaces its own program, on a system where it does
// none of that yet: on Windows, until cxt replaces itself there, it keeps no
// state under ~/.cxt and replaces nothing (sys_windows.go).
// TestWindowsFailsClosed tests what it does there instead.
func requireUpdateState(t testing.TB) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("cxt keeps no update state and does not replace itself on Windows yet; TestWindowsFailsClosed covers what it does instead")
	}
}
