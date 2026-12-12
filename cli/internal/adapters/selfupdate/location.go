package selfupdate

import (
	"errors"
	"strings"
)

// windowsSystemFolders are the variables that name the folders of Windows and
// of programs installed for every user, where only an administrator writes:
// a cxt there is an administrator's to update.
var windowsSystemFolders = []string{"ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "SystemRoot", "ProgramData"}

// windowsManagers are folder names of package managers that install cxt on
// Windows: winget (its Packages and Links folders are under a WinGet
// folder), the Microsoft Store (WindowsApps), Scoop and Chocolatey. Each
// replaces the program by itself, and would find a program cxt replaced
// changed.
var windowsManagers = map[string]string{"winget": "winget", "windowsapps": "the Microsoft Store", "scoop": "Scoop", "chocolatey": "Chocolatey"}

// windowsLocation says why path, a Windows path, is in a folder of the
// system or of a package manager; empty when it is not. Names are compared
// as Windows compares them, without regard to case, and with either slash.
// getenv reads the folders' variables.
func windowsLocation(path string, getenv func(string) string) string {
	clean := windowsFolded(path)
	for _, name := range windowsSystemFolders {
		folder := windowsFolded(getenv(name))
		if folder == "" {
			continue
		}
		if strings.HasPrefix(clean, strings.TrimSuffix(folder, `\`)+`\`) {
			return "it is in %" + name + "% (" + getenv(name) + "), a folder of the system where an administrator updates programs"
		}
	}
	parts := strings.Split(clean, `\`)
	for _, part := range parts[:max(len(parts)-1, 0)] {
		if manager, ok := windowsManagers[part]; ok {
			return "it is managed by a package manager (" + manager + ")"
		}
	}
	return ""
}

// windowsFolded is path with forward slashes made backslashes, without
// repeated or trailing backslashes, in lower case.
func windowsFolded(path string) string {
	path = strings.ToLower(strings.ReplaceAll(path, "/", `\`))
	prefix := ""
	if strings.HasPrefix(path, `\\`) {
		prefix, path = `\\`, path[2:]
	}
	for strings.Contains(path, `\\`) {
		path = strings.ReplaceAll(path, `\\`, `\`)
	}
	return prefix + strings.TrimSuffix(path, `\`)
}

// errPolicyNotDWORD is the administrator's switch on Windows set to another
// type than a DWORD.
var errPolicyNotDWORD = errors.New("not a DWORD")

// policySwitch reads the administrator's switch where it is not a file, as
// systemSwitch reads /etc/cxt/update.json: 0 turns automatic updates off,
// any other number leaves them on, and a value that is not a number, or
// cannot be read, is the administrator's and counts as off.
func policySwitch(read func() (uint32, bool, error)) (off bool, note string) {
	value, found, err := read()
	switch {
	case errors.Is(err, errPolicyNotDWORD):
		return true, "is not a DWORD, so it counts as off"
	case err != nil:
		return true, "cannot be read (" + err.Error() + "), so it counts as off"
	case !found:
		return false, ""
	}
	return value == 0, ""
}
