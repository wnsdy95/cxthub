//go:build unix

package hostcheck

import (
	"os"
	"regexp"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// windowsDrive is how WSL names a Windows drive.
var windowsDrive = regexp.MustCompile(`^/mnt/[a-z](/|$)`)

// inWSL reports whether this Linux runs in WSL, which sets WSL_DISTRO_NAME
// for every program it starts.
var inWSL = func() bool { return os.Getenv("WSL_DISTRO_NAME") != "" }

func facts(root string) *domain.HostFacts {
	if !inWSL() || !windowsDrive.MatchString(root) {
		return nil
	}
	return &domain.HostFacts{WSLShared: true}
}
