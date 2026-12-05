package platform

import "os"

// IsTerminal reports whether f is a terminal a person types into.
//
// On Unix it is a character device, as it has always been. On Windows the
// null device is a character device too, so a console is told by
// GetConsoleMode, which succeeds for a console handle only. The terminal of
// Git Bash and MSYS2 (mintty) is no console: its programs get named pipes
// called \msys-<hex>-pty<n>-from-master and -to-master (or cygwin-...), which
// count as a terminal too.
func IsTerminal(f *os.File) bool { return isTerminal(f) }

// RootFolder is the root folder of the system's boot volume, where a program
// that needs no folder of its own can run without keeping one busy: "/" on
// Unix, and the root of %SystemDrive% (C:\ unless Windows is elsewhere) on
// Windows, where "/" would be the root of whatever drive the current folder
// is on.
func RootFolder() string { return rootFolder() }
