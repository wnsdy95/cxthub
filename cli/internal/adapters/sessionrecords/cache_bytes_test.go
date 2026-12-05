package sessionrecords

import (
	"bytes"
	"crypto/sha256"
	"encoding/gob"
	"encoding/hex"
	"testing"
)

// TestCodexAnswerBytesAreUnchanged pins the gob bytes of a Codex answer.
// Gob writes each type's name and fields into the file, so a field added to
// what an answer holds changes every file written from then on, though old
// and new readers still read each other's. The sum is that of the files cxt
// wrote before the Windows port compared folders without case.
func TestCodexAnswerBytesAreUnchanged(t *testing.T) {
	var encoded bytes.Buffer
	if err := gob.NewEncoder(&encoded).Encode(codexAnswer{Version: 3, Scope: SessionRecordScope{Folders: []string{"/work/app"}, Origin: "o"}}); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(encoded.Bytes())
	if got, want := hex.EncodeToString(sum[:]), "195ccf9aa69c10a34077cf74fb57cc50bdb35d252aebab93d596f1e55e1c5eed"; encoded.Len() != 1429 || got != want {
		t.Fatalf("a Codex answer is %d bytes with sum %s, want 1429 bytes with sum %s", encoded.Len(), got, want)
	}
}
