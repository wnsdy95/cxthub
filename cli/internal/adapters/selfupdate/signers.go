package selfupdate

import _ "embed"

// releaseSigners are the public keys that may sign a release statement.
//
//go:embed release_signers.pub
var releaseSigners []byte

// ReleaseSigners returns the trusted public key lines built into cxt.
func ReleaseSigners() []byte { return append([]byte(nil), releaseSigners...) }
