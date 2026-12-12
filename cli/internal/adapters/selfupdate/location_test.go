package selfupdate

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

func TestWindowsLocationRefusesSystemAndPackageManagerFolders(t *testing.T) {
	env := map[string]string{
		"ProgramFiles": `C:\Program Files`, "ProgramFiles(x86)": `C:\Program Files (x86)`, "ProgramW6432": `C:\Program Files`,
		"SystemRoot": `C:\Windows`, "ProgramData": `C:\ProgramData\`,
	}
	getenv := func(name string) string { return env[name] }
	for path, want := range map[string]string{
		`C:\Program Files\cxt\cxt.exe`:                                     "ProgramFiles",
		`c:\program files\CXT\cxt.exe`:                                     "ProgramFiles",
		`C:/Program Files/cxt/cxt.exe`:                                     "ProgramFiles",
		`C:\Program Files (x86)\cxt\cxt.exe`:                               "ProgramFiles(x86)",
		`C:\WINDOWS\System32\cxt.exe`:                                      "SystemRoot",
		`C:\ProgramData\cxt\cxt.exe`:                                       "ProgramData",
		`C:\Users\Ann\AppData\Local\Microsoft\WinGet\Packages\cxt\cxt.exe`: "winget",
		`C:\Program Files\WindowsApps\cxt_1.0\cxt.exe`:                     "ProgramFiles",
		`D:\Apps\WindowsApps\cxt.exe`:                                      "Microsoft Store",
		`C:\Users\Ann\scoop\apps\cxt\current\cxt.exe`:                      "Scoop",
		`C:\Users\Ann\SCOOP\shims\cxt.exe`:                                 "Scoop",
		`C:\tools\chocolatey\bin\cxt.exe`:                                  "Chocolatey",
		`C:\Users\Ann\AppData\Local\Programs\cxt\cxt.exe`:                  "",
		`C:\Program Files Extra\cxt.exe`:                                   "",
		`C:\Windowsish\cxt.exe`:                                            "",
		`C:\Users\Ann\bin\scoop.exe`:                                       "",
		`\\server\share\cxt\cxt.exe`:                                       "",
	} {
		got := windowsLocation(path, getenv)
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
	if got := windowsLocation(`C:\Program Files\cxt\cxt.exe`, func(string) string { return "" }); got != "" {
		t.Errorf("without the variables: %q", got)
	}
}

func TestPolicySwitch(t *testing.T) {
	for name, c := range map[string]struct {
		value     uint32
		found     bool
		err       error
		off, note bool
	}{
		"missing":        {},
		"0":              {value: 0, found: true, off: true},
		"1":              {value: 1, found: true},
		"7":              {value: 7, found: true},
		"not a DWORD":    {found: true, err: errPolicyNotDWORD, off: true, note: true},
		"cannot be read": {found: true, err: errors.New("access is denied"), off: true, note: true},
	} {
		off, note := policySwitch(func() (uint32, bool, error) { return c.value, c.found, c.err })
		if off != c.off || (note != "") != c.note {
			t.Errorf("%s: off %v, note %q", name, off, note)
		}
	}
}

// On Windows the administrator's switch is the registry value, read
// through systemPolicy, and /etc/cxt/update.json is not read.
func TestStoreReadsThePolicyInsteadOfTheFile(t *testing.T) {
	store, home := newTestStore(t, nil)
	if err := os.WriteFile(filepath.Join(home, "system-update.json"), []byte(`{"auto":"off"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	old := systemPolicy
	t.Cleanup(func() { systemPolicy = old })
	systemPolicy = func() (uint32, bool, error) { return 1, true, nil }
	if sw := store.Switches(); sw.SystemOff || sw.SystemNote != "" || sw.SystemSwitch != domain.SystemPolicyValue {
		t.Errorf("the file was read: %+v", sw)
	}
	systemPolicy = func() (uint32, bool, error) { return 0, true, nil }
	sw := store.Switches()
	if !sw.SystemOff || sw.SystemSwitch == "" {
		t.Errorf("switches %+v", sw)
	}
	systemPolicy = func() (uint32, bool, error) { return 0, true, errPolicyNotDWORD }
	if sw := store.Switches(); !sw.SystemOff || !strings.Contains(sw.SystemNote, "DWORD") {
		t.Errorf("switches %+v", sw)
	}
}
