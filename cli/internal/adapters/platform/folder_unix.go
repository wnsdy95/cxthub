//go:build unix

package platform

// FoldersIgnoreCase reports whether this system's file names are compared
// without regard to case, so that two spellings of a folder that differ only
// in case are the same folder. On Unix they are not; cxt does not guess at
// the case-insensitive volumes macOS formats by default, and compares their
// names exactly, as it always has.
const FoldersIgnoreCase = false
