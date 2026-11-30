// Package selfupdate replaces the cxt program with a newer signed release.
//
// It reads releases of github.com/wnsdy95/cxthub with a client of its own: the
// newest release from the releases/latest redirect, then the release
// statement (cxt-release.txt), its OpenSSH signatures and the platform's
// archive from URLs pinned to the tag. It never sends a credential and never
// asks the cxthub server.
//
// A statement counts only when a key in release_signers.pub signed it. The
// archive's sha256 and the sha256 of the cxt program inside it must equal the
// statement's lines. The new program is then tried in a scratch HOME, and
// only after that it takes the place of the old file, by one rename in the
// same directory and only while that file is still the running program. The
// previous program is kept under ~/.cxt/update for cxt update --undo.
//
// What cxt remembers about updating is kept in ~/.cxt/update, written as a
// whole file under a lock, and the person's answer to whether cxt may update
// itself in ~/.cxt/update-auto.
package selfupdate
