package domain

import (
	"errors"
	"strings"
	"testing"
)

func TestUploadTokenSecretsNamesAndMachines(t *testing.T) {
	secret := NewUploadTokenSecret()
	if !LooksLikeUploadToken(secret) || len(secret) != len(UploadTokenPrefix)+64 || secret == NewUploadTokenSecret() {
		t.Fatalf("secret %q", secret)
	}
	for _, bad := range []string{"", "placeholder", UploadTokenPrefix, UploadTokenPrefix + strings.Repeat("A", 64), UploadTokenPrefix + strings.Repeat("a", 63), "sess_" + strings.Repeat("a", 64)} {
		if LooksLikeUploadToken(bad) {
			t.Fatalf("%q looks like an upload token", bad)
		}
	}
	if name, err := NormalizeUploadTokenName("  Claude cloud: cxthub "); err != nil || name != "Claude cloud: cxthub" {
		t.Fatal(name, err)
	}
	for _, bad := range []string{"", "   ", "a\nb", "a\u202eb", strings.Repeat("\uac00", MaxUploadTokenName+1)} {
		if _, err := NormalizeUploadTokenName(bad); !errors.Is(err, ErrValidation) {
			t.Fatalf("%q was taken as a name", bad)
		}
	}
	if _, err := NormalizeUploadTokenName(strings.Repeat("\uac00", MaxUploadTokenName)); err != nil {
		t.Fatal("80 characters are a name", err)
	}
	if got := UploadTokenMachine(" runner\x00-1 "); got != "runner-1" {
		t.Fatal(got)
	}
	if got := UploadTokenMachine(strings.Repeat("\uac00", 30)); len(got) > MaxUploadTokenMachine || got != strings.Repeat("\uac00", 21) {
		t.Fatalf("%q", got)
	}
}
