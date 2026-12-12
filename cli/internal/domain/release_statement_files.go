package domain

import "strings"

// ReleaseStatementFiles names the release statement a cxt reads, and its
// signatures, and bounds what is read of the statement.
type ReleaseStatementFiles struct {
	// Format is 1 (cxt-release.txt) or 2 (cxt-release-2.txt).
	Format    int
	Statement string
	// Signatures are the owner's signature, then the optional bridge
	// signature by the backup key.
	Signatures []string
	Limit      int
}

// ReleaseStatementFilesFor says which statement a cxt for platform
// (<os>_<arch>) reads: format 1, which every cxt from 0.3.2 on reads, on
// macOS and Linux, and format 2, which lists every platform, elsewhere.
func ReleaseStatementFilesFor(platform string) ReleaseStatementFiles {
	if strings.HasPrefix(platform, "darwin_") || strings.HasPrefix(platform, "linux_") {
		return ReleaseStatementFiles{Format: 1, Statement: ReleaseStatementName,
			Signatures: []string{ReleaseSignatureName, ReleaseBridgeSignatureName}, Limit: ReleaseStatementLimit}
	}
	return ReleaseStatementFiles{Format: 2, Statement: ReleaseStatementV2Name,
		Signatures: []string{ReleaseSignatureV2Name, ReleaseBridgeSignatureV2Name}, Limit: ReleaseStatementV2Limit}
}
