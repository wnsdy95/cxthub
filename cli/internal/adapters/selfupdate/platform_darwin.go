//go:build darwin

package selfupdate

import "syscall"

// runningTranslated reports an amd64 program running under Rosetta.
func runningTranslated() bool {
	value, err := syscall.SysctlUint32("sysctl.proc_translated")
	return err == nil && value == 1
}

// systemName names the system for a message, such as "macOS 14.5".
func systemName() string {
	if version, err := syscall.Sysctl("kern.osproductversion"); err == nil && version != "" {
		return "macOS " + version
	}
	return "macOS"
}
