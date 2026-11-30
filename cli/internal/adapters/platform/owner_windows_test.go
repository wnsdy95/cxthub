package platform

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"unsafe"
)

func isOwnerOf(t *testing.T, path string) bool {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	mine, err := IsOwner(f)
	if err != nil {
		t.Fatal(err)
	}
	return mine
}

// defaultOwner is the owner this process's token gives what it creates
// (TokenOwner): the user, or for an elevated administrator, as a rule, the
// Administrators group.
func defaultOwner(t *testing.T) string {
	t.Helper()
	token, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		t.Fatal(err)
	}
	defer token.Close()
	buf := make([]byte, 256)
	var n uint32
	if err := syscall.GetTokenInformation(token, syscall.TokenOwner, &buf[0], uint32(len(buf)), &n); err != nil {
		t.Fatal(err)
	}
	// TOKEN_OWNER is one PSID, which points into buf.
	owner := *(**syscall.SID)(unsafe.Pointer(&buf[0]))
	sid, err := owner.String()
	if err != nil {
		t.Fatal(err)
	}
	return sid
}

// A file this process makes is its user's exactly when the token's default
// owner is the user, which it is unless the process has an administrator's
// full token; a file of the system is not. Whether the token counts as
// elevated is recorded: with UAC off it depends on the system.
func TestIsOwner(t *testing.T) {
	user, err := tokenUser()
	if err != nil {
		t.Fatal(err)
	}
	elevated, err := IsElevated()
	if err != nil {
		t.Fatal(err)
	}
	owner := defaultOwner(t)
	t.Logf("user %s, default owner %s, elevated %v", user, owner, elevated)
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if mine := isOwnerOf(t, path); mine != (owner == user) {
		t.Errorf("a file this process made: mine %v, with %s its default owner and %s its user", mine, owner, user)
	}
	system := filepath.Join(os.Getenv("SystemRoot"), "System32", "kernel32.dll")
	if mine := isOwnerOf(t, system); mine {
		t.Errorf("%s is said to be this user's", system)
	}
}
