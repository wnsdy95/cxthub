package githooks

import (
	"strings"
	"testing"
)

func TestWindowsScriptsWithBackslashesAreRewritten(t *testing.T) {
	program := `C:\Users\Jane O'Doe\AppData\Local\Programs\cxt\cxt.exe`
	written := script(program)
	if !strings.Contains(written, `CXT='C:/Users/Jane O'"'"'Doe/AppData/Local/Programs/cxt/cxt.exe'`) {
		t.Fatalf("the script does not name the program with '/':\n%s", written)
	}
	if !namesProgramAsHooksDo(written) {
		t.Fatal("a script this version writes would be rewritten")
	}
	preview := strings.Replace(written, `C:/Users/Jane O'"'"'Doe/AppData/Local/Programs/cxt/cxt.exe`, `C:\Users\Jane O'"'"'Doe\AppData\Local\Programs\cxt\cxt.exe`, 1)
	if preview == written || namesProgramAsHooksDo(preview) {
		t.Fatal("a script a preview wrote with '\\' is not rewritten")
	}
	if namesProgramAsHooksDo(strings.ReplaceAll(preview, "\n", "\r\n")) {
		t.Fatal("a CRLF copy of a preview's script is not rewritten")
	}
}
