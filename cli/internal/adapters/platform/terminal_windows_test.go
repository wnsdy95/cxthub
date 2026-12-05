package platform

import "testing"

func TestMinttyPipeNamesCountAsATerminal(t *testing.T) {
	for name, want := range map[string]bool{
		`\msys-1888ae32e00d56aa-pty0-from-master`:   true,
		`\cygwin-e022582115c10879-pty12-to-master`:  true,
		`\msys-1888ae32e00d56aa-pty0-to-master-nat`: false,
		`\msys-1888ae32e00d56aa-cygwin-pipe`:        false,
		`\Device\NamedPipe\other`:                   false,
		"":                                          false,
	} {
		if got := isMinttyPipeName(name); got != want {
			t.Errorf("isMinttyPipeName(%q) = %v, want %v", name, got, want)
		}
	}
}
