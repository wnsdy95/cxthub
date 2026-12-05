//go:build unix

package hostcheck

import "testing"

func TestFactsInWSLSayAWindowsDriveIsShared(t *testing.T) {
	previous := inWSL
	inWSL = func() bool { return true }
	t.Cleanup(func() { inWSL = previous })
	if facts := Facts("/mnt/c/Users/me/repo"); facts == nil || !facts.WSLShared {
		t.Fatalf("Facts(/mnt/c/...) = %+v", facts)
	}
	for _, root := range []string{"/home/me/repo", "/mnt/data/repo", "/mnt"} {
		if facts := Facts(root); facts != nil {
			t.Fatalf("Facts(%s) = %+v", root, facts)
		}
	}
}
