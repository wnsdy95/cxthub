//go:build !darwin && !windows

package selfupdate

import (
	"os"
	"runtime"
	"strings"
)

// runningTranslated is false: only macOS translates programs.
func runningTranslated() bool { return false }

// systemName names the system for a message, such as "Linux 6.8.0".
func systemName() string {
	name := strings.ToUpper(runtime.GOOS[:1]) + runtime.GOOS[1:]
	if release, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		return name + " " + strings.TrimSpace(string(release))
	}
	return name
}
