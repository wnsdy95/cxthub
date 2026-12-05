package hostcheck

import "testing"

func TestInWSLShare(t *testing.T) {
	for root, want := range map[string]bool{
		`\\wsl.localhost\Ubuntu\home\me\repo`: true,
		`\\wsl$\Ubuntu\repo`:                  true,
		`//wsl$/Ubuntu/repo`:                  true,
		`\\?\UNC\wsl$\Ubuntu\repo`:            true,
		`C:\Users\me\repo`:                    false,
		`\\server\share\repo`:                 false,
	} {
		if got := inWSLShare(root); got != want {
			t.Errorf("inWSLShare(%q) = %v, want %v", root, got, want)
		}
	}
}
