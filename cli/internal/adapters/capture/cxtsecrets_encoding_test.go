package capture

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// The values of the reports from a Windows computer: ASCII, Korean (written
// as escapes), ASCII.
var encodingTestValues = []string{"synthetic-ascii-1234", "\ud569\uc131\ube44\ubc00\uac12-5678", "synthetic-other-9012"}

func utf16File(text string, bigEndian bool) []byte {
	units := utf16.Encode([]rune(text))
	out := make([]byte, 2+2*len(units))
	if bigEndian {
		copy(out, []byte{0xFE, 0xFF})
	} else {
		copy(out, []byte{0xFF, 0xFE})
	}
	for i, unit := range units {
		if bigEndian {
			binary.BigEndian.PutUint16(out[2+2*i:], unit)
		} else {
			binary.LittleEndian.PutUint16(out[2+2*i:], unit)
		}
	}
	return out
}

func TestScrubSecretsReadsTheEncodingsPeopleSave(t *testing.T) {
	lf := "# listed\n" + strings.Join(encodingTestValues, "\n") + "\n"
	crlf := strings.ReplaceAll(lf, "\n", "\r\n")
	for name, file := range map[string][]byte{
		"UTF-8":                      []byte(lf),
		"UTF-8 with CRLF":            []byte(crlf),
		"UTF-8 with a BOM":           append([]byte{0xEF, 0xBB, 0xBF}, encodingTestValues[0]+"\n"+strings.Join(encodingTestValues[1:], "\n")...),
		"UTF-16 LE (PowerShell 5.1)": utf16File(crlf, false),
		"UTF-16 BE":                  utf16File(lf, true),
	} {
		repo := t.TempDir()
		if err := os.WriteFile(filepath.Join(repo, SecretsFile), file, 0o600); err != nil {
			t.Fatal(err)
		}
		conversation := []byte(`{"text":"` + strings.Join(encodingTestValues, " and ") + `"}`)
		got, n, err := ScrubSecrets(conversation, repo)
		if err != nil || n != len(encodingTestValues) {
			t.Fatalf("%s: %d replaced, %v: %s", name, n, err, got)
		}
		for _, value := range encodingTestValues {
			if bytes.Contains(got, []byte(value)) {
				t.Fatalf("%s: %q was not masked: %s", name, value, got)
			}
		}
	}
}

func TestSecretsThatCannotBeReadStopTheUpload(t *testing.T) {
	// The first two characters of that Korean value in CP949, the legacy Korean code page of Windows.
	cp949 := append([]byte("synthetic-ascii-1234\n"), 0xC7, 0xD5, 0xBC, 0xBA, '-', '5', '6', '7', '8', '\n')
	noMark := utf16File("synthetic-ascii-1234\n", false)[2:]
	odd := append(utf16File("synthetic-ascii-1234\n", false), 'x')
	for name, write := range map[string]func(path string) error{
		"a legacy code page":               func(path string) error { return os.WriteFile(path, cp949, 0o600) },
		"UTF-16 without a byte order mark": func(path string) error { return os.WriteFile(path, noMark, 0o600) },
		"UTF-16 cut short":                 func(path string) error { return os.WriteFile(path, odd, 0o600) },
		"a folder in the file's place":     func(path string) error { return os.Mkdir(path, 0o700) },
	} {
		repo := t.TempDir()
		if err := write(filepath.Join(repo, SecretsFile)); err != nil {
			t.Fatal(err)
		}
		if values, err := LoadSecrets(repo); err == nil || values != nil || !strings.Contains(err.Error(), SecretsFile) || !strings.Contains(err.Error(), "nothing is uploaded") {
			t.Fatalf("%s: %q %v", name, values, err)
		}
		got, n, err := ScrubSecrets([]byte("synthetic-ascii-1234"), repo)
		if err == nil || got != nil || n != 0 {
			t.Fatalf("%s: scrubbed %q (%d) %v", name, got, n, err)
		}
		if _, err := ScrubNativeMemory(repo, domain.NativeMemory{Text: "synthetic-ascii-1234"}); err == nil {
			t.Fatalf("%s: the tool's memory was masked without the list", name)
		}
	}
}

func TestNoSecretsFileIsNoList(t *testing.T) {
	values, err := LoadSecrets(t.TempDir())
	if values != nil || err != nil {
		t.Fatalf("%q %v", values, err)
	}
	got, n, err := ScrubSecrets([]byte("synthetic-ascii-1234"), t.TempDir())
	if string(got) != "synthetic-ascii-1234" || n != 0 || err != nil {
		t.Fatalf("%q %d %v", got, n, err)
	}
}

func TestGenerateFromEnvReadsAUTF16Env(t *testing.T) {
	repo := t.TempDir()
	env := utf16File("FIRST=synthetic-ascii-1234\r\nSECOND=\"\ud569\uc131\ube44\ubc00\uac12-5678\"\r\n", false)
	if err := os.WriteFile(filepath.Join(repo, ".env"), env, 0o600); err != nil {
		t.Fatal(err)
	}
	n, created, err := GenerateFromEnv(repo)
	if n != 2 || !created || err != nil {
		t.Fatalf("n=%d created=%v %v", n, created, err)
	}
	values, err := LoadSecrets(repo)
	if err != nil || strings.Join(values, ",") != "synthetic-ascii-1234,\ud569\uc131\ube44\ubc00\uac12-5678" {
		t.Fatalf("%q %v", values, err)
	}
}

func TestGenerateFromEnvRefusesAnEnvItCannotRead(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, ".env"), []byte{'K', '=', 0xC7, 0xD5, 0xBC, 0xBA, '\n'}, 0o600); err != nil {
		t.Fatal(err)
	}
	if n, created, err := GenerateFromEnv(repo); n != 0 || created || err == nil {
		t.Fatalf("n=%d created=%v %v", n, created, err)
	}
	if _, err := os.Lstat(filepath.Join(repo, SecretsFile)); !os.IsNotExist(err) {
		t.Fatalf("a secrets file was written: %v", err)
	}
}
